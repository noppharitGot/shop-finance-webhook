# Shop Finance Manager

## Architecture
- Based on `rest-api-postgresql-pro-standards`
- Features:
    - Auth (JWT)
    - Transactions (Income/Expense)
    - Reports (Aggregated queries)
    - Bill OCR
    - Separate LINE Official Account receipt webhook service

## Structure
- `cmd/api`: Main entry
- `cmd/line-receipt-webhook`: Separate LINE Messaging API webhook service for receipt intake
- `internal/auth`: Authentication logic
- `internal/finance`: Transaction management
- `internal/linehook`: LINE webhook + OCR + receipt field extraction
- `internal/report`: Financial reporting logic
- `internal/store`: Active PostgreSQL-backed data access layer for the first working slice
- `pkg/db`: PostgreSQL connection bootstrap

## Current Runtime
- Backend now runs against PostgreSQL, not SQLite.
- Runtime env required by the backend:
  - `SHOP_FINANCE_DATABASE_URL` or `DATABASE_URL`
  - `SHOP_FINANCE_JWT_SECRET`
  - optional `LINE_CHANNEL_ACCESS_TOKEN`, `LINE_REPLY_API_BASE_URL` for sending LINE confirmation after web approval
  - optional `SHOP_FINANCE_PORT` or `PORT`
- Runtime env for the LINE receipt service:
  - `LINE_RECEIPT_ENABLED`
  - `LINE_RECEIPT_DATABASE_URL`
  - `LINE_CHANNEL_SECRET`
  - `LINE_CHANNEL_ACCESS_TOKEN`
  - optional `LINE_CHAT_REPLY_ENABLED`, `LINE_AI_ENABLED`, `LINE_AI_MODEL`, `LINE_AI_SYSTEM_PROMPT`
  - optional `LINE_FALLBACK_REPLY_TEXT`, `LINE_IMAGE_ACK_TEXT`, `LINE_REVIEW_PAGE_URL`, `LINE_SSO_BASE_URL`
  - optional `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `LINE_REPLY_API_BASE_URL`
  - optional `LINE_RECEIPT_PORT`, `LINE_RECEIPT_STORAGE_DIR`, `LINE_RECEIPT_OCR_COMMAND`, `LINE_RECEIPT_OCR_LANGS`
- Local test database URL:
  - `postgres://shop_finance_app:shop_finance_dev@127.0.0.1:5432/shop_finance_manager_test?sslmode=disable`

## Current Working Slice
- Register / login with JWT
- Create and list transactions
- Summary reporting
- Dashboard aggregate endpoint
- OCR status placeholder
- LINE Messaging API webhook can receive image receipts, save the image file, OCR it locally with Tesseract (`tha+eng` by default), and store raw text + parsed header/title + amount + date + vendor in `line_receipts`

## Deployment Packaging
- `docker-compose.yml`: production-oriented local stack for PostgreSQL + backend + frontend
- `docker-compose.dev.yml`: development stack with mounted source code
- `Dockerfile.backend`: backend image build
- `Dockerfile.line-webhook`: LINE receipt webhook image build with local Tesseract OCR
- `web/Dockerfile`: frontend image build
- `.env.example`: runtime template
- `scripts/deploy.sh`: boot the packaged stack
- `scripts/dev.sh`: boot the dev stack
- Production-like boot path:
  1. `cp .env.example .env`
  2. set a real `SHOP_FINANCE_JWT_SECRET`
  3. `./scripts/deploy.sh`

## LINE Receipt Webhook Notes
- Webhook endpoint path: `/webhook/line`
- Health endpoints:
  - `/health`
  - `/ready`
- File storage default: `/data/line-receipts`
- Database table: `line_receipts`
- Service is safe to deploy disabled first with `LINE_RECEIPT_ENABLED=false`
- To enable it for a real LINE channel:
  1. set `LINE_RECEIPT_ENABLED=true`
  2. set `LINE_CHANNEL_SECRET`
  3. set `LINE_CHANNEL_ACCESS_TOKEN`
  4. expose the service over HTTPS from the public internet
  5. point the LINE Developers Messaging API webhook URL to `https://<your-domain>/webhook/line`
- Optional LINE chat reply mode:
  - set `LINE_CHAT_REPLY_ENABLED=true` to reply in-chat to text and image events
  - without AI, the webhook can still reply intelligently with rule-based Thai guidance, quick-reply buttons, and latest-receipt status lookup from PostgreSQL
  - set `LINE_AI_ENABLED=true` and `OPENAI_API_KEY` to generate AI text replies through the OpenAI Responses API
  - set `LINE_REVIEW_PAGE_URL` if the review page should point somewhere other than `https://myhomegot.com/receipts`
  - set `LINE_SSO_BASE_URL` if the LINE quick links should point somewhere other than `https://myhomegot.com`
  - if `LINE_CHAT_REPLY_ENABLED=true` but no working OpenAI key is present, the webhook now falls back to a smart non-AI mode: menu/help replies, send-receipt guidance, review-page link, and latest receipt status when available
