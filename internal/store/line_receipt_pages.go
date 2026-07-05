package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

var ErrReceiptPageNotFound = errors.New("line receipt page not found")

type LineReceiptPage struct {
	ID               int64           `json:"id"`
	ReceiptID        int64           `json:"receipt_id"`
	LineMessageID    string          `json:"line_message_id"`
	PageNumber       int             `json:"page_number"`
	ImagePath        string          `json:"image_path"`
	ImageMimeType    string          `json:"image_mime_type"`
	OCRText          string          `json:"ocr_text"`
	ProcessingStatus string          `json:"processing_status"`
	ProcessingError  string          `json:"processing_error"`
	RawEvent         json.RawMessage `json:"raw_event"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
}

type LineReceiptPageInput struct {
	LineMessageID string
	ImagePath     string
	ImageMimeType string
	RawEvent      []byte
}

type LineReceiptPageResultInput struct {
	ImagePath       string
	ImageMimeType   string
	OCRText         string
	ProcessingState string
	ProcessingError string
}

type LineReceiptAggregateInput struct {
	ImagePath       string
	ImageMimeType   string
	OCRText         string
	ReceiptTitle    string
	TotalAmount     *float64
	ReceiptDate     *time.Time
	VendorName      string
	CurrencyCode    string
	ProcessingState string
	ProcessingError string
}

func (s *Store) ensurePrimaryLineReceiptPage(receiptID int64, input LineReceiptInput) error {
	rawEvent := input.RawEvent
	if len(rawEvent) == 0 {
		rawEvent = []byte(`{}`)
	}

	_, err := s.db.Exec(
		`INSERT INTO line_receipt_pages (
			receipt_id, line_message_id, page_number, image_path, image_mime_type, raw_event
		)
		VALUES ($1, $2, 1, '', '', $3::jsonb)
		ON CONFLICT (line_message_id) DO UPDATE SET
			raw_event = EXCLUDED.raw_event,
			updated_at = NOW()`,
		receiptID,
		strings.TrimSpace(input.LineMessageID),
		string(rawEvent),
	)
	if err != nil {
		return fmt.Errorf("ensure primary receipt page: %w", err)
	}
	return nil
}

func (s *Store) AddLineReceiptPage(receiptID int64, input LineReceiptPageInput) (LineReceiptPage, error) {
	rawEvent := input.RawEvent
	if len(rawEvent) == 0 {
		rawEvent = []byte(`{}`)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return LineReceiptPage{}, fmt.Errorf("begin add line receipt page: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var pageNumber int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(page_number), 0) + 1 FROM line_receipt_pages WHERE receipt_id = $1`,
		receiptID,
	).Scan(&pageNumber); err != nil {
		return LineReceiptPage{}, fmt.Errorf("next page number: %w", err)
	}

	var page LineReceiptPage
	if err := tx.QueryRow(
		`INSERT INTO line_receipt_pages (
			receipt_id, line_message_id, page_number, image_path, image_mime_type, raw_event
		)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
		RETURNING id, receipt_id, line_message_id, page_number, image_path, image_mime_type,
		          ocr_text, processing_status, processing_error, raw_event,
		          TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		          TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		receiptID,
		strings.TrimSpace(input.LineMessageID),
		pageNumber,
		strings.TrimSpace(input.ImagePath),
		strings.TrimSpace(input.ImageMimeType),
		string(rawEvent),
	).Scan(
		&page.ID,
		&page.ReceiptID,
		&page.LineMessageID,
		&page.PageNumber,
		&page.ImagePath,
		&page.ImageMimeType,
		&page.OCRText,
		&page.ProcessingStatus,
		&page.ProcessingError,
		&page.RawEvent,
		&page.CreatedAt,
		&page.UpdatedAt,
	); err != nil {
		return LineReceiptPage{}, fmt.Errorf("insert line receipt page: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return LineReceiptPage{}, fmt.Errorf("commit add line receipt page: %w", err)
	}

	return page, nil
}

func (s *Store) GetLineReceiptPageByMessageID(lineMessageID string) (LineReceiptPage, error) {
	var page LineReceiptPage
	err := s.db.QueryRow(
		`SELECT id, receipt_id, line_message_id, page_number, image_path, image_mime_type,
		        ocr_text, processing_status, processing_error, raw_event,
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM line_receipt_pages
		 WHERE line_message_id = $1`,
		strings.TrimSpace(lineMessageID),
	).Scan(
		&page.ID,
		&page.ReceiptID,
		&page.LineMessageID,
		&page.PageNumber,
		&page.ImagePath,
		&page.ImageMimeType,
		&page.OCRText,
		&page.ProcessingStatus,
		&page.ProcessingError,
		&page.RawEvent,
		&page.CreatedAt,
		&page.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineReceiptPage{}, ErrReceiptPageNotFound
		}
		return LineReceiptPage{}, fmt.Errorf("get line receipt page by message id: %w", err)
	}
	return page, nil
}

func (s *Store) ListLineReceiptPages(receiptID int64) ([]LineReceiptPage, error) {
	rows, err := s.db.Query(
		`SELECT id, receipt_id, line_message_id, page_number, image_path, image_mime_type,
		        ocr_text, processing_status, processing_error, raw_event,
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM line_receipt_pages
		 WHERE receipt_id = $1
		 ORDER BY page_number ASC`,
		receiptID,
	)
	if err != nil {
		return nil, fmt.Errorf("list line receipt pages: %w", err)
	}
	defer rows.Close()

	pages := make([]LineReceiptPage, 0, 4)
	for rows.Next() {
		var page LineReceiptPage
		if err := rows.Scan(
			&page.ID,
			&page.ReceiptID,
			&page.LineMessageID,
			&page.PageNumber,
			&page.ImagePath,
			&page.ImageMimeType,
			&page.OCRText,
			&page.ProcessingStatus,
			&page.ProcessingError,
			&page.RawEvent,
			&page.CreatedAt,
			&page.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan line receipt page: %w", err)
		}
		pages = append(pages, page)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate line receipt pages: %w", err)
	}
	return pages, nil
}

func (s *Store) MarkLineReceiptPageProcessing(lineMessageID string) error {
	_, err := s.db.Exec(
		`UPDATE line_receipt_pages
		 SET processing_status = 'processing',
		     processing_error = '',
		     updated_at = NOW()
		 WHERE line_message_id = $1`,
		strings.TrimSpace(lineMessageID),
	)
	if err != nil {
		return fmt.Errorf("mark line receipt page processing: %w", err)
	}
	return nil
}

func (s *Store) CompleteLineReceiptPage(lineMessageID string, input LineReceiptPageResultInput) error {
	_, err := s.db.Exec(
		`UPDATE line_receipt_pages
		 SET image_path = COALESCE(NULLIF($2, ''), image_path),
		     image_mime_type = COALESCE(NULLIF($3, ''), image_mime_type),
		     ocr_text = $4,
		     processing_status = $5,
		     processing_error = $6,
		     updated_at = NOW()
		 WHERE line_message_id = $1`,
		strings.TrimSpace(lineMessageID),
		strings.TrimSpace(input.ImagePath),
		strings.TrimSpace(input.ImageMimeType),
		input.OCRText,
		defaultString(input.ProcessingState, "processed"),
		strings.TrimSpace(input.ProcessingError),
	)
	if err != nil {
		return fmt.Errorf("complete line receipt page: %w", err)
	}
	return nil
}

func (s *Store) SetLineReceiptAggregate(id int64, input LineReceiptAggregateInput) error {
	status := defaultString(input.ProcessingState, "processed")
	currencyCode := defaultString(strings.TrimSpace(strings.ToUpper(input.CurrencyCode)), "THB")

	var amount sql.NullFloat64
	if input.TotalAmount != nil {
		amount = sql.NullFloat64{Float64: *input.TotalAmount, Valid: true}
	}

	var receiptDate sql.NullTime
	if input.ReceiptDate != nil {
		receiptDate = sql.NullTime{Time: input.ReceiptDate.UTC(), Valid: true}
	}

	var processedAt sql.NullTime
	if status == "processed" {
		processedAt = sql.NullTime{Time: time.Now().UTC(), Valid: true}
	}

	_, err := s.db.Exec(
		`UPDATE line_receipts
		 SET image_path = COALESCE(NULLIF($2, ''), image_path),
		     image_mime_type = COALESCE(NULLIF($3, ''), image_mime_type),
		     ocr_text = $4,
		     receipt_title = $5,
		     total_amount = $6,
		     receipt_date = $7,
		     vendor_name = $8,
		     currency_code = $9,
		     processing_status = $10,
		     processing_error = $11,
		     processed_at = $12,
		     updated_at = NOW()
		 WHERE id = $1`,
		id,
		strings.TrimSpace(input.ImagePath),
		strings.TrimSpace(input.ImageMimeType),
		input.OCRText,
		strings.TrimSpace(input.ReceiptTitle),
		amount,
		receiptDate,
		strings.TrimSpace(input.VendorName),
		currencyCode,
		status,
		strings.TrimSpace(input.ProcessingError),
		processedAt,
	)
	if err != nil {
		return fmt.Errorf("set line receipt aggregate: %w", err)
	}
	return nil
}

func (s *Store) FindOpenLineReceiptSetBySource(lineUserID, lineGroupID, lineRoomID string, within time.Duration) (LineReceipt, error) {
	if within <= 0 {
		within = 10 * time.Minute
	}
	var query string
	var arg string
	switch {
	case strings.TrimSpace(lineUserID) != "":
		query = lineReceiptSelectPrefix + `
		 FROM line_receipts
		 WHERE line_user_id = $1
		   AND confirmed_at IS NULL
		   AND linked_transaction_id IS NULL
		   AND created_at >= NOW() - ($2 * INTERVAL '1 second')
		 ORDER BY created_at DESC
		 LIMIT 1`
		arg = strings.TrimSpace(lineUserID)
	case strings.TrimSpace(lineGroupID) != "":
		query = lineReceiptSelectPrefix + `
		 FROM line_receipts
		 WHERE line_group_id = $1
		   AND confirmed_at IS NULL
		   AND linked_transaction_id IS NULL
		   AND created_at >= NOW() - ($2 * INTERVAL '1 second')
		 ORDER BY created_at DESC
		 LIMIT 1`
		arg = strings.TrimSpace(lineGroupID)
	case strings.TrimSpace(lineRoomID) != "":
		query = lineReceiptSelectPrefix + `
		 FROM line_receipts
		 WHERE line_room_id = $1
		   AND confirmed_at IS NULL
		   AND linked_transaction_id IS NULL
		   AND created_at >= NOW() - ($2 * INTERVAL '1 second')
		 ORDER BY created_at DESC
		 LIMIT 1`
		arg = strings.TrimSpace(lineRoomID)
	default:
		return LineReceipt{}, ErrReceiptNotFound
	}

	var receipt LineReceipt
	row := &lineReceiptRow{receipt: &receipt}
	err := s.db.QueryRow(query, arg, int64(within.Seconds())).Scan(scanLineReceiptRow(row)...)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineReceipt{}, ErrReceiptNotFound
		}
		return LineReceipt{}, fmt.Errorf("find open line receipt set by source: %w", err)
	}
	row.finalize()
	return receipt, nil
}

func (s *Store) ReadLineReceiptImagePage(id int64, pageNumber int) ([]byte, string, error) {
	pages, err := s.ListLineReceiptPages(id)
	if err != nil {
		return nil, "", err
	}
	if len(pages) == 0 {
		receipt, receiptErr := s.GetLineReceiptByID(id)
		if receiptErr != nil {
			return nil, "", receiptErr
		}
		if strings.TrimSpace(receipt.ImagePath) == "" {
			return nil, "", os.ErrNotExist
		}
		content, readErr := os.ReadFile(receipt.ImagePath)
		if readErr != nil {
			return nil, "", readErr
		}
		mimeType := strings.TrimSpace(receipt.ImageMimeType)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		return content, mimeType, nil
	}

	selected := pages[0]
	if pageNumber > 1 {
		found := false
		for _, page := range pages {
			if page.PageNumber == pageNumber {
				selected = page
				found = true
				break
			}
		}
		if !found {
			return nil, "", os.ErrNotExist
		}
	}
	if strings.TrimSpace(selected.ImagePath) == "" {
		return nil, "", os.ErrNotExist
	}
	content, err := os.ReadFile(selected.ImagePath)
	if err != nil {
		return nil, "", err
	}
	mimeType := strings.TrimSpace(selected.ImageMimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return content, mimeType, nil
}
