ALTER TABLE line_receipts
    ADD COLUMN IF NOT EXISTS receipt_set_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_line_receipts_receipt_set_id
    ON line_receipts (receipt_set_id);

CREATE TABLE IF NOT EXISTS line_receipt_pages (
    id BIGSERIAL PRIMARY KEY,
    receipt_id BIGINT NOT NULL REFERENCES line_receipts(id) ON DELETE CASCADE,
    line_message_id TEXT NOT NULL UNIQUE,
    page_number INTEGER NOT NULL,
    image_path TEXT NOT NULL DEFAULT '',
    image_mime_type TEXT NOT NULL DEFAULT '',
    ocr_text TEXT NOT NULL DEFAULT '',
    processing_status TEXT NOT NULL DEFAULT 'pending'
        CHECK (processing_status IN ('pending', 'processing', 'processed', 'failed', 'skipped')),
    processing_error TEXT NOT NULL DEFAULT '',
    raw_event JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_line_receipt_pages_receipt_id_page_number
    ON line_receipt_pages (receipt_id, page_number ASC);
