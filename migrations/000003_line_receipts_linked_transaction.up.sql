ALTER TABLE line_receipts
    ADD COLUMN IF NOT EXISTS linked_transaction_id BIGINT REFERENCES transactions(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_line_receipts_linked_transaction_id
    ON line_receipts (linked_transaction_id);
