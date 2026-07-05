package linehook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/user/shop-finance-manager/internal/clock"
	"github.com/user/shop-finance-manager/internal/receiptocr"
	"github.com/user/shop-finance-manager/internal/store"
)

const openReceiptSetWindow = 10 * time.Minute

const lineSignatureHeader = "X-Line-Signature"

type Config struct {
	Enabled            bool
	ListenAddr         string
	DatabaseURL        string
	ChannelSecret      string
	ChannelAccessToken string
	LineAPIBaseURL     string
	StorageDir         string
	OCRCommand         string
	OCRLanguages       string
	OCRTimeout         time.Duration
	MaxBodyBytes       int64
	ChatReplyEnabled   bool
	AIEnabled          bool
	OpenAIAPIKey       string
	OpenAIBaseURL      string
	AIModel            string
	AIAllowedIntents   string
	AISystemPrompt     string
	FallbackReplyText  string
	ImageAckText       string
	ReviewPageURL      string
	SSOBaseURL         string
}

type Service struct {
	config     Config
	store      *store.Store
	httpClient *http.Client
	ocr        OCRClient
	logger     *log.Logger
}

type webhookPayload struct {
	Destination string         `json:"destination"`
	Events      []webhookEvent `json:"events"`
}

type webhookEvent struct {
	Type            string                 `json:"type"`
	ReplyToken      string                 `json:"replyToken"`
	Timestamp       int64                  `json:"timestamp"`
	WebhookEventID  string                 `json:"webhookEventId"`
	Mode            string                 `json:"mode"`
	DeliveryContext webhookDeliveryContext `json:"deliveryContext"`
	Source          webhookSource          `json:"source"`
	Message         webhookMessage         `json:"message"`
}

type webhookDeliveryContext struct {
	IsRedelivery bool `json:"isRedelivery"`
}

type webhookSource struct {
	Type    string `json:"type"`
	UserID  string `json:"userId"`
	GroupID string `json:"groupId"`
	RoomID  string `json:"roomId"`
}

type webhookMessage struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Text string `json:"text"`
}

func New(config Config, dataStore *store.Store, logger *log.Logger) *Service {
	client := &http.Client{Timeout: 30 * time.Second}
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}

	return &Service{
		config:     config,
		store:      dataStore,
		httpClient: client,
		ocr: TesseractOCR{
			Command: config.OCRCommand,
			Lang:    config.OCRLanguages,
			Timeout: config.OCRTimeout,
		},
		logger: logger,
	}
}

func (s *Service) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/ready", s.handleReady)
	mux.HandleFunc("/webhook/line", s.handleWebhook)
	mux.Handle("/files/", http.StripPrefix("/files/", http.FileServer(http.Dir(s.config.StorageDir))))
	return mux
}

func (s *Service) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "ok",
		"service":            "shop-finance-line-receipt-webhook",
		"enabled":            s.config.Enabled,
		"chat_reply_enabled": s.config.ChatReplyEnabled,
		"ai_enabled":         s.aiEnabled(),
		"storageDir":         s.config.StorageDir,
		"timestamp":          clock.Now().Format(time.RFC3339),
	})
}

func (s *Service) handleReady(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}

	if err := s.store.Ping(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "degraded",
			"error":  "database unavailable",
		})
		return
	}

	if err := os.MkdirAll(s.config.StorageDir, 0o755); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "degraded",
			"error":  "storage unavailable",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "ready",
		"enabled":            s.config.Enabled,
		"chat_reply_enabled": s.config.ChatReplyEnabled,
		"ai_enabled":         s.aiEnabled(),
	})
}

func (s *Service) handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !s.config.Enabled {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "line receipt webhook service is disabled",
		})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, s.config.MaxBodyBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read body"})
		return
	}

	signature := strings.TrimSpace(r.Header.Get(lineSignatureHeader))
	if !verifyLineSignature(s.config.ChannelSecret, body, signature) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid line signature"})
		return
	}

	var payload webhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid webhook payload"})
		return
	}

	s.logger.Printf(
		"webhook received destination=%s events=%d userAgent=%q contentLength=%d",
		payload.Destination,
		len(payload.Events),
		r.UserAgent(),
		len(body),
	)

	for _, event := range payload.Events {
		s.logger.Printf(
			"webhook event id=%s type=%s messageType=%s sourceType=%s mode=%s redelivery=%v messageId=%s",
			strings.TrimSpace(event.WebhookEventID),
			strings.TrimSpace(event.Type),
			strings.TrimSpace(event.Message.Type),
			strings.TrimSpace(event.Source.Type),
			strings.TrimSpace(event.Mode),
			event.DeliveryContext.IsRedelivery,
			strings.TrimSpace(event.Message.ID),
		)

		if s.config.ChatReplyEnabled && event.Type == "message" && strings.TrimSpace(event.ReplyToken) != "" {
			eventCopy := event
			switch strings.TrimSpace(event.Message.Type) {
			case "text":
				go func() {
					if err := s.replyToTextEvent(context.Background(), eventCopy); err != nil {
						s.logger.Printf("line text reply failed for message %s: %v", eventCopy.Message.ID, err)
					}
				}()
			case "image":
				go func() {
					if err := s.sendImageAck(context.Background(), eventCopy); err != nil {
						s.logger.Printf("line image ack failed for message %s: %v", eventCopy.Message.ID, err)
					}
				}()
			}
		}

		if event.Type != "message" || event.Message.Type != "image" || strings.TrimSpace(event.Message.ID) == "" {
			s.logger.Printf(
				"webhook event skipped id=%s reason=non-receipt-event type=%s messageType=%s messageId=%s",
				strings.TrimSpace(event.WebhookEventID),
				strings.TrimSpace(event.Type),
				strings.TrimSpace(event.Message.Type),
				strings.TrimSpace(event.Message.ID),
			)
			continue
		}

		eventCopy := event
		go func() {
			s.logger.Printf(
				"webhook image accepted id=%s messageId=%s sourceType=%s",
				strings.TrimSpace(eventCopy.WebhookEventID),
				strings.TrimSpace(eventCopy.Message.ID),
				strings.TrimSpace(eventCopy.Source.Type),
			)
			if err := s.processImageEvent(context.Background(), payload.Destination, eventCopy); err != nil {
				s.logger.Printf("line receipt processing failed for message %s: %v", eventCopy.Message.ID, err)
			}
		}()
	}

	writeJSON(w, http.StatusOK, map[string]any{"status": "accepted"})
}

func (s *Service) sendImageAck(ctx context.Context, event webhookEvent) error {
	target := strings.TrimSpace(resolveLineTargetFromSource(event.Source))
	if target != "" {
		return s.pushWithText(ctx, target, s.imageAckText())
	}
	return s.replyWithText(ctx, event.ReplyToken, s.imageAckText())
}

func (s *Service) processImageEvent(ctx context.Context, destination string, event webhookEvent) error {
	rawEvent, err := json.Marshal(map[string]any{
		"destination": destination,
		"event":       event,
	})
	if err != nil {
		return fmt.Errorf("marshal raw event: %w", err)
	}

	receipt, page, err := s.ensureReceiptSetForEvent(rawEvent, event)
	if err != nil {
		return err
	}

	if page.ProcessingStatus == "processed" && page.ImagePath != "" {
		return nil
	}

	if err := s.store.MarkLineReceiptPageProcessing(event.Message.ID); err != nil {
		return err
	}

	imagePath, imageMimeType, err := s.downloadMessageContent(ctx, event.Message.ID)
	if err != nil {
		_ = s.store.CompleteLineReceiptPage(event.Message.ID, store.LineReceiptPageResultInput{
			ProcessingState: "failed",
			ProcessingError: err.Error(),
		})
		_ = s.store.SetLineReceiptAggregate(receipt.ID, store.LineReceiptAggregateInput{
			ProcessingState: "failed",
			ProcessingError: err.Error(),
		})
		return err
	}

	ocrText, err := s.ocr.ExtractText(ctx, imagePath)
	if err != nil {
		_ = s.store.CompleteLineReceiptPage(event.Message.ID, store.LineReceiptPageResultInput{
			ImagePath:       imagePath,
			ImageMimeType:   imageMimeType,
			ProcessingState: "failed",
			ProcessingError: err.Error(),
		})
		_ = s.store.SetLineReceiptAggregate(receipt.ID, store.LineReceiptAggregateInput{
			ImagePath:       imagePath,
			ImageMimeType:   imageMimeType,
			ProcessingState: "failed",
			ProcessingError: err.Error(),
		})
		return err
	}

	if err := s.store.CompleteLineReceiptPage(event.Message.ID, store.LineReceiptPageResultInput{
		ImagePath:       imagePath,
		ImageMimeType:   imageMimeType,
		OCRText:         ocrText,
		ProcessingState: "processed",
	}); err != nil {
		return err
	}

	aggregate, err := s.refreshReceiptSetAggregate(receipt.ID)
	if err != nil {
		return err
	}

	if err := s.notifyReceiptSaved(ctx, aggregate); err != nil {
		s.logger.Printf("line saved notification failed for receipt %d: %v", aggregate.ID, err)
	}

	return nil
}

func (s *Service) ensureReceiptSetForEvent(rawEvent []byte, event webhookEvent) (store.LineReceipt, store.LineReceiptPage, error) {
	if page, err := s.store.GetLineReceiptPageByMessageID(event.Message.ID); err == nil {
		receipt, receiptErr := s.store.GetLineReceiptByID(page.ReceiptID)
		if receiptErr != nil {
			return store.LineReceipt{}, store.LineReceiptPage{}, receiptErr
		}
		return receipt, page, nil
	} else if !errors.Is(err, store.ErrReceiptPageNotFound) {
		return store.LineReceipt{}, store.LineReceiptPage{}, err
	}

	if receipt, err := s.store.FindOpenLineReceiptSetBySource(event.Source.UserID, event.Source.GroupID, event.Source.RoomID, openReceiptSetWindow); err == nil {
		page, addErr := s.store.AddLineReceiptPage(receipt.ID, store.LineReceiptPageInput{
			LineMessageID: event.Message.ID,
			RawEvent:      rawEvent,
		})
		if addErr != nil {
			return store.LineReceipt{}, store.LineReceiptPage{}, addErr
		}
		return receipt, page, nil
	} else if !errors.Is(err, store.ErrReceiptNotFound) {
		return store.LineReceipt{}, store.LineReceiptPage{}, err
	}

	receipt, err := s.store.UpsertLineReceipt(store.LineReceiptInput{
		LineMessageID: event.Message.ID,
		ReceiptSetID:  event.Message.ID,
		LineUserID:    event.Source.UserID,
		LineGroupID:   event.Source.GroupID,
		LineRoomID:    event.Source.RoomID,
		ReplyToken:    event.ReplyToken,
		EventType:     event.Type,
		MessageType:   event.Message.Type,
		SourceType:    event.Source.Type,
		RawEvent:      rawEvent,
	})
	if err != nil {
		return store.LineReceipt{}, store.LineReceiptPage{}, err
	}
	page, err := s.store.GetLineReceiptPageByMessageID(event.Message.ID)
	if err != nil {
		return store.LineReceipt{}, store.LineReceiptPage{}, err
	}
	return receipt, page, nil
}

func (s *Service) refreshReceiptSetAggregate(receiptID int64) (store.LineReceipt, error) {
	pages, err := s.store.ListLineReceiptPages(receiptID)
	if err != nil {
		return store.LineReceipt{}, err
	}
	if len(pages) == 0 {
		return s.store.GetLineReceiptByID(receiptID)
	}

	displayParts := make([]string, 0, len(pages))
	extractionParts := make([]string, 0, len(pages))
	firstImagePath := ""
	firstMimeType := ""
	status := "processed"
	errorParts := make([]string, 0, len(pages))
	pageFields := make([]receiptocr.ExtractedReceipt, 0, len(pages))

	for _, page := range pages {
		if firstImagePath == "" && strings.TrimSpace(page.ImagePath) != "" {
			firstImagePath = page.ImagePath
			firstMimeType = page.ImageMimeType
		}
		if trimmed := strings.TrimSpace(page.OCRText); trimmed != "" {
			displayParts = append(displayParts, fmt.Sprintf("[page %d]\n%s", page.PageNumber, trimmed))
			extractionParts = append(extractionParts, trimmed)
			pageFields = append(pageFields, receiptocr.ExtractFields(trimmed))
		}
		if page.ProcessingStatus == "failed" {
			status = "failed"
			if strings.TrimSpace(page.ProcessingError) != "" {
				errorParts = append(errorParts, fmt.Sprintf("page %d: %s", page.PageNumber, strings.TrimSpace(page.ProcessingError)))
			}
		}
		if page.ProcessingStatus == "processing" && status != "failed" {
			status = "processing"
		}
	}

	displayOCR := strings.Join(displayParts, "\n\n")
	extractionOCR := strings.Join(extractionParts, "\n\n")
	extracted := receiptocr.ExtractFields(extractionOCR)
	title, vendor := chooseAggregateLabels(extracted, pageFields)
	processingError := strings.Join(errorParts, " | ")

	if err := s.store.SetLineReceiptAggregate(receiptID, store.LineReceiptAggregateInput{
		ImagePath:       firstImagePath,
		ImageMimeType:   firstMimeType,
		OCRText:         displayOCR,
		ReceiptTitle:    title,
		TotalAmount:     extracted.Amount,
		ReceiptDate:     extracted.ReceiptAt,
		VendorName:      vendor,
		CurrencyCode:    "THB",
		ProcessingState: status,
		ProcessingError: processingError,
	}); err != nil {
		return store.LineReceipt{}, err
	}

	return s.store.GetLineReceiptByID(receiptID)
}

func chooseAggregateLabels(combined receiptocr.ExtractedReceipt, pageFields []receiptocr.ExtractedReceipt) (string, string) {
	titleCandidates := []string{combined.Title}
	vendorCandidates := []string{combined.VendorName}

	for _, fields := range pageFields {
		titleCandidates = append(titleCandidates, fields.Title)
		vendorCandidates = append(vendorCandidates, fields.VendorName, fields.Title)
	}

	title := firstStrongCandidate(titleCandidates, false)
	vendor := firstStrongCandidate(vendorCandidates, true)

	if title == "" {
		title = firstStrongCandidate(vendorCandidates, false)
	}
	if vendor == "" {
		vendor = firstStrongCandidate(titleCandidates, true)
	}
	if vendor == "" {
		vendor = title
	}
	if title == "" {
		title = vendor
	}

	return title, vendor
}

func firstStrongCandidate(values []string, preferVendor bool) string {
	best := ""
	bestScore := -1
	for _, value := range values {
		if normalized := normalizeAggregateCandidate(value, preferVendor); normalized != "" {
			score := aggregateCandidateScore(normalized, preferVendor)
			if score > bestScore {
				best = normalized
				bestScore = score
			}
		}
	}
	return best
}

func normalizeAggregateCandidate(value string, preferVendor bool) string {
	trimmed := strings.TrimSpace(value)
	trimmed = strings.Join(strings.Fields(trimmed), " ")
	if trimmed == "" {
		return ""
	}

	trimmed = collapseSingleCharacterTokens(trimmed)
	lower := strings.ToLower(trimmed)
	compact := strings.NewReplacer(" ", "", "\t", "", "\n", "").Replace(lower)
	if strings.HasPrefix(compact, "[page") || strings.HasPrefix(compact, "page") {
		return ""
	}
	if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") {
		return ""
	}

	letters := aggregateLetterCount(trimmed)
	digits := aggregateDigitCount(trimmed)
	if letters == 0 || len(trimmed) > 80 {
		return ""
	}

	if preferVendor {
		if strings.Contains(lower, "receipt") || strings.Contains(lower, "invoice") || strings.Contains(lower, "ใบเสร็จ") || strings.Contains(lower, "ใบกำกับภาษี") || strings.Contains(lower, "total") || strings.Contains(lower, "วันที่") {
			return ""
		}
		if letters < 3 {
			return ""
		}
		if digits > 0 && digits >= letters {
			return ""
		}
	}

	if !preferVendor && letters < 4 && !containsReceiptKeyword(lower) {
		return ""
	}

	return trimmed
}

func aggregateCandidateScore(value string, preferVendor bool) int {
	lower := strings.ToLower(value)
	letters := aggregateLetterCount(value)
	digits := aggregateDigitCount(value)
	words := len(strings.Fields(value))
	score := letters * 2
	if preferVendor && letters > 8 {
		score = 16
	}

	if preferVendor {
		score -= len([]rune(value)) / 2
		if digits == 0 {
			score += 4
		}
		if words == 1 {
			score += 5
		} else if words <= 3 {
			score += 1
		} else {
			score -= words
		}
		if !strings.ContainsAny(value, "/|[]") {
			score += 2
		}
	} else if containsReceiptKeyword(lower) {
		score += 12
	}

	return score - digits
}

func containsReceiptKeyword(value string) bool {
	return strings.Contains(value, "receipt") ||
		strings.Contains(value, "invoice") ||
		strings.Contains(value, "ใบเสร็จ") ||
		strings.Contains(value, "ใบกำกับภาษี") ||
		strings.Contains(value, "ใบรับเงิน")
}

func collapseSingleCharacterTokens(value string) string {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) < 4 {
		return strings.TrimSpace(value)
	}

	singleish := 0
	for _, field := range fields {
		if isSingleAggregateToken(field) {
			singleish++
		}
	}
	if singleish*100/len(fields) < 60 {
		return strings.Join(fields, " ")
	}
	return strings.Join(fields, "")
}

func isSingleAggregateToken(value string) bool {
	runes := []rune(value)
	if len(runes) == 0 || len(runes) > 2 {
		return false
	}
	for _, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func aggregateLetterCount(value string) int {
	count := 0
	for _, r := range value {
		if unicode.IsLetter(r) {
			count++
		}
	}
	return count
}

func aggregateDigitCount(value string) int {
	count := 0
	for _, r := range value {
		if unicode.IsDigit(r) {
			count++
		}
	}
	return count
}

func (s *Service) notifyReceiptSaved(ctx context.Context, receipt store.LineReceipt) error {
	if receipt.ProcessingStatus != "processed" {
		return nil
	}

	target := strings.TrimSpace(resolveLineTargetFromReceipt(receipt))
	if target == "" {
		return nil
	}

	return s.pushWithText(ctx, target, formatSavedReceiptText(receipt, s.reviewPageURL()))
}

func resolveLineTargetFromReceipt(receipt store.LineReceipt) string {
	switch strings.TrimSpace(receipt.SourceType) {
	case "group":
		return strings.TrimSpace(receipt.LineGroupID)
	case "room":
		return strings.TrimSpace(receipt.LineRoomID)
	default:
		if strings.TrimSpace(receipt.LineUserID) != "" {
			return strings.TrimSpace(receipt.LineUserID)
		}
		if strings.TrimSpace(receipt.LineGroupID) != "" {
			return strings.TrimSpace(receipt.LineGroupID)
		}
		return strings.TrimSpace(receipt.LineRoomID)
	}
}

func formatSavedReceiptText(receipt store.LineReceipt, reviewURL string) string {
	lines := []string{"บันทึกข้อมูลใบเสร็จแล้วครับ"}

	if receipt.PageCount > 1 {
		lines = append(lines, fmt.Sprintf("จำนวนแผ่น: %d", receipt.PageCount))
	}
	if title := strings.TrimSpace(receipt.ReceiptTitle); title != "" {
		lines = append(lines, "หัวบิล: "+title)
	}
	if vendor := strings.TrimSpace(receipt.VendorName); vendor != "" && vendor != strings.TrimSpace(receipt.ReceiptTitle) {
		lines = append(lines, "ร้านค้า: "+vendor)
	}
	if receipt.TotalAmount != nil {
		lines = append(lines, fmt.Sprintf("ยอดรวม: %.2f %s", *receipt.TotalAmount, firstNonEmpty(strings.TrimSpace(receipt.CurrencyCode), "THB")))
	}
	if date := strings.TrimSpace(receipt.ReceiptDate); date != "" {
		lines = append(lines, formatReceiptDateLines("วันที่", date)...)
	}
	if reviewURL != "" {
		lines = append(lines, "ตรวจต่อได้ที่ "+reviewURL)
	}

	return strings.Join(lines, "\n")
}

func formatReceiptDateLines(label, value string) []string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	layouts := []string{
		time.RFC3339,
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02",
	}

	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return []string{
				label + ": " + parsed.Format("02/01/2006"),
				"**" + parsed.Format("15:04:05") + "**",
			}
		}
	}

	if len(trimmed) >= 10 {
		return []string{label + ": " + trimmed[:10]}
	}

	return []string{label + ": " + trimmed}
}

func (s *Service) downloadMessageContent(ctx context.Context, messageID string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api-data.line.me/v2/bot/message/%s/content", messageID), nil)
	if err != nil {
		return "", "", fmt.Errorf("create line content request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+s.config.ChannelAccessToken)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("request line content: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", "", fmt.Errorf("line content request failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	contentType := resp.Header.Get("Content-Type")
	ext := extensionForContentType(contentType)
	now := clock.Now()
	storagePath := filepath.Join(
		s.config.StorageDir,
		now.Format("2006"),
		now.Format("01"),
		now.Format("02"),
		fmt.Sprintf("%s%s", messageID, ext),
	)
	if err := os.MkdirAll(filepath.Dir(storagePath), 0o755); err != nil {
		return "", "", fmt.Errorf("create receipt storage dir: %w", err)
	}

	file, err := os.Create(storagePath)
	if err != nil {
		return "", "", fmt.Errorf("create receipt image file: %w", err)
	}
	defer file.Close()

	if _, err := io.Copy(file, resp.Body); err != nil {
		return "", "", fmt.Errorf("save receipt image: %w", err)
	}

	return storagePath, contentType, nil
}

func resolveLineTargetFromSource(source webhookSource) string {
	switch strings.TrimSpace(source.Type) {
	case "group":
		return strings.TrimSpace(source.GroupID)
	case "room":
		return strings.TrimSpace(source.RoomID)
	default:
		if strings.TrimSpace(source.UserID) != "" {
			return strings.TrimSpace(source.UserID)
		}
		if strings.TrimSpace(source.GroupID) != "" {
			return strings.TrimSpace(source.GroupID)
		}
		return strings.TrimSpace(source.RoomID)
	}
}

func verifyLineSignature(channelSecret string, body []byte, signature string) bool {
	if strings.TrimSpace(channelSecret) == "" || strings.TrimSpace(signature) == "" {
		return false
	}

	mac := hmac.New(sha256.New, []byte(channelSecret))
	_, _ = mac.Write(body)
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}

func extensionForContentType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ".bin"
	}

	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/heic":
		return ".heic"
	default:
		return ".bin"
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeMethodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method not allowed"})
}

func NormalizeListenAddr(port string) string {
	value := strings.TrimSpace(port)
	if value == "" {
		return ":8090"
	}
	if strings.HasPrefix(value, ":") {
		return value
	}
	if strings.Contains(value, ":") {
		return value
	}
	return ":" + value
}

func ValidateConfig(config Config) error {
	if strings.TrimSpace(config.DatabaseURL) == "" {
		return errors.New("database url is required")
	}
	if strings.TrimSpace(config.StorageDir) == "" {
		return errors.New("storage dir is required")
	}
	if config.MaxBodyBytes <= 0 {
		return errors.New("max body bytes must be greater than zero")
	}
	if config.Enabled {
		if strings.TrimSpace(config.ChannelSecret) == "" {
			return errors.New("LINE_CHANNEL_SECRET is required when service is enabled")
		}
		if strings.TrimSpace(config.ChannelAccessToken) == "" {
			return errors.New("LINE_CHANNEL_ACCESS_TOKEN is required when service is enabled")
		}
	}
	return nil
}
