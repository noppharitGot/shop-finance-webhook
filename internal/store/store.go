package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/user/shop-finance-manager/internal/finance"
	"github.com/user/shop-finance-manager/internal/report"
	projectdb "github.com/user/shop-finance-manager/pkg/db"
)

var (
	ErrNotFound             = errors.New("not found")
	ErrSetupAlreadyComplete = errors.New("setup already complete")
)

type Store struct {
	db *sql.DB
}

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	CreatedAt    string `json:"created_at"`
}

func New(databaseURL string) (*Store, error) {
	db, err := projectdb.Open(databaseURL)
	if err != nil {
		return nil, err
	}

	store := &Store{db: db}
	if err := store.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}

	return store, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Exec(query string, args ...any) (sql.Result, error) {
	return s.db.Exec(query, args...)
}

func (s *Store) Ping() error {
	return s.db.Ping()
}

func (s *Store) CountUsers() (int, error) {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return 0, err
	}

	return count, nil
}

func (s *Store) initSchema() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
	id BIGSERIAL PRIMARY KEY,
	username TEXT UNIQUE NOT NULL,
	password_hash TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS transactions (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	type TEXT NOT NULL CHECK (type IN ('income', 'expense')),
	amount NUMERIC(12, 2) NOT NULL CHECK (amount >= 0),
	category TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	bill_image_url TEXT,
	occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_transactions_user_occurred_at
	ON transactions (user_id, occurred_at DESC);

CREATE TABLE IF NOT EXISTS line_receipts (
	id BIGSERIAL PRIMARY KEY,
	line_message_id TEXT NOT NULL UNIQUE,
	receipt_set_id TEXT NOT NULL DEFAULT '',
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
	confirmed_at TIMESTAMPTZ,
	confirmed_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
	confirmed_by_username TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_line_receipts_status_created_at
	ON line_receipts (processing_status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_line_receipts_line_user_created_at
	ON line_receipts (line_user_id, created_at DESC);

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

ALTER TABLE line_receipts
	ADD COLUMN IF NOT EXISTS linked_transaction_id BIGINT REFERENCES transactions(id) ON DELETE SET NULL;

ALTER TABLE line_receipts
	ADD COLUMN IF NOT EXISTS receipt_set_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_line_receipts_receipt_set_id
	ON line_receipts (receipt_set_id);

ALTER TABLE line_receipts
	ADD COLUMN IF NOT EXISTS confirmed_at TIMESTAMPTZ;

ALTER TABLE line_receipts
	ADD COLUMN IF NOT EXISTS confirmed_by_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL;

ALTER TABLE line_receipts
	ADD COLUMN IF NOT EXISTS confirmed_by_username TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_line_receipts_linked_transaction_id
	ON line_receipts (linked_transaction_id);

CREATE TABLE IF NOT EXISTS line_identities (
	id BIGSERIAL PRIMARY KEY,
	user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	line_user_id TEXT NOT NULL UNIQUE,
	line_display_name TEXT NOT NULL DEFAULT '',
	line_picture_url TEXT NOT NULL DEFAULT '',
	linked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	last_seen_at TIMESTAMPTZ,
	revoked_at TIMESTAMPTZ,
	link_source TEXT NOT NULL DEFAULT 'manual',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_line_identities_user_id
	ON line_identities (user_id);

CREATE INDEX IF NOT EXISTS idx_line_identities_line_user_id
	ON line_identities (line_user_id);

CREATE TABLE IF NOT EXISTS auth_login_tickets (
	id BIGSERIAL PRIMARY KEY,
	token_hash TEXT NOT NULL UNIQUE,
	line_user_id TEXT NOT NULL,
	purpose TEXT NOT NULL DEFAULT 'line_sso',
	expires_at TIMESTAMPTZ NOT NULL,
	consumed_at TIMESTAMPTZ,
	consumed_ip TEXT NOT NULL DEFAULT '',
	consumed_user_agent TEXT NOT NULL DEFAULT '',
	revoked_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_auth_login_tickets_line_user_id
	ON auth_login_tickets (line_user_id);

CREATE INDEX IF NOT EXISTS idx_auth_login_tickets_expires_at
	ON auth_login_tickets (expires_at);

CREATE TABLE IF NOT EXISTS auth_events (
	id BIGSERIAL PRIMARY KEY,
	event_type TEXT NOT NULL,
	user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
	line_user_id TEXT NOT NULL DEFAULT '',
	ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	meta JSONB NOT NULL DEFAULT '{}'::jsonb,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_auth_events_event_type_created_at
	ON auth_events (event_type, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_auth_events_user_id_created_at
	ON auth_events (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_auth_events_line_user_id_created_at
	ON auth_events (line_user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS line_link_challenges (
	id BIGSERIAL PRIMARY KEY,
	challenge_code TEXT NOT NULL UNIQUE,
	target_user_id BIGINT NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	consumed_at TIMESTAMPTZ,
	consumed_line_user_id TEXT NOT NULL DEFAULT '',
	consumed_display_name TEXT NOT NULL DEFAULT '',
	consumed_picture_url TEXT NOT NULL DEFAULT '',
	revoked_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_line_link_challenges_target_user_id
	ON line_link_challenges (target_user_id);

CREATE INDEX IF NOT EXISTS idx_line_link_challenges_expires_at
	ON line_link_challenges (expires_at);

ALTER TABLE line_link_challenges
	DROP CONSTRAINT IF EXISTS line_link_challenges_target_user_id_fkey;
`

	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("init schema: %w", err)
	}

	return nil
}

func (s *Store) CreateUser(username, passwordHash string) (User, error) {
	username = strings.TrimSpace(strings.ToLower(username))
	if len(username) < 3 {
		return User{}, errors.New("username must be at least 3 characters")
	}
	if len(username) > 32 {
		return User{}, errors.New("username must be 32 characters or fewer")
	}
	for _, r := range username {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return User{}, errors.New("username may only contain letters, numbers, dots, underscores, and hyphens")
	}

	var id int64
	err := s.db.QueryRow(
		`INSERT INTO users (username, password_hash) VALUES ($1, $2) RETURNING id`,
		username,
		passwordHash,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return User{}, errors.New("username already exists")
		}
		return User{}, err
	}

	return s.GetUserByID(id)
}

func (s *Store) CreateInitialUser(username, passwordHash string) (User, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, int64(424242)); err != nil {
		return User{}, err
	}

	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return User{}, err
	}
	if count > 0 {
		return User{}, ErrSetupAlreadyComplete
	}

	username = strings.TrimSpace(strings.ToLower(username))
	if len(username) < 3 {
		return User{}, errors.New("username must be at least 3 characters")
	}
	if len(username) > 32 {
		return User{}, errors.New("username must be 32 characters or fewer")
	}
	for _, r := range username {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return User{}, errors.New("username may only contain letters, numbers, dots, underscores, and hyphens")
	}

	var user User
	err = tx.QueryRow(
		`INSERT INTO users (username, password_hash)
		 VALUES ($1, $2)
		 RETURNING id, username, password_hash,
		           TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		username,
		passwordHash,
	).Scan(&user.ID, &user.Username, &user.PasswordHash, &user.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return User{}, errors.New("username already exists")
		}
		return User{}, err
	}

	if err := tx.Commit(); err != nil {
		return User{}, err
	}

	return user, nil
}

func (s *Store) GetUserByID(id int64) (User, error) {
	var user User
	err := s.db.QueryRow(
		`SELECT id, username, password_hash,
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM users WHERE id = $1`,
		id,
	).Scan(&user.ID, &user.Username, &user.PasswordHash, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}

	return user, nil
}

func (s *Store) GetUserByUsername(username string) (User, error) {
	var user User
	err := s.db.QueryRow(
		`SELECT id, username, password_hash,
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM users WHERE username = $1`,
		strings.TrimSpace(strings.ToLower(username)),
	).Scan(&user.ID, &user.Username, &user.PasswordHash, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}

	return user, nil
}

func (s *Store) GetFirstUser() (User, error) {
	var user User
	err := s.db.QueryRow(
		`SELECT id, username, password_hash,
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM users
		 ORDER BY id ASC
		 LIMIT 1`,
	).Scan(&user.ID, &user.Username, &user.PasswordHash, &user.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}

	return user, nil
}

func (s *Store) CreateTransaction(userID int64, input finance.TransactionInput) (finance.Transaction, error) {
	if err := input.Normalize(); err != nil {
		return finance.Transaction{}, err
	}

	var id int64
	err := s.db.QueryRow(
		`INSERT INTO transactions (user_id, type, amount, category, description, bill_image_url, occurred_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 RETURNING id`,
		userID,
		input.Type,
		input.Amount,
		input.Category,
		input.Description,
		input.BillImageURL,
		input.OccurredAt,
	).Scan(&id)
	if err != nil {
		return finance.Transaction{}, err
	}

	var transaction finance.Transaction
	err = s.db.QueryRow(
		`SELECT id, user_id, type, amount, category, description, COALESCE(bill_image_url, ''),
		        TO_CHAR(occurred_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM transactions WHERE id = $1`,
		id,
	).Scan(
		&transaction.ID,
		&transaction.UserID,
		&transaction.Type,
		&transaction.Amount,
		&transaction.Category,
		&transaction.Description,
		&transaction.BillImageURL,
		&transaction.OccurredAt,
		&transaction.CreatedAt,
	)
	if err != nil {
		return finance.Transaction{}, err
	}

	return transaction, nil
}

func (s *Store) ListTransactions(userID int64, limit int) ([]finance.Transaction, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, type, amount, category, description, COALESCE(bill_image_url, ''),
		        TO_CHAR(occurred_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM transactions WHERE user_id = $1 ORDER BY occurred_at DESC, id DESC LIMIT $2`,
		userID,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	transactions := make([]finance.Transaction, 0, limit)
	for rows.Next() {
		var transaction finance.Transaction
		if err := rows.Scan(
			&transaction.ID,
			&transaction.UserID,
			&transaction.Type,
			&transaction.Amount,
			&transaction.Category,
			&transaction.Description,
			&transaction.BillImageURL,
			&transaction.OccurredAt,
			&transaction.CreatedAt,
		); err != nil {
			return nil, err
		}
		transactions = append(transactions, transaction)
	}

	return transactions, rows.Err()
}

func (s *Store) BuildSummary(userID int64) (report.Summary, error) {
	summary := report.Summary{
		CategoryTotals: make([]report.CategoryTotal, 0, 8),
		MonthlyTrend:   make([]report.MonthlyPoint, 0, 6),
	}
	err := s.db.QueryRow(
		`SELECT
			COALESCE(SUM(CASE WHEN type = 'income' THEN amount ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN type = 'expense' THEN amount ELSE 0 END), 0),
			COUNT(*)
		 FROM transactions
		 WHERE user_id = $1`,
		userID,
	).Scan(&summary.TotalIncome, &summary.TotalExpense, &summary.TransactionCount)
	if err != nil {
		return report.Summary{}, err
	}
	summary.NetCashflow = summary.TotalIncome - summary.TotalExpense

	categoryRows, err := s.db.Query(
		`SELECT category, type, ROUND(SUM(amount), 2) AS total
		 FROM transactions
		 WHERE user_id = $1
		 GROUP BY category, type
		 ORDER BY total DESC, category ASC
		 LIMIT 8`,
		userID,
	)
	if err != nil {
		return report.Summary{}, err
	}
	defer categoryRows.Close()

	for categoryRows.Next() {
		var total report.CategoryTotal
		if err := categoryRows.Scan(&total.Category, &total.Type, &total.Amount); err != nil {
			return report.Summary{}, err
		}
		summary.CategoryTotals = append(summary.CategoryTotals, total)
	}
	if err := categoryRows.Err(); err != nil {
		return report.Summary{}, err
	}

	trendRows, err := s.db.Query(
		`SELECT
			TO_CHAR(DATE_TRUNC('month', occurred_at), 'YYYY-MM') AS month,
			ROUND(SUM(CASE WHEN type = 'income' THEN amount ELSE 0 END), 2) AS income,
			ROUND(SUM(CASE WHEN type = 'expense' THEN amount ELSE 0 END), 2) AS expense
		 FROM transactions
		 WHERE user_id = $1
		 GROUP BY DATE_TRUNC('month', occurred_at)
		 ORDER BY month DESC
		 LIMIT 6`,
		userID,
	)
	if err != nil {
		return report.Summary{}, err
	}
	defer trendRows.Close()

	points := make([]report.MonthlyPoint, 0, 6)
	for trendRows.Next() {
		var point report.MonthlyPoint
		if err := trendRows.Scan(&point.Month, &point.Income, &point.Expense); err != nil {
			return report.Summary{}, err
		}
		points = append(points, point)
	}
	if err := trendRows.Err(); err != nil {
		return report.Summary{}, err
	}

	for i := len(points) - 1; i >= 0; i-- {
		summary.MonthlyTrend = append(summary.MonthlyTrend, points[i])
	}

	return summary, nil
}
