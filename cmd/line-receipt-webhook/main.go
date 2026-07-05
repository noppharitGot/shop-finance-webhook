package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/user/shop-finance-manager/internal/clock"
	"github.com/user/shop-finance-manager/internal/linehook"
	"github.com/user/shop-finance-manager/internal/store"
)

const defaultPort = "8090"

func main() {
	time.Local = clock.Bangkok()

	config := linehook.Config{
		Enabled:            getenv("LINE_RECEIPT_ENABLED", "false") == "true",
		ListenAddr:         linehook.NormalizeListenAddr(getenv("LINE_RECEIPT_PORT", getenv("PORT", defaultPort))),
		DatabaseURL:        getenv("LINE_RECEIPT_DATABASE_URL", getenv("SHOP_FINANCE_DATABASE_URL", getenv("DATABASE_URL", ""))),
		ChannelSecret:      getenv("LINE_CHANNEL_SECRET", ""),
		ChannelAccessToken: getenv("LINE_CHANNEL_ACCESS_TOKEN", ""),
		LineAPIBaseURL:     getenv("LINE_REPLY_API_BASE_URL", ""),
		StorageDir:         getenv("LINE_RECEIPT_STORAGE_DIR", "/data/line-receipts"),
		OCRCommand:         getenv("LINE_RECEIPT_OCR_COMMAND", "tesseract"),
		OCRLanguages:       getenv("LINE_RECEIPT_OCR_LANGS", "tha+eng"),
		OCRTimeout:         25 * time.Second,
		MaxBodyBytes:       5 << 20,
		ChatReplyEnabled:   getenv("LINE_CHAT_REPLY_ENABLED", "false") == "true",
		AIEnabled:          getenv("LINE_AI_ENABLED", "false") == "true",
		OpenAIAPIKey:       getenv("OPENAI_API_KEY", ""),
		OpenAIBaseURL:      getenv("OPENAI_BASE_URL", ""),
		AIModel:            getenv("LINE_AI_MODEL", ""),
		AIAllowedIntents:   getenv("LINE_AI_ALLOWED_INTENTS", ""),
		AISystemPrompt:     getenv("LINE_AI_SYSTEM_PROMPT", ""),
		FallbackReplyText:  getenv("LINE_FALLBACK_REPLY_TEXT", ""),
		ImageAckText:       getenv("LINE_IMAGE_ACK_TEXT", ""),
		ReviewPageURL:      getenv("LINE_REVIEW_PAGE_URL", ""),
		SSOBaseURL:         getenv("LINE_SSO_BASE_URL", ""),
	}

	if err := linehook.ValidateConfig(config); err != nil {
		log.Fatal(err)
	}

	dataStore, err := store.New(config.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer dataStore.Close()

	service := linehook.New(config, dataStore, log.New(os.Stdout, "[line-receipt] ", log.LstdFlags|log.Lmsgprefix))

	httpServer := &http.Server{
		Addr:              config.ListenAddr,
		Handler:           service.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Starting LINE receipt webhook service on %s (enabled=%v)", config.ListenAddr, config.Enabled)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("ListenAndServe: ", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}
}

func getenv(key, fallback string) string {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}
	return value
}
