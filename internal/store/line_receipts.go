package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrReceiptNotFound      = errors.New("line receipt not found")
	ErrReceiptAlreadyLinked = errors.New("line receipt already linked")
)

type LineReceipt struct {
	ID                  int64             `json:"id"`
	LineMessageID       string            `json:"line_message_id"`
	ReceiptSetID        string            `json:"receipt_set_id"`
	LineUserID          string            `json:"line_user_id"`
	LineGroupID         string            `json:"line_group_id"`
	LineRoomID          string            `json:"line_room_id"`
	ReplyToken          string            `json:"reply_token"`
	EventType           string            `json:"event_type"`
	MessageType         string            `json:"message_type"`
	SourceType          string            `json:"source_type"`
	ImagePath           string            `json:"image_path"`
	ImageMimeType       string            `json:"image_mime_type"`
	OCRText             string            `json:"ocr_text"`
	ReceiptTitle        string            `json:"receipt_title"`
	TotalAmount         *float64          `json:"total_amount,omitempty"`
	ReceiptDate         string            `json:"receipt_date,omitempty"`
	VendorName          string            `json:"vendor_name"`
	CurrencyCode        string            `json:"currency_code"`
	ProcessingStatus    string            `json:"processing_status"`
	ProcessingError     string            `json:"processing_error"`
	RawEvent            json.RawMessage   `json:"raw_event"`
	ProcessedAt         string            `json:"processed_at,omitempty"`
	ConfirmedAt         string            `json:"confirmed_at,omitempty"`
	ConfirmedByUserID   *int64            `json:"confirmed_by_user_id,omitempty"`
	ConfirmedByUsername string            `json:"confirmed_by_username"`
	LinkedTransactionID *int64            `json:"linked_transaction_id,omitempty"`
	PageCount           int               `json:"page_count"`
	Pages               []LineReceiptPage `json:"pages,omitempty"`
	CreatedAt           string            `json:"created_at"`
	UpdatedAt           string            `json:"updated_at"`
}

type LineReceiptInput struct {
	LineMessageID string
	ReceiptSetID  string
	LineUserID    string
	LineGroupID   string
	LineRoomID    string
	ReplyToken    string
	EventType     string
	MessageType   string
	SourceType    string
	ImagePath     string
	ImageMimeType string
	RawEvent      []byte
}

type LineReceiptResultInput struct {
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

type LineReceiptUpdateInput struct {
	ReceiptTitle string
	TotalAmount  *float64
	ReceiptDate  *time.Time
	VendorName   string
	CurrencyCode string
	OCRText      string
}

const lineReceiptSelectPrefix = `SELECT
			id, line_message_id, COALESCE(receipt_set_id, ''), COALESCE(line_user_id, ''), COALESCE(line_group_id, ''), COALESCE(line_room_id, ''),
			COALESCE(reply_token, ''), event_type, message_type, source_type, COALESCE(image_path, ''),
			COALESCE(image_mime_type, ''), COALESCE(ocr_text, ''), COALESCE(receipt_title, ''), total_amount,
			TO_CHAR(receipt_date AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			COALESCE(vendor_name, ''), currency_code, processing_status, COALESCE(processing_error, ''),
			raw_event, TO_CHAR(processed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			TO_CHAR(confirmed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), confirmed_by_user_id, COALESCE(confirmed_by_username, ''),
			linked_transaction_id,
			COALESCE((SELECT COUNT(*) FROM line_receipt_pages p WHERE p.receipt_id = line_receipts.id), 1),
			TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`

func (s *Store) UpsertLineReceipt(input LineReceiptInput) (LineReceipt, error) {
	if strings.TrimSpace(input.LineMessageID) == "" {
		return LineReceipt{}, errors.New("line message id is required")
	}

	rawEvent := input.RawEvent
	if len(rawEvent) == 0 {
		rawEvent = []byte(`{}`)
	}

	var receipt LineReceipt
	row := &lineReceiptRow{receipt: &receipt}

	err := s.db.QueryRow(
		`INSERT INTO line_receipts (
			line_message_id, receipt_set_id, line_user_id, line_group_id, line_room_id, reply_token,
			event_type, message_type, source_type, image_path, image_mime_type, raw_event
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb)
		ON CONFLICT (line_message_id) DO UPDATE SET
			receipt_set_id = COALESCE(NULLIF(EXCLUDED.receipt_set_id, ''), line_receipts.receipt_set_id),
			reply_token = COALESCE(NULLIF(EXCLUDED.reply_token, ''), line_receipts.reply_token),
			raw_event = EXCLUDED.raw_event,
			updated_at = NOW()
		RETURNING
			id, line_message_id, COALESCE(receipt_set_id, ''), COALESCE(line_user_id, ''), COALESCE(line_group_id, ''), COALESCE(line_room_id, ''),
			COALESCE(reply_token, ''), event_type, message_type, source_type, COALESCE(image_path, ''),
			COALESCE(image_mime_type, ''), COALESCE(ocr_text, ''), COALESCE(receipt_title, ''), total_amount,
			TO_CHAR(receipt_date AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			COALESCE(vendor_name, ''), currency_code, processing_status, COALESCE(processing_error, ''),
			raw_event, TO_CHAR(processed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			TO_CHAR(confirmed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), confirmed_by_user_id, COALESCE(confirmed_by_username, ''),
			linked_transaction_id,
			COALESCE((SELECT COUNT(*) FROM line_receipt_pages p WHERE p.receipt_id = line_receipts.id), 1),
			TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		strings.TrimSpace(input.LineMessageID),
		defaultString(strings.TrimSpace(input.ReceiptSetID), strings.TrimSpace(input.LineMessageID)),
		nullableTrim(input.LineUserID),
		nullableTrim(input.LineGroupID),
		nullableTrim(input.LineRoomID),
		nullableTrim(input.ReplyToken),
		defaultString(input.EventType, "message"),
		defaultString(input.MessageType, "image"),
		defaultString(input.SourceType, "user"),
		strings.TrimSpace(input.ImagePath),
		strings.TrimSpace(input.ImageMimeType),
		string(rawEvent),
	).Scan(scanLineReceiptRow(row)...)
	if err != nil {
		return LineReceipt{}, fmt.Errorf("upsert line receipt: %w", err)
	}
	row.finalize()
	if err := s.ensurePrimaryLineReceiptPage(receipt.ID, input); err != nil {
		return LineReceipt{}, err
	}

	return receipt, nil
}

func (s *Store) MarkLineReceiptProcessing(lineMessageID string) error {
	_, err := s.db.Exec(
		`UPDATE line_receipts
		 SET processing_status = 'processing',
		     processing_error = '',
		     updated_at = NOW()
		 WHERE line_message_id = $1`,
		strings.TrimSpace(lineMessageID),
	)
	if err != nil {
		return fmt.Errorf("mark line receipt processing: %w", err)
	}

	return nil
}

func (s *Store) CompleteLineReceipt(lineMessageID string, input LineReceiptResultInput) error {
	if err := s.CompleteLineReceiptPage(lineMessageID, LineReceiptPageResultInput{
		ImagePath:       input.ImagePath,
		ImageMimeType:   input.ImageMimeType,
		OCRText:         input.OCRText,
		ProcessingState: input.ProcessingState,
		ProcessingError: input.ProcessingError,
	}); err != nil && !errors.Is(err, ErrReceiptPageNotFound) {
		return err
	}

	page, pageErr := s.GetLineReceiptPageByMessageID(lineMessageID)
	if pageErr == nil {
		return s.SetLineReceiptAggregate(page.ReceiptID, LineReceiptAggregateInput{
			ImagePath:       input.ImagePath,
			ImageMimeType:   input.ImageMimeType,
			OCRText:         input.OCRText,
			ReceiptTitle:    input.ReceiptTitle,
			TotalAmount:     input.TotalAmount,
			ReceiptDate:     input.ReceiptDate,
			VendorName:      input.VendorName,
			CurrencyCode:    input.CurrencyCode,
			ProcessingState: input.ProcessingState,
			ProcessingError: input.ProcessingError,
		})
	}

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
		 WHERE line_message_id = $1`,
		strings.TrimSpace(lineMessageID),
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
		return fmt.Errorf("complete line receipt: %w", err)
	}

	return nil
}

func (s *Store) GetLineReceiptByMessageID(lineMessageID string) (LineReceipt, error) {
	var receipt LineReceipt
	row := &lineReceiptRow{receipt: &receipt}

	err := s.db.QueryRow(
		lineReceiptSelectPrefix+`
		 FROM line_receipts
		 WHERE line_message_id = $1`,
		strings.TrimSpace(lineMessageID),
	).Scan(scanLineReceiptRow(row)...)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineReceipt{}, ErrReceiptNotFound
		}
		return LineReceipt{}, fmt.Errorf("get line receipt by message id: %w", err)
	}
	row.finalize()

	return receipt, nil
}

func (s *Store) GetLineReceiptByID(id int64) (LineReceipt, error) {
	var receipt LineReceipt
	row := &lineReceiptRow{receipt: &receipt}

	err := s.db.QueryRow(
		lineReceiptSelectPrefix+`
		 FROM line_receipts
		 WHERE id = $1`,
		id,
	).Scan(scanLineReceiptRow(row)...)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineReceipt{}, ErrReceiptNotFound
		}
		return LineReceipt{}, fmt.Errorf("get line receipt by id: %w", err)
	}
	row.finalize()
	if pages, pagesErr := s.ListLineReceiptPages(receipt.ID); pagesErr == nil {
		receipt.Pages = pages
	}

	return receipt, nil
}

func (s *Store) ListLineReceipts(limit int) ([]LineReceipt, error) {
	if limit <= 0 || limit > 100 {
		limit = 24
	}

	rows, err := s.db.Query(
		lineReceiptSelectPrefix+`
		 FROM line_receipts
		 ORDER BY created_at DESC
		 LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list line receipts: %w", err)
	}
	defer rows.Close()

	receipts := make([]LineReceipt, 0, limit)
	for rows.Next() {
		var receipt LineReceipt
		row := &lineReceiptRow{receipt: &receipt}

		if err := rows.Scan(scanLineReceiptRow(row)...); err != nil {
			return nil, fmt.Errorf("scan line receipt: %w", err)
		}
		row.finalize()
		receipts = append(receipts, receipt)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate line receipts: %w", err)
	}

	return receipts, nil
}

func (s *Store) GetLatestLineReceiptBySource(lineUserID, lineGroupID, lineRoomID string) (LineReceipt, error) {
	var (
		query string
		arg   string
	)

	switch {
	case strings.TrimSpace(lineUserID) != "":
		query = lineReceiptSelectPrefix + `
		 FROM line_receipts
		 WHERE line_user_id = $1
		 ORDER BY created_at DESC
		 LIMIT 1`
		arg = strings.TrimSpace(lineUserID)
	case strings.TrimSpace(lineGroupID) != "":
		query = lineReceiptSelectPrefix + `
		 FROM line_receipts
		 WHERE line_group_id = $1
		 ORDER BY created_at DESC
		 LIMIT 1`
		arg = strings.TrimSpace(lineGroupID)
	case strings.TrimSpace(lineRoomID) != "":
		query = lineReceiptSelectPrefix + `
		 FROM line_receipts
		 WHERE line_room_id = $1
		 ORDER BY created_at DESC
		 LIMIT 1`
		arg = strings.TrimSpace(lineRoomID)
	default:
		return LineReceipt{}, ErrReceiptNotFound
	}

	var receipt LineReceipt
	row := &lineReceiptRow{receipt: &receipt}

	err := s.db.QueryRow(query, arg).Scan(scanLineReceiptRow(row)...)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineReceipt{}, ErrReceiptNotFound
		}
		return LineReceipt{}, fmt.Errorf("get latest line receipt by source: %w", err)
	}
	row.finalize()

	return receipt, nil
}

func (s *Store) UpdateLineReceipt(id int64, input LineReceiptUpdateInput) (LineReceipt, error) {
	var amount sql.NullFloat64
	if input.TotalAmount != nil {
		amount = sql.NullFloat64{Float64: *input.TotalAmount, Valid: true}
	}

	var receiptDate sql.NullTime
	if input.ReceiptDate != nil {
		receiptDate = sql.NullTime{Time: input.ReceiptDate.UTC(), Valid: true}
	}

	result, err := s.db.Exec(
		`UPDATE line_receipts
		 SET receipt_title = $2,
		     total_amount = $3,
		     receipt_date = $4,
		     vendor_name = $5,
		     currency_code = $6,
		     ocr_text = $7,
		     updated_at = NOW()
		 WHERE id = $1`,
		id,
		strings.TrimSpace(input.ReceiptTitle),
		amount,
		receiptDate,
		strings.TrimSpace(input.VendorName),
		defaultString(strings.TrimSpace(strings.ToUpper(input.CurrencyCode)), "THB"),
		input.OCRText,
	)
	if err != nil {
		return LineReceipt{}, fmt.Errorf("update line receipt: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return LineReceipt{}, fmt.Errorf("update line receipt rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return LineReceipt{}, ErrReceiptNotFound
	}

	return s.GetLineReceiptByID(id)
}

func (s *Store) LinkLineReceiptToTransaction(id, transactionID int64) error {
	receipt, err := s.GetLineReceiptByID(id)
	if err != nil {
		return err
	}
	if receipt.LinkedTransactionID != nil {
		return ErrReceiptAlreadyLinked
	}

	result, err := s.db.Exec(
		`UPDATE line_receipts
		 SET linked_transaction_id = $2,
		     updated_at = NOW()
		 WHERE id = $1
		   AND linked_transaction_id IS NULL`,
		id,
		transactionID,
	)
	if err != nil {
		return fmt.Errorf("link line receipt to transaction: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("link line receipt rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return ErrReceiptNotFound
	}

	return nil
}

func (s *Store) ConfirmLineReceipt(id, userID int64, username string) error {
	result, err := s.db.Exec(
		`UPDATE line_receipts
		 SET confirmed_at = NOW(),
		     confirmed_by_user_id = $2,
		     confirmed_by_username = $3,
		     updated_at = NOW()
		 WHERE id = $1`,
		id,
		userID,
		strings.TrimSpace(username),
	)
	if err != nil {
		return fmt.Errorf("confirm line receipt: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("confirm line receipt rows affected: %w", err)
	}
	if rowsAffected == 0 {
		return ErrReceiptNotFound
	}

	return nil
}

func (s *Store) ReadLineReceiptImage(id int64) ([]byte, string, error) {
	return s.ReadLineReceiptImagePage(id, 1)
}

func nullableTrim(value string) any {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	return trimmed
}

func defaultString(value, fallback string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func scanLineReceiptRow(row *lineReceiptRow) []any {
	receipt := row.receipt
	return []any{
		&receipt.ID,
		&receipt.LineMessageID,
		&receipt.ReceiptSetID,
		&receipt.LineUserID,
		&receipt.LineGroupID,
		&receipt.LineRoomID,
		&receipt.ReplyToken,
		&receipt.EventType,
		&receipt.MessageType,
		&receipt.SourceType,
		&receipt.ImagePath,
		&receipt.ImageMimeType,
		&receipt.OCRText,
		&receipt.ReceiptTitle,
		&row.amount,
		&row.receiptDate,
		&receipt.VendorName,
		&receipt.CurrencyCode,
		&receipt.ProcessingStatus,
		&receipt.ProcessingError,
		&row.raw,
		&row.processedAt,
		&row.confirmedAt,
		&row.confirmedByUserID,
		&receipt.ConfirmedByUsername,
		&row.linkedTransactionID,
		&receipt.PageCount,
		&receipt.CreatedAt,
		&receipt.UpdatedAt,
	}
}

type lineReceiptRow struct {
	receipt             *LineReceipt
	amount              sql.NullFloat64
	receiptDate         sql.NullString
	processedAt         sql.NullString
	confirmedAt         sql.NullString
	confirmedByUserID   sql.NullInt64
	linkedTransactionID sql.NullInt64
	raw                 json.RawMessage
}

func (row *lineReceiptRow) finalize() {
	if row.amount.Valid {
		row.receipt.TotalAmount = &row.amount.Float64
	} else {
		row.receipt.TotalAmount = nil
	}
	if row.receiptDate.Valid {
		row.receipt.ReceiptDate = row.receiptDate.String
	} else {
		row.receipt.ReceiptDate = ""
	}
	if row.processedAt.Valid {
		row.receipt.ProcessedAt = row.processedAt.String
	} else {
		row.receipt.ProcessedAt = ""
	}
	if row.confirmedAt.Valid {
		row.receipt.ConfirmedAt = row.confirmedAt.String
	} else {
		row.receipt.ConfirmedAt = ""
	}
	if row.confirmedByUserID.Valid {
		value := row.confirmedByUserID.Int64
		row.receipt.ConfirmedByUserID = &value
	} else {
		row.receipt.ConfirmedByUserID = nil
	}
	if row.linkedTransactionID.Valid {
		value := row.linkedTransactionID.Int64
		row.receipt.LinkedTransactionID = &value
	} else {
		row.receipt.LinkedTransactionID = nil
	}
	if row.receipt.PageCount <= 0 {
		row.receipt.PageCount = 1
	}
	row.receipt.RawEvent = row.raw
}
