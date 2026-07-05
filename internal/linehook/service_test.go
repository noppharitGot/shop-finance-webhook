package linehook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/user/shop-finance-manager/internal/receiptocr"
	"github.com/user/shop-finance-manager/internal/store"
)

const linehookTestDatabaseURL = "postgres://shop_finance_app:shop_finance_dev@127.0.0.1:5432/shop_finance_manager_test?sslmode=disable"
const linehookTestDatabaseLockPath = "/tmp/shop-finance-manager-test-db.lock"

func lockTestDatabase(t *testing.T) func() {
	t.Helper()

	lockFile, err := os.OpenFile(filepath.Clean(linehookTestDatabaseLockPath), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open test database lock: %v", err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		_ = lockFile.Close()
		t.Fatalf("lock test database: %v", err)
	}

	return func() {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
	}
}

func TestHandleWebhookRepliesWithAIForTextMessages(t *testing.T) {
	replyReceived := make(chan string, 1)

	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/message/reply" {
			t.Fatalf("unexpected line path: %s", r.URL.Path)
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line request body: %v", err)
		}

		var payload lineReplyRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal line reply payload: %v", err)
		}
		replyReceived <- payload.Messages[0].Text
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	openAIServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Fatalf("unexpected openai path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"สวัสดีครับ น้องกุ้งพร้อมช่วยแล้ว"}`))
	}))
	defer openAIServer.Close()

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        "postgres://unused",
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		AIEnabled:          true,
		AIAllowedIntents:   "greeting",
		OpenAIAPIKey:       "openai-token",
		OpenAIBaseURL:      openAIServer.URL,
		LineAPIBaseURL:     lineServer.URL,
	}, nil, log.New(io.Discard, "", 0))

	body := []byte(`{"destination":"U123","events":[{"type":"message","replyToken":"reply-1","webhookEventId":"evt-1","mode":"active","deliveryContext":{"isRedelivery":false},"source":{"type":"user","userId":"U123"},"message":{"id":"msg-1","type":"text","text":"สวัสดี"}}]}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook/line", bytes.NewReader(body))
	req.Header.Set(lineSignatureHeader, signedWebhookPayload("test-secret", body))
	rec := httptest.NewRecorder()

	service.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	select {
	case reply := <-replyReceived:
		if reply != "สวัสดีครับ น้องกุ้งพร้อมช่วยแล้ว" {
			t.Fatalf("unexpected ai reply: %q", reply)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line reply")
	}
}

func TestHandleWebhookUsesRuleBasedReplyWhenAIIntentNotAllowed(t *testing.T) {
	replyReceived := make(chan lineReplyMessage, 1)

	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line request body: %v", err)
		}

		var payload lineReplyRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal line reply payload: %v", err)
		}
		replyReceived <- payload.Messages[0]
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	openAIServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("openai should not be called for disallowed intents")
	}))
	defer openAIServer.Close()

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        "postgres://unused",
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		AIEnabled:          true,
		AIAllowedIntents:   "status",
		OpenAIAPIKey:       "openai-token",
		OpenAIBaseURL:      openAIServer.URL,
		LineAPIBaseURL:     lineServer.URL,
	}, nil, log.New(io.Discard, "", 0))

	body := []byte(`{"destination":"U123","events":[{"type":"message","replyToken":"reply-1","webhookEventId":"evt-1","mode":"active","deliveryContext":{"isRedelivery":false},"source":{"type":"user","userId":"U123"},"message":{"id":"msg-1","type":"text","text":"สวัสดี"}}]}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook/line", bytes.NewReader(body))
	req.Header.Set(lineSignatureHeader, signedWebhookPayload("test-secret", body))
	rec := httptest.NewRecorder()

	service.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	select {
	case reply := <-replyReceived:
		if !bytes.Contains([]byte(reply.Text), []byte("พร้อมช่วยเรื่องบิลแล้วครับ")) {
			t.Fatalf("unexpected rule-based reply: %q", reply.Text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line reply")
	}
}

func TestHandleWebhookFallsBackWhenAIUnavailable(t *testing.T) {
	replyReceived := make(chan lineReplyMessage, 1)

	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line request body: %v", err)
		}

		var payload lineReplyRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal line reply payload: %v", err)
		}
		replyReceived <- payload.Messages[0]
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        "postgres://unused",
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		LineAPIBaseURL:     lineServer.URL,
	}, nil, log.New(io.Discard, "", 0))

	body := []byte(`{"destination":"U123","events":[{"type":"message","replyToken":"reply-1","webhookEventId":"evt-1","mode":"active","deliveryContext":{"isRedelivery":false},"source":{"type":"user","userId":"U123"},"message":{"id":"msg-1","type":"text","text":"ping ping"}}]}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook/line", bytes.NewReader(body))
	req.Header.Set(lineSignatureHeader, signedWebhookPayload("test-secret", body))
	rec := httptest.NewRecorder()

	service.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	select {
	case reply := <-replyReceived:
		if reply.Text != defaultFallbackReply {
			t.Fatalf("unexpected fallback reply: %q", reply.Text)
		}
		if reply.QuickReply == nil || len(reply.QuickReply.Items) == 0 {
			t.Fatal("expected quick reply menu in fallback response")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line reply")
	}
}

func TestHandleWebhookRepliesWithLatestReceiptStatus(t *testing.T) {
	unlock := lockTestDatabase(t)
	t.Cleanup(unlock)

	databaseURL := os.Getenv("SHOP_FINANCE_TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = linehookTestDatabaseURL
	}

	dataStore, err := store.New(databaseURL)
	if err != nil {
		t.Skipf("postgres test database unavailable: %v", err)
	}
	defer dataStore.Close()

	if _, err := dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}
	defer dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`)

	receipt, err := dataStore.UpsertLineReceipt(store.LineReceiptInput{
		LineMessageID: "msg-status-1",
		LineUserID:    "U-status",
		SourceType:    "user",
	})
	if err != nil {
		t.Fatalf("upsert line receipt: %v", err)
	}

	amount := 245.75
	receiptDate := time.Date(2026, 7, 3, 10, 30, 0, 0, time.UTC)
	if err := dataStore.CompleteLineReceipt(receipt.LineMessageID, store.LineReceiptResultInput{
		OCRText:         "Makro receipt",
		ReceiptTitle:    "Makro Confirmed",
		TotalAmount:     &amount,
		ReceiptDate:     &receiptDate,
		VendorName:      "Makro",
		CurrencyCode:    "THB",
		ProcessingState: "processed",
	}); err != nil {
		t.Fatalf("complete line receipt: %v", err)
	}

	replyReceived := make(chan lineReplyMessage, 1)
	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line request body: %v", err)
		}

		var payload lineReplyRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal line reply payload: %v", err)
		}
		replyReceived <- payload.Messages[0]
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        databaseURL,
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		LineAPIBaseURL:     lineServer.URL,
	}, dataStore, log.New(io.Discard, "", 0))

	body := []byte(`{"destination":"U123","events":[{"type":"message","replyToken":"reply-1","webhookEventId":"evt-1","mode":"active","deliveryContext":{"isRedelivery":false},"source":{"type":"user","userId":"U-status"},"message":{"id":"msg-2","type":"text","text":"เช็กสถานะบิล"}}]}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook/line", bytes.NewReader(body))
	req.Header.Set(lineSignatureHeader, signedWebhookPayload("test-secret", body))
	rec := httptest.NewRecorder()

	service.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	select {
	case reply := <-replyReceived:
		if !bytes.Contains([]byte(reply.Text), []byte("Makro Confirmed")) {
			t.Fatalf("expected latest receipt title in reply, got %q", reply.Text)
		}
		if !bytes.Contains([]byte(reply.Text), []byte("245.75")) {
			t.Fatalf("expected latest receipt amount in reply, got %q", reply.Text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line reply")
	}
}

func TestHandleWebhookBuildsSSOReviewLink(t *testing.T) {
	replyReceived := make(chan lineReplyMessage, 1)

	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line request body: %v", err)
		}

		var payload lineReplyRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal line reply payload: %v", err)
		}
		replyReceived <- payload.Messages[0]
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	databaseURL := os.Getenv("SHOP_FINANCE_TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = linehookTestDatabaseURL
	}

	unlock := lockTestDatabase(t)
	t.Cleanup(unlock)

	dataStore, err := store.New(databaseURL)
	if err != nil {
		t.Skipf("postgres test database unavailable: %v", err)
	}
	defer dataStore.Close()

	if _, err := dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}
	defer dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`)

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        databaseURL,
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		LineAPIBaseURL:     lineServer.URL,
		SSOBaseURL:         "https://sso.example",
	}, dataStore, log.New(io.Discard, "", 0))

	body := []byte(`{"destination":"U123","events":[{"type":"message","replyToken":"reply-1","webhookEventId":"evt-1","mode":"active","deliveryContext":{"isRedelivery":false},"source":{"type":"user","userId":"U-sso"},"message":{"id":"msg-3","type":"text","text":"เปิดเว็บ"}}]}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook/line", bytes.NewReader(body))
	req.Header.Set(lineSignatureHeader, signedWebhookPayload("test-secret", body))
	rec := httptest.NewRecorder()

	service.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	select {
	case reply := <-replyReceived:
		if !bytes.Contains([]byte(reply.Text), []byte("https://sso.example/r/")) {
			t.Fatalf("expected sso review url in reply, got %q", reply.Text)
		}
		if !bytes.Contains([]byte(reply.Text), []byte("next=%2Freceipts")) {
			t.Fatalf("expected next receipt path in reply, got %q", reply.Text)
		}
		if reply.QuickReply == nil || len(reply.QuickReply.Items) == 0 {
			t.Fatal("expected quick reply menu in sso response")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line reply")
	}
}

func TestHandleWebhookConsumesLineLinkChallenge(t *testing.T) {
	unlock := lockTestDatabase(t)
	t.Cleanup(unlock)

	databaseURL := os.Getenv("SHOP_FINANCE_TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = linehookTestDatabaseURL
	}

	dataStore, err := store.New(databaseURL)
	if err != nil {
		t.Skipf("postgres test database unavailable: %v", err)
	}
	defer dataStore.Close()

	if _, err := dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}
	defer dataStore.Exec(`TRUNCATE TABLE line_receipts, transactions, users RESTART IDENTITY CASCADE`)

	user, err := dataStore.CreateUser("linechallenge-owner", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	code, _, err := dataStore.CreateLineLinkChallenge(user.ID, time.Now().Add(15*time.Minute))
	if err != nil {
		t.Fatalf("create line link challenge: %v", err)
	}
	displayCode := store.FormatLineLinkChallengeCode(code)

	replyReceived := make(chan lineReplyMessage, 1)
	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/bot/profile/U-link":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"displayName":"Link Tester","userId":"U-link","pictureUrl":"https://example.com/avatar.png","status":"active"}`))
		case "/v2/bot/message/reply", "/message/reply":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read line request body: %v", err)
			}

			var payload lineReplyRequest
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("unmarshal line reply payload: %v", err)
			}
			replyReceived <- payload.Messages[0]
			w.WriteHeader(http.StatusOK)
		default:
			t.Fatalf("unexpected line path: %s", r.URL.Path)
		}
	}))
	defer lineServer.Close()

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        databaseURL,
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		LineAPIBaseURL:     lineServer.URL + "/v2/bot",
		SSOBaseURL:         "https://sso.example",
	}, dataStore, log.New(io.Discard, "", 0))

	body := []byte(`{"destination":"U123","events":[{"type":"message","replyToken":"reply-1","webhookEventId":"evt-link-1","mode":"active","deliveryContext":{"isRedelivery":false},"source":{"type":"user","userId":"U-link"},"message":{"id":"msg-link-1","type":"text","text":"ผูก ` + displayCode + `"}}]}`)
	req := httptest.NewRequest(http.MethodPost, "/webhook/line", bytes.NewReader(body))
	req.Header.Set(lineSignatureHeader, signedWebhookPayload("test-secret", body))
	rec := httptest.NewRecorder()

	service.handleWebhook(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	select {
	case reply := <-replyReceived:
		if !bytes.Contains([]byte(reply.Text), []byte("ผูก LINE สำเร็จแล้ว")) {
			t.Fatalf("unexpected link reply text: %q", reply.Text)
		}
		if !bytes.Contains([]byte(reply.Text), []byte("https://sso.example/r/")) {
			t.Fatalf("expected review url in link reply, got %q", reply.Text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line link reply")
	}

	identity, err := dataStore.GetLineIdentityByLineUserID("U-link")
	if err != nil {
		t.Fatalf("load linked identity: %v", err)
	}
	if identity.UserID != user.ID {
		t.Fatalf("expected linked user id %d, got %d", user.ID, identity.UserID)
	}
	if identity.LineDisplayName != "Link Tester" {
		t.Fatalf("expected profile display name, got %q", identity.LineDisplayName)
	}
}

func TestSendImageAckPushesToSource(t *testing.T) {
	pushReceived := make(chan string, 1)

	lineServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/message/push" {
			t.Fatalf("unexpected line path: %s", r.URL.Path)
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read line request body: %v", err)
		}

		var payload linePushRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal line push payload: %v", err)
		}
		if payload.To != "U-image" {
			t.Fatalf("unexpected push target: %q", payload.To)
		}
		pushReceived <- payload.Messages[0].Text
		w.WriteHeader(http.StatusOK)
	}))
	defer lineServer.Close()

	service := New(Config{
		Enabled:            true,
		DatabaseURL:        "postgres://unused",
		ChannelSecret:      "test-secret",
		ChannelAccessToken: "line-token",
		MaxBodyBytes:       1 << 20,
		StorageDir:         t.TempDir(),
		ChatReplyEnabled:   true,
		LineAPIBaseURL:     lineServer.URL,
	}, nil, log.New(io.Discard, "", 0))

	err := service.sendImageAck(context.Background(), webhookEvent{
		ReplyToken: "reply-1",
		Source: webhookSource{
			Type:   "user",
			UserID: "U-image",
		},
	})
	if err != nil {
		t.Fatalf("send image ack: %v", err)
	}

	select {
	case pushed := <-pushReceived:
		if pushed != defaultImageAckReply {
			t.Fatalf("unexpected pushed ack: %q", pushed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for line image ack push")
	}
}

func TestChooseAggregateLabelsIgnoresPageMarkers(t *testing.T) {
	combined := receiptocr.ExtractedReceipt{
		Title:      "ใบเสร็จรับเงิน / ใบกำกับภาษี",
		VendorName: "[page 1]",
	}
	pageFields := []receiptocr.ExtractedReceipt{
		{Title: "ใบเสร็จรับเงิน / ใบกำกับภาษี", VendorName: "makro"},
		{Title: "ใบเสร็จรับเงิน / ใบกำกับภาษี", VendorName: "makro สาขาเชียงใหม่"},
	}

	title, vendor := chooseAggregateLabels(combined, pageFields)
	if title != "ใบเสร็จรับเงิน / ใบกำกับภาษี" {
		t.Fatalf("unexpected title: %q", title)
	}
	if vendor != "makro" {
		t.Fatalf("unexpected vendor: %q", vendor)
	}
}

func TestChooseAggregateLabelsPrefersReadableCandidates(t *testing.T) {
	combined := receiptocr.ExtractedReceipt{
		Title:      "ใ บ เ ส ร็ จ รั บ เ งิ น / ใ บ กำ กับ ภ า ษี",
		VendorName: "ล AR220",
	}
	pageFields := []receiptocr.ExtractedReceipt{
		{Title: "ใ บ เ ส ร็ จ รั บ เ งิ น / ใ บ กำ กับ ภ า ษี", VendorName: "เม ล"},
		{Title: "ใบเสร็จรับเงิน / ใบกำกับภาษี", VendorName: "makro"},
	}

	title, vendor := chooseAggregateLabels(combined, pageFields)
	if title != "ใบเสร็จรับเงิน/ใบกำกับภาษี" {
		t.Fatalf("unexpected normalized title: %q", title)
	}
	if vendor != "makro" {
		t.Fatalf("unexpected readable vendor: %q", vendor)
	}
}

func TestFormatSavedReceiptTextIncludesTitle(t *testing.T) {
	amount := 5610.50
	text := formatSavedReceiptText(store.LineReceipt{
		ReceiptTitle: "ใบเสร็จรับเงิน / ใบกำกับภาษี",
		VendorName:   "makro",
		TotalAmount:  &amount,
		ReceiptDate:  "2026-07-03T00:00:00Z",
		CurrencyCode: "THB",
		PageCount:    2,
	}, "https://myhomegot.com/receipts")

	if !bytes.Contains([]byte(text), []byte("หัวบิล: ใบเสร็จรับเงิน / ใบกำกับภาษี")) {
		t.Fatalf("expected title in saved text, got %q", text)
	}
	if !bytes.Contains([]byte(text), []byte("จำนวนแผ่น: 2")) {
		t.Fatalf("expected page count in saved text, got %q", text)
	}
	if !bytes.Contains([]byte(text), []byte("ร้านค้า: makro")) {
		t.Fatalf("expected vendor in saved text, got %q", text)
	}
	if !bytes.Contains([]byte(text), []byte("วันที่: 03/07/2026")) {
		t.Fatalf("expected formatted date in saved text, got %q", text)
	}
	if !bytes.Contains([]byte(text), []byte("**00:00:00**")) {
		t.Fatalf("expected formatted time in saved text, got %q", text)
	}
}

func signedWebhookPayload(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
