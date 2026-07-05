# Shop Finance Webhook

LINE receipt webhook service for the shop finance system.

## What it does
- Receives LINE webhook events
- Saves receipt images
- Runs OCR with Tesseract
- Stores raw OCR text and parsed receipt data
- Optionally replies to LINE chats

## Main Paths
- `cmd/line-receipt-webhook`: webhook entrypoint
- `internal/clock`: timezone helpers
- `internal/linehook`: webhook, OCR, and reply logic
- `internal/receiptocr`: OCR text extraction helpers
- `internal/services`: LINE notification helpers
- `internal/store`: PostgreSQL data access
- `pkg/db`: PostgreSQL bootstrap
- `migrations`: database migrations

## Requirements
- Go 1.24+
- PostgreSQL
- Tesseract OCR

## Environment
Use `.env.example` as a starting point.

Important variables:
- `LINE_RECEIPT_ENABLED`
- `LINE_RECEIPT_DATABASE_URL` or `SHOP_FINANCE_DATABASE_URL`
- `LINE_CHANNEL_SECRET`
- `LINE_CHANNEL_ACCESS_TOKEN`
- `LINE_RECEIPT_STORAGE_DIR`
- `LINE_RECEIPT_OCR_COMMAND`
- `LINE_RECEIPT_OCR_LANGS`
- `LINE_CHAT_REPLY_ENABLED`
- `OPENAI_API_KEY`

## Run
```bash
go test ./...
go run ./cmd/line-receipt-webhook
```

## Build
```bash
go build ./cmd/line-receipt-webhook
```

## Notes
- This repo is the webhook only.
- The backend lives in `shop-finance-backend`.
- The frontend lives in `shop-finance-frontend`.
