package linehook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/user/shop-finance-manager/internal/store"
)

const (
	defaultLineAPIBaseURL = "https://api.line.me/v2/bot"
	defaultOpenAIBaseURL  = "https://api.openai.com/v1"
	defaultAIModel        = "gpt-5.4-mini"
	defaultFallbackReply  = "รับข้อความแล้วครับ ส่งรูปใบเสร็จมาได้เลย หรือพิมพ์คำถามสั้น ๆ มาได้ครับ"
	defaultImageAckReply  = "รับรูปใบเสร็จแล้วครับ กำลังอ่านและบันทึกเข้าระบบให้"
	defaultAISystemPrompt = "You are Nong Leka Kung, a friendly Thai-speaking AI assistant for a small business finance chat. Reply in Thai, keep answers concise, helpful, and natural. If the user sends a receipt-related request, guide them clearly. Avoid markdown and do not invent system actions."
	defaultReviewPageURL  = "https://myhomegot.com/receipts"
	defaultSSOBaseURL     = "https://myhomegot.com"
)

type lineReplyRequest struct {
	ReplyToken string             `json:"replyToken"`
	Messages   []lineReplyMessage `json:"messages"`
}

type lineReplyMessage struct {
	Type       string          `json:"type"`
	Text       string          `json:"text"`
	QuickReply *lineQuickReply `json:"quickReply,omitempty"`
}

type linePushRequest struct {
	To       string             `json:"to"`
	Messages []lineReplyMessage `json:"messages"`
}

type lineQuickReply struct {
	Items []lineQuickReplyItem `json:"items"`
}

type lineQuickReplyItem struct {
	Type   string               `json:"type"`
	Action lineQuickReplyAction `json:"action"`
}

type lineQuickReplyAction struct {
	Type  string `json:"type"`
	Label string `json:"label,omitempty"`
	Text  string `json:"text,omitempty"`
	URI   string `json:"uri,omitempty"`
}

type openAIResponsesRequest struct {
	Model        string `json:"model"`
	Instructions string `json:"instructions,omitempty"`
	Input        string `json:"input"`
}

type openAIResponsesResponse struct {
	OutputText string `json:"output_text"`
}

type replyIntent string

const (
	replyIntentStatus   replyIntent = "status"
	replyIntentReview   replyIntent = "review"
	replyIntentHelp     replyIntent = "help"
	replyIntentReceipt  replyIntent = "receipt"
	replyIntentGreeting replyIntent = "greeting"
	replyIntentFallback replyIntent = "fallback"
)

var (
	lineLinkChallengeCommandPattern = regexp.MustCompile(`(?i)(?:^|\s)(?:ผูก|link|bind|pair|เชื่อม)\s*[:\-]?\s*([A-Z0-9\-]{8,})`)
	lineLinkChallengeCodePattern    = regexp.MustCompile(`(?i)\b(LNK[A-Z0-9\-]{6,})\b`)
)

func (s *Service) aiEnabled() bool {
	return s.config.AIEnabled && strings.TrimSpace(s.config.OpenAIAPIKey) != ""
}

func (s *Service) lineAPIBaseURL() string {
	value := strings.TrimRight(strings.TrimSpace(s.config.LineAPIBaseURL), "/")
	if value == "" {
		return defaultLineAPIBaseURL
	}
	return value
}

func (s *Service) openAIBaseURL() string {
	value := strings.TrimRight(strings.TrimSpace(s.config.OpenAIBaseURL), "/")
	if value == "" {
		return defaultOpenAIBaseURL
	}
	return value
}

func (s *Service) aiModel() string {
	value := strings.TrimSpace(s.config.AIModel)
	if value == "" {
		return defaultAIModel
	}
	return value
}

func (s *Service) aiIntentAllowed(intent replyIntent) bool {
	if !s.aiEnabled() {
		return false
	}

	allowed := strings.TrimSpace(s.config.AIAllowedIntents)
	if allowed == "" {
		return false
	}

	needle := strings.ToLower(strings.TrimSpace(string(intent)))
	for _, part := range strings.Split(allowed, ",") {
		if strings.ToLower(strings.TrimSpace(part)) == needle {
			return true
		}
	}

	return false
}

func (s *Service) aiSystemPrompt() string {
	value := strings.TrimSpace(s.config.AISystemPrompt)
	if value == "" {
		return defaultAISystemPrompt
	}
	return value
}

func (s *Service) fallbackReplyText() string {
	value := strings.TrimSpace(s.config.FallbackReplyText)
	if value == "" {
		return defaultFallbackReply
	}
	return value
}

func (s *Service) imageAckText() string {
	value := strings.TrimSpace(s.config.ImageAckText)
	if value == "" {
		return defaultImageAckReply
	}
	return value
}

func (s *Service) reviewPageURL() string {
	value := strings.TrimSpace(s.config.ReviewPageURL)
	if value == "" {
		return defaultReviewPageURL
	}
	return value
}

func (s *Service) ssoBaseURL() string {
	value := strings.TrimRight(strings.TrimSpace(s.config.SSOBaseURL), "/")
	if value == "" {
		return defaultSSOBaseURL
	}
	return value
}

func (s *Service) replyToTextEvent(ctx context.Context, event webhookEvent) error {
	userText := strings.TrimSpace(event.Message.Text)
	if userText == "" {
		return s.replyWithMessage(ctx, event.ReplyToken, s.buildMenuReply(ctx, event, s.fallbackReplyText()))
	}

	handled, err := s.tryHandleLineLinkChallenge(ctx, event, userText)
	if handled || err != nil {
		return err
	}

	intent := detectReplyIntent(userText)

	if s.aiIntentAllowed(intent) {
		replyText := s.fallbackReplyText()
		generated, err := s.generateAIReply(ctx, userText)
		if err != nil {
			s.logger.Printf("openai reply generation failed for message %s: %v", strings.TrimSpace(event.Message.ID), err)
		} else {
			replyText = generated
		}

		return s.replyWithText(ctx, event.ReplyToken, replyText)
	}

	reply := s.buildRuleBasedReplyForIntent(ctx, intent, event)
	return s.replyWithMessage(ctx, event.ReplyToken, reply)
}

func (s *Service) tryHandleLineLinkChallenge(ctx context.Context, event webhookEvent, userText string) (bool, error) {
	code, ok := extractLineLinkChallengeCode(userText)
	if !ok {
		return false, nil
	}
	if s.store == nil {
		return true, s.replyWithText(ctx, event.ReplyToken, "ตอนนี้ยังผูก LINE ไม่ได้ครับ ลองใหม่อีกครั้งหรือเปิดหน้า settings")
	}

	challenge, err := s.store.ConsumeLineLinkChallenge(code, event.Source.UserID, "", "")
	if err != nil {
		if errors.Is(err, store.ErrLineLinkChallengeInvalid) {
			return true, s.replyWithText(ctx, event.ReplyToken, "โค้ดผูก LINE ไม่ถูกต้องหรือหมดอายุแล้วครับ ลองสร้างโค้ดใหม่จากหน้า settings")
		}
		return true, fmt.Errorf("consume line link challenge: %w", err)
	}

	profile, profileErr := s.fetchLineProfile(ctx, event.Source.UserID)
	if profileErr != nil {
		s.logger.Printf("line profile lookup failed line_user_id=%q: %v", event.Source.UserID, profileErr)
	}

	identity, bindErr := s.store.BindLineIdentity(event.Source.UserID, challenge.TargetUserID, "line_challenge", profile.DisplayName, profile.PictureURL)
	if bindErr != nil {
		if errors.Is(bindErr, store.ErrLineIdentityConflict) {
			return true, s.replyWithText(ctx, event.ReplyToken, "LINE account นี้ถูกผูกกับบัญชีอื่นอยู่แล้วครับ")
		}
		return true, fmt.Errorf("bind line identity from challenge: %w", bindErr)
	}

	userLabel := ""
	if user, userErr := s.store.GetUserByID(challenge.TargetUserID); userErr == nil {
		userLabel = user.Username
	}

	reviewURL := s.reviewAccessURL(ctx, event.Source.UserID, "/receipts")
	replyText := "ผูก LINE สำเร็จแล้วครับ"
	if userLabel != "" {
		replyText += " ตอนนี้เชื่อมกับบัญชี " + userLabel
	}
	replyText += "\nเปิดหน้าตรวจบิลต่อได้ที่ " + reviewURL

	userID := identity.UserID
	if err := s.store.RecordAuthEvent("line_identity_challenge_link", &userID, identity.LineUserID, "", "line_webhook", map[string]any{
		"challenge_code":    store.FormatLineLinkChallengeCode(code),
		"target_user_id":    challenge.TargetUserID,
		"source_user_id":    event.Source.UserID,
		"line_display_name": identity.LineDisplayName,
		"line_picture_url":  identity.LinePictureURL,
		"review_url":        reviewURL,
	}); err != nil {
		s.logger.Printf("line challenge audit failed line_user_id=%q user_id=%d error=%v", identity.LineUserID, identity.UserID, err)
	}

	return true, s.replyWithMessage(ctx, event.ReplyToken, lineReplyMessage{
		Type: "text",
		Text: replyText,
		QuickReply: &lineQuickReply{
			Items: []lineQuickReplyItem{
				quickReplyURI("เปิดหน้าตรวจบิล", reviewURL),
				quickReplyMessage("เช็กสถานะ", "เช็กสถานะบิล"),
			},
		},
	})
}

type lineProfileResponse struct {
	DisplayName string `json:"displayName"`
	UserID      string `json:"userId"`
	PictureURL  string `json:"pictureUrl"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

func (s *Service) fetchLineProfile(ctx context.Context, lineUserID string) (lineProfileResponse, error) {
	lineUserID = strings.TrimSpace(lineUserID)
	if lineUserID == "" {
		return lineProfileResponse{}, fmt.Errorf("line user id is required")
	}

	profileCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(profileCtx, http.MethodGet, s.lineAPIBaseURL()+"/profile/"+url.PathEscape(lineUserID), nil)
	if err != nil {
		return lineProfileResponse{}, fmt.Errorf("create line profile request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.config.ChannelAccessToken))

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return lineProfileResponse{}, fmt.Errorf("request line profile api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return lineProfileResponse{}, fmt.Errorf("line profile api failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	var profile lineProfileResponse
	if err := json.NewDecoder(resp.Body).Decode(&profile); err != nil {
		return lineProfileResponse{}, fmt.Errorf("decode line profile response: %w", err)
	}

	return profile, nil
}

func (s *Service) generateAIReply(ctx context.Context, userText string) (string, error) {
	payload := openAIResponsesRequest{
		Model:        s.aiModel(),
		Instructions: s.aiSystemPrompt(),
		Input:        userText,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal openai request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.openAIBaseURL()+"/responses", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create openai request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.config.OpenAIAPIKey))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("request openai responses api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("openai responses api failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	var parsed openAIResponsesResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", fmt.Errorf("decode openai response: %w", err)
	}

	replyText := strings.TrimSpace(parsed.OutputText)
	if replyText == "" {
		return "", fmt.Errorf("openai response missing output_text")
	}

	return normalizeReplyText(replyText), nil
}

func (s *Service) replyWithText(ctx context.Context, replyToken, text string) error {
	return s.replyWithMessage(ctx, replyToken, lineReplyMessage{
		Type: "text",
		Text: normalizeReplyText(text),
	})
}

func (s *Service) pushWithText(ctx context.Context, target, text string) error {
	return s.pushWithMessage(ctx, target, lineReplyMessage{
		Type: "text",
		Text: normalizeReplyText(text),
	})
}

func (s *Service) replyWithMessage(ctx context.Context, replyToken string, message lineReplyMessage) error {
	replyToken = strings.TrimSpace(replyToken)
	if replyToken == "" {
		return nil
	}

	payload := lineReplyRequest{
		ReplyToken: replyToken,
		Messages: []lineReplyMessage{{
			Type:       "text",
			Text:       normalizeReplyText(message.Text),
			QuickReply: message.QuickReply,
		}},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal line reply request: %w", err)
	}

	replyCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(replyCtx, http.MethodPost, s.lineAPIBaseURL()+"/message/reply", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create line reply request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.config.ChannelAccessToken))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request line reply api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("line reply api failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	s.logger.Printf("line reply sent replyToken=%s text=%q", shortenToken(replyToken), payload.Messages[0].Text)
	return nil
}

func (s *Service) pushWithMessage(ctx context.Context, target string, message lineReplyMessage) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("line push target is empty")
	}

	payload := linePushRequest{
		To: target,
		Messages: []lineReplyMessage{{
			Type: message.Type,
			Text: normalizeReplyText(message.Text),
		}},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal line push request: %w", err)
	}

	pushCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(pushCtx, http.MethodPost, s.lineAPIBaseURL()+"/message/push", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create line push request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.config.ChannelAccessToken))
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request line push api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("line push api failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	s.logger.Printf("line push sent target=%s text=%q", shortenToken(target), payload.Messages[0].Text)
	return nil
}

func shortenToken(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 12 {
		return value
	}
	return value[:6] + "..." + value[len(value)-4:]
}

func extractLineLinkChallengeCode(userText string) (string, bool) {
	trimmed := strings.TrimSpace(userText)
	if trimmed == "" {
		return "", false
	}

	if match := lineLinkChallengeCommandPattern.FindStringSubmatch(trimmed); len(match) == 2 {
		if code := normalizeLineLinkChallengeCandidate(match[1]); code != "" {
			return code, true
		}
	}

	if match := lineLinkChallengeCodePattern.FindStringSubmatch(trimmed); len(match) == 2 {
		if code := normalizeLineLinkChallengeCandidate(match[1]); code != "" {
			return code, true
		}
	}

	if code := normalizeLineLinkChallengeCandidate(trimmed); code != "" && strings.HasPrefix(code, "LNK") {
		return code, true
	}

	return "", false
}

func normalizeLineLinkChallengeCandidate(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return ""
	}

	var builder strings.Builder
	builder.Grow(len(value))
	for _, r := range value {
		switch {
		case unicode.IsLetter(r):
			builder.WriteRune(r)
		case unicode.IsDigit(r):
			builder.WriteRune(r)
		}
	}

	return builder.String()
}

func (s *Service) buildRuleBasedReply(userText string, event webhookEvent) lineReplyMessage {
	return s.buildRuleBasedReplyForIntent(context.Background(), detectReplyIntent(userText), event)
}

func (s *Service) buildRuleBasedReplyForIntent(ctx context.Context, intent replyIntent, event webhookEvent) lineReplyMessage {
	switch intent {
	case replyIntentStatus:
		return s.buildStatusReply(ctx, event)
	case replyIntentReview:
		return s.buildReviewReply(ctx, event)
	case replyIntentHelp:
		return s.buildMenuReply(ctx, event, "วิธีใช้งานคร่าว ๆ:\n1. ส่งรูปใบเสร็จในแชตนี้\n2. รอระบบอ่านและบันทึก\n3. เปิดหน้าเว็บเพื่อตรวจ/แก้/ยืนยันข้อมูล")
	case replyIntentReceipt:
		return s.buildMenuReply(ctx, event, "ส่งรูปใบเสร็จมาในแชตนี้ได้เลยครับ ผมจะรับรูป, อ่าน OCR, แล้วส่งเข้าเว็บให้ตรวจแก้ก่อนยืนยัน")
	case replyIntentGreeting:
		return s.buildMenuReply(ctx, event, "พร้อมช่วยเรื่องบิลแล้วครับ ส่งรูปใบเสร็จมาได้เลย หรือเลือกเมนูด้านล่างได้ครับ")
	default:
		return s.buildMenuReply(ctx, event, s.fallbackReplyText())
	}
}

func detectReplyIntent(userText string) replyIntent {
	normalized := normalizeIntentText(userText)

	switch {
	case hasAnyKeyword(normalized, "สถานะ", "เช็กบิล", "บิลล่าสุด", "ล่าสุด", "status"):
		return replyIntentStatus
	case hasAnyKeyword(normalized, "เปิดเว็บ", "หน้าเว็บ", "ตรวจบิล", "review", "dashboard", "เว็บ"):
		return replyIntentReview
	case hasAnyKeyword(normalized, "วิธี", "ใช้งาน", "help", "menu", "เมนู"):
		return replyIntentHelp
	case hasAnyKeyword(normalized, "ส่งบิล", "ส่งรูป", "receipt", "bill", "ใบเสร็จ", "บิล"):
		return replyIntentReceipt
	case hasAnyKeyword(normalized, "สวัสดี", "hello", "hi", "หวัดดี", "start"):
		return replyIntentGreeting
	default:
		return replyIntentFallback
	}
}

func (s *Service) buildMenuReply(ctx context.Context, event webhookEvent, text string) lineReplyMessage {
	return lineReplyMessage{
		Type: "text",
		Text: normalizeReplyText(text),
		QuickReply: &lineQuickReply{
			Items: []lineQuickReplyItem{
				quickReplyMessage("ส่งบิล", "ส่งบิล"),
				quickReplyMessage("เช็กสถานะ", "เช็กสถานะบิล"),
				quickReplyMessage("วิธีใช้งาน", "วิธีใช้งาน"),
				quickReplyURI("เปิดหน้าตรวจบิล", s.reviewAccessURL(ctx, event.Source.UserID, "/receipts")),
			},
		},
	}
}

func (s *Service) buildReviewReply(ctx context.Context, event webhookEvent) lineReplyMessage {
	reviewURL := s.reviewAccessURL(ctx, event.Source.UserID, "/receipts")
	return lineReplyMessage{
		Type: "text",
		Text: "เปิดหน้าตรวจบิลได้ที่ " + reviewURL + "\nหน้านี้ใช้ดูข้อมูลที่เข้ามา, แก้ OCR, และกดยืนยันส่งกลับ LINE ได้ครับ",
		QuickReply: &lineQuickReply{
			Items: []lineQuickReplyItem{
				quickReplyURI("เปิดหน้าตรวจบิล", reviewURL),
				quickReplyMessage("เช็กสถานะ", "เช็กสถานะบิล"),
				quickReplyMessage("ส่งบิล", "ส่งบิล"),
			},
		},
	}
}

func (s *Service) buildStatusReply(ctx context.Context, event webhookEvent) lineReplyMessage {
	reviewURL := s.reviewAccessURL(ctx, event.Source.UserID, "/receipts")
	if s.store == nil {
		return s.buildMenuReply(ctx, event, "ตอนนี้ยังเช็กสถานะบิลจากระบบไม่ได้ แต่ส่งรูปบิลมาได้เลยครับ หรือเปิดหน้าเว็บเพื่อตรวจข้อมูลที่เข้ามา")
	}

	receipt, err := s.store.GetLatestLineReceiptBySource(event.Source.UserID, event.Source.GroupID, event.Source.RoomID)
	if err != nil {
		return s.buildMenuReply(ctx, event, "ยังไม่พบบิลล่าสุดในแชตนี้ครับ ลองส่งรูปใบเสร็จเข้ามาได้เลย")
	}

	text := formatReceiptStatusText(receipt, reviewURL)
	return lineReplyMessage{
		Type: "text",
		Text: text,
		QuickReply: &lineQuickReply{
			Items: []lineQuickReplyItem{
				quickReplyURI("เปิดหน้าตรวจบิล", reviewURL),
				quickReplyMessage("ส่งบิล", "ส่งบิล"),
				quickReplyMessage("วิธีใช้งาน", "วิธีใช้งาน"),
			},
		},
	}
}

func (s *Service) reviewAccessURL(ctx context.Context, lineUserID, nextPath string) string {
	_ = ctx
	fallback := s.reviewPageURL()
	if s.store == nil {
		return fallback
	}

	baseURL := s.ssoBaseURL()
	if baseURL == "" || strings.TrimSpace(lineUserID) == "" {
		return fallback
	}

	ticket, err := s.store.CreateLineLoginTicket(lineUserID, "line_sso", time.Now().Add(15*time.Minute))
	if err != nil {
		s.logger.Printf("line login ticket creation failed line_user_id=%q: %v", strings.TrimSpace(lineUserID), err)
		return fallback
	}

	target := strings.TrimSpace(nextPath)
	if target == "" {
		target = "/receipts"
	}

	return strings.TrimRight(baseURL, "/") + "/r/" + url.PathEscape(ticket) + "?next=" + url.QueryEscape(target)
}

func formatReceiptStatusText(receipt store.LineReceipt, reviewURL string) string {
	title := firstNonEmpty(receipt.ReceiptTitle, receipt.VendorName, "บิลล่าสุด")

	switch strings.TrimSpace(receipt.ProcessingStatus) {
	case "processing":
		return "บิลล่าสุด \"" + title + "\" กำลังประมวลผลอยู่ครับ ถ้าเสร็จแล้วไปตรวจต่อได้ที่ " + reviewURL
	case "failed":
		if strings.TrimSpace(receipt.ProcessingError) != "" {
			return "บิลล่าสุด \"" + title + "\" อ่านไม่สำเร็จครับ\nสาเหตุ: " + strings.TrimSpace(receipt.ProcessingError) + "\nลองส่งรูปใหม่ที่คมชัดขึ้นได้เลย"
		}
		return "บิลล่าสุด \"" + title + "\" อ่านไม่สำเร็จครับ ลองส่งรูปใหม่ที่คมชัดขึ้นได้เลย"
	case "processed":
		summary := "บิลล่าสุด \"" + title + "\" อ่านเข้าแล้ว"
		if receipt.TotalAmount != nil {
			summary += fmt.Sprintf("\nยอดประมาณ %.2f %s", *receipt.TotalAmount, firstNonEmpty(receipt.CurrencyCode, "THB"))
		}
		if strings.TrimSpace(receipt.ConfirmedAt) != "" {
			return summary + "\nสถานะ: ยืนยันแล้ว" + confirmedBySuffix(receipt) + "\nตรวจต่อได้ที่ " + reviewURL
		}
		return summary + "\nสถานะ: รอตรวจ/ยืนยันในเว็บ\nเปิดต่อได้ที่ " + reviewURL
	default:
		return "พบข้อมูลบิลล่าสุดแล้ว แต่ยังไม่มีสถานะชัดเจนครับ เปิดตรวจได้ที่ " + reviewURL
	}
}

func confirmedBySuffix(receipt store.LineReceipt) string {
	if strings.TrimSpace(receipt.ConfirmedByUsername) == "" {
		return ""
	}
	return " โดย " + strings.TrimSpace(receipt.ConfirmedByUsername)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func normalizeIntentText(text string) string {
	return strings.ToLower(strings.TrimSpace(text))
}

func hasAnyKeyword(text string, keywords ...string) bool {
	for _, keyword := range keywords {
		if strings.Contains(text, strings.ToLower(strings.TrimSpace(keyword))) {
			return true
		}
	}
	return false
}

func quickReplyMessage(label, text string) lineQuickReplyItem {
	return lineQuickReplyItem{
		Type: "action",
		Action: lineQuickReplyAction{
			Type:  "message",
			Label: label,
			Text:  text,
		},
	}
}

func quickReplyURI(label, uri string) lineQuickReplyItem {
	return lineQuickReplyItem{
		Type: "action",
		Action: lineQuickReplyAction{
			Type:  "uri",
			Label: label,
			URI:   uri,
		},
	}
}

func normalizeReplyText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return defaultFallbackReply
	}

	runes := []rune(trimmed)
	if len(runes) > 4900 {
		return strings.TrimSpace(string(runes[:4900]))
	}

	return trimmed
}
