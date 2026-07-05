package linebot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const DefaultAPIBaseURL = "https://api.line.me/v2/bot"

type Service struct {
	AccessToken string
	APIBaseURL  string
	HTTPClient  *http.Client
}

type pushRequest struct {
	To       string        `json:"to"`
	Messages []textMessage `json:"messages"`
}

type textMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (s Service) PushText(ctx context.Context, target, text string) error {
	if strings.TrimSpace(s.AccessToken) == "" {
		return fmt.Errorf("LINE_CHANNEL_ACCESS_TOKEN is not configured")
	}

	httpClient := s.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}

	body, err := json.Marshal(pushRequest{
		To: strings.TrimSpace(target),
		Messages: []textMessage{{
			Type: "text",
			Text: LimitText(text),
		}},
	})
	if err != nil {
		return fmt.Errorf("marshal line push request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(firstNonEmpty(strings.TrimSpace(s.APIBaseURL), DefaultAPIBaseURL), "/")+"/message/push", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create line push request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.AccessToken))
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request line push api: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("line push api failed: status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	return nil
}

func LimitText(text string) string {
	trimmed := strings.TrimSpace(text)
	runes := []rune(trimmed)
	if len(runes) > 4900 {
		return strings.TrimSpace(string(runes[:4900]))
	}
	return trimmed
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
