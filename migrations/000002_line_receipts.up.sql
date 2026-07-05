CREATE TABLE IF NOT EXISTS line_receipts (
    id BIGSERIAL PRIMARY KEY,
    line_message_id TEXT NOT NULL UNIQUE,
    line_user_id TEXT,
    line_group_id TEXT,
    line_room_id TEXT,
    reply_token TEXT,
    event_type TEXT NOT NULL DEFAULT 'message',
    message_type TEXT NOT NULL DEFAULT 'image',
    source_type TEXT NOT NULL DEFAULT 'user',
    image_path TEXT NOT NULL DEFAULT '',
    image_mime_type TEXT NOT NULL DEFAULT '',
    ocr_text TEXT NOT NULL DEFAULT '',
    receipt_title TEXT NOT NULL DEFAULT '',
    total_amount NUMERIC(12, 2),
    receipt_date TIMESTAMPTZ,
    vendor_name TEXT NOT NULL DEFAULT '',
    currency_code TEXT NOT NULL DEFAULT 'THB',
    processing_status TEXT NOT NULL DEFAULT 'pending'
        CHECK (processing_status IN ('pending', 'processing', 'processed', 'failed', 'skipped')),
    processing_error TEXT NOT NULL DEFAULT '',
    raw_event JSONB NOT NULL DEFAULT '{}'::jsonb,
    processed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_line_receipts_status_created_at
    ON line_receipts (processing_status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_line_receipts_line_user_created_at
    ON line_receipts (line_user_id, created_at DESC);
