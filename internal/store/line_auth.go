package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrLineIdentityConflict      = errors.New("line identity already linked to another user")
	ErrLineTicketInvalid         = errors.New("line login ticket invalid or expired")
	ErrLineIdentityNotFound      = errors.New("line identity not found")
	ErrLineIdentityRevoked       = errors.New("line identity revoked")
	ErrLineIdentityRequired      = errors.New("line identity required")
	ErrLineTicketConsumed        = errors.New("line login ticket already consumed")
	ErrLineTicketRevoked         = errors.New("line login ticket revoked")
	ErrLineTicketPurposeInvalid  = errors.New("line login ticket purpose invalid")
	ErrLineLinkChallengeInvalid  = errors.New("line link challenge invalid or expired")
	ErrLineLinkChallengeConsumed = errors.New("line link challenge already consumed")
	ErrLineLinkChallengeRevoked  = errors.New("line link challenge revoked")
	ErrLineLinkChallengeRequired = errors.New("line link challenge required")
)

type LineIdentity struct {
	ID              int64  `json:"id"`
	UserID          int64  `json:"user_id"`
	LineUserID      string `json:"line_user_id"`
	LineDisplayName string `json:"line_display_name"`
	LinePictureURL  string `json:"line_picture_url"`
	LinkedAt        string `json:"linked_at"`
	LastSeenAt      string `json:"last_seen_at"`
	RevokedAt       string `json:"revoked_at"`
	LinkSource      string `json:"link_source"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type LineLoginTicket struct {
	ID                int64  `json:"id"`
	TokenHash         string `json:"token_hash"`
	LineUserID        string `json:"line_user_id"`
	Purpose           string `json:"purpose"`
	ExpiresAt         string `json:"expires_at"`
	ConsumedAt        string `json:"consumed_at"`
	ConsumedIP        string `json:"consumed_ip"`
	ConsumedUserAgent string `json:"consumed_user_agent"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

type LineLinkChallenge struct {
	ID                  int64  `json:"id"`
	ChallengeCode       string `json:"challenge_code"`
	TargetUserID        int64  `json:"target_user_id"`
	ExpiresAt           string `json:"expires_at"`
	ConsumedAt          string `json:"consumed_at"`
	ConsumedLineUserID  string `json:"consumed_line_user_id"`
	ConsumedDisplayName string `json:"consumed_display_name"`
	ConsumedPictureURL  string `json:"consumed_picture_url"`
	RevokedAt           string `json:"revoked_at"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

func (s *Store) BindLineIdentity(lineUserID string, userID int64, source, displayName, pictureURL string) (LineIdentity, error) {
	lineUserID = strings.TrimSpace(lineUserID)
	source = defaultString(strings.TrimSpace(source), "manual")
	displayName = strings.TrimSpace(displayName)
	pictureURL = strings.TrimSpace(pictureURL)

	if lineUserID == "" {
		return LineIdentity{}, ErrLineIdentityRequired
	}
	if userID == 0 {
		return LineIdentity{}, ErrLineIdentityRequired
	}

	existingByLine, err := s.GetLineIdentityByLineUserID(lineUserID)
	if err != nil && !errors.Is(err, ErrLineIdentityNotFound) {
		return LineIdentity{}, err
	}
	if err == nil && existingByLine.UserID != userID && strings.TrimSpace(existingByLine.RevokedAt) == "" {
		return LineIdentity{}, ErrLineIdentityConflict
	}

	existingByUser, err := s.GetLineIdentityByUserID(userID)
	if err != nil && !errors.Is(err, ErrLineIdentityNotFound) {
		return LineIdentity{}, err
	}

	if existingByUser.ID > 0 {
		var identity LineIdentity
		err = s.db.QueryRow(
			`UPDATE line_identities
			 SET line_user_id = $2,
			     line_display_name = $3,
			     line_picture_url = $4,
			     revoked_at = NULL,
			     last_seen_at = COALESCE(last_seen_at, NOW()),
			     link_source = $5,
			     updated_at = NOW()
			 WHERE user_id = $1
			 RETURNING id, user_id, line_user_id, COALESCE(line_display_name, ''),
			           COALESCE(line_picture_url, ''),
			           TO_CHAR(linked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			           COALESCE(TO_CHAR(last_seen_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
			           COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
			           COALESCE(link_source, ''),
			           TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			           TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
			userID,
			lineUserID,
			displayName,
			pictureURL,
			source,
		).Scan(
			&identity.ID,
			&identity.UserID,
			&identity.LineUserID,
			&identity.LineDisplayName,
			&identity.LinePictureURL,
			&identity.LinkedAt,
			&identity.LastSeenAt,
			&identity.RevokedAt,
			&identity.LinkSource,
			&identity.CreatedAt,
			&identity.UpdatedAt,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return LineIdentity{}, ErrLineIdentityConflict
			}
			return LineIdentity{}, fmt.Errorf("update line identity by user: %w", err)
		}
		return identity, nil
	}

	if existingByLine.ID > 0 {
		var identity LineIdentity
		err = s.db.QueryRow(
			`UPDATE line_identities
			 SET user_id = $2,
			     line_display_name = $3,
			     line_picture_url = $4,
			     revoked_at = NULL,
			     last_seen_at = COALESCE(last_seen_at, NOW()),
			     link_source = $5,
			     updated_at = NOW()
			 WHERE line_user_id = $1
			 RETURNING id, user_id, line_user_id, COALESCE(line_display_name, ''),
			           COALESCE(line_picture_url, ''),
			           TO_CHAR(linked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			           COALESCE(TO_CHAR(last_seen_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
			           COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
			           COALESCE(link_source, ''),
			           TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			           TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
			lineUserID,
			userID,
			displayName,
			pictureURL,
			source,
		).Scan(
			&identity.ID,
			&identity.UserID,
			&identity.LineUserID,
			&identity.LineDisplayName,
			&identity.LinePictureURL,
			&identity.LinkedAt,
			&identity.LastSeenAt,
			&identity.RevokedAt,
			&identity.LinkSource,
			&identity.CreatedAt,
			&identity.UpdatedAt,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return LineIdentity{}, ErrLineIdentityConflict
			}
			return LineIdentity{}, fmt.Errorf("update line identity by line user: %w", err)
		}
		return identity, nil
	}

	var identity LineIdentity
	err = s.db.QueryRow(
		`INSERT INTO line_identities (
			user_id, line_user_id, line_display_name, line_picture_url, link_source
		)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, user_id, line_user_id, COALESCE(line_display_name, ''),
		          COALESCE(line_picture_url, ''),
		          TO_CHAR(linked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		          COALESCE(TO_CHAR(last_seen_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		          COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		          COALESCE(link_source, ''),
		          TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		          TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		userID,
		lineUserID,
		displayName,
		pictureURL,
		source,
	).Scan(
		&identity.ID,
		&identity.UserID,
		&identity.LineUserID,
		&identity.LineDisplayName,
		&identity.LinePictureURL,
		&identity.LinkedAt,
		&identity.LastSeenAt,
		&identity.RevokedAt,
		&identity.LinkSource,
		&identity.CreatedAt,
		&identity.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return LineIdentity{}, ErrLineIdentityConflict
		}
		return LineIdentity{}, fmt.Errorf("insert line identity: %w", err)
	}

	return identity, nil
}

func (s *Store) GetLineIdentityByLineUserID(lineUserID string) (LineIdentity, error) {
	lineUserID = strings.TrimSpace(lineUserID)
	if lineUserID == "" {
		return LineIdentity{}, ErrLineIdentityNotFound
	}

	var identity LineIdentity
	err := s.db.QueryRow(
		`SELECT id, user_id, line_user_id, COALESCE(line_display_name, ''),
		        COALESCE(line_picture_url, ''),
		        TO_CHAR(linked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        COALESCE(TO_CHAR(last_seen_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		        COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		        COALESCE(link_source, ''),
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM line_identities
		 WHERE line_user_id = $1`,
		lineUserID,
	).Scan(
		&identity.ID,
		&identity.UserID,
		&identity.LineUserID,
		&identity.LineDisplayName,
		&identity.LinePictureURL,
		&identity.LinkedAt,
		&identity.LastSeenAt,
		&identity.RevokedAt,
		&identity.LinkSource,
		&identity.CreatedAt,
		&identity.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineIdentity{}, ErrLineIdentityNotFound
		}
		return LineIdentity{}, err
	}

	return identity, nil
}

func (s *Store) GetLineIdentityByUserID(userID int64) (LineIdentity, error) {
	var identity LineIdentity
	err := s.db.QueryRow(
		`SELECT id, user_id, line_user_id, COALESCE(line_display_name, ''),
		        COALESCE(line_picture_url, ''),
		        TO_CHAR(linked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        COALESCE(TO_CHAR(last_seen_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		        COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		        COALESCE(link_source, ''),
		        TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		        TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		 FROM line_identities
		 WHERE user_id = $1`,
		userID,
	).Scan(
		&identity.ID,
		&identity.UserID,
		&identity.LineUserID,
		&identity.LineDisplayName,
		&identity.LinePictureURL,
		&identity.LinkedAt,
		&identity.LastSeenAt,
		&identity.RevokedAt,
		&identity.LinkSource,
		&identity.CreatedAt,
		&identity.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineIdentity{}, ErrLineIdentityNotFound
		}
		return LineIdentity{}, err
	}

	return identity, nil
}

func (s *Store) TouchLineIdentity(lineUserID string) error {
	lineUserID = strings.TrimSpace(lineUserID)
	if lineUserID == "" {
		return ErrLineIdentityRequired
	}

	_, err := s.db.Exec(
		`UPDATE line_identities
		 SET last_seen_at = NOW(),
		     updated_at = NOW()
		 WHERE line_user_id = $1`,
		lineUserID,
	)
	if err != nil {
		return fmt.Errorf("touch line identity: %w", err)
	}

	return nil
}

func (s *Store) RevokeLineIdentity(lineUserID string) error {
	lineUserID = strings.TrimSpace(lineUserID)
	if lineUserID == "" {
		return ErrLineIdentityRequired
	}

	_, err := s.db.Exec(
		`UPDATE line_identities
		 SET revoked_at = NOW(),
		     updated_at = NOW()
		 WHERE line_user_id = $1`,
		lineUserID,
	)
	if err != nil {
		return fmt.Errorf("revoke line identity: %w", err)
	}

	return nil
}

func (s *Store) CreateLineLinkChallenge(targetUserID int64, expiresAt time.Time) (string, LineLinkChallenge, error) {
	if targetUserID == 0 {
		return "", LineLinkChallenge{}, ErrLineLinkChallengeRequired
	}
	if expiresAt.IsZero() {
		return "", LineLinkChallenge{}, errors.New("expires at is required")
	}

	normalizedCode, tokenHash, err := generateLineLinkChallengeCode()
	if err != nil {
		return "", LineLinkChallenge{}, err
	}

	_, err = s.db.Exec(
		`UPDATE line_link_challenges
		 SET revoked_at = NOW(),
		     updated_at = NOW()
		 WHERE target_user_id = $1
		   AND consumed_at IS NULL
		   AND revoked_at IS NULL
		   AND expires_at > NOW()`,
		targetUserID,
	)
	if err != nil {
		return "", LineLinkChallenge{}, fmt.Errorf("revoke active line link challenges: %w", err)
	}

	var challenge LineLinkChallenge
	err = s.db.QueryRow(
		`INSERT INTO line_link_challenges (
			challenge_code, target_user_id, expires_at
		)
		VALUES ($1, $2, $3)
		RETURNING id, challenge_code, target_user_id,
		          TO_CHAR(expires_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		          COALESCE(TO_CHAR(consumed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		          COALESCE(consumed_line_user_id, ''),
		          COALESCE(consumed_display_name, ''),
		          COALESCE(consumed_picture_url, ''),
		          COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		          TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		          TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		tokenHash,
		targetUserID,
		expiresAt.UTC(),
	).Scan(
		&challenge.ID,
		&challenge.ChallengeCode,
		&challenge.TargetUserID,
		&challenge.ExpiresAt,
		&challenge.ConsumedAt,
		&challenge.ConsumedLineUserID,
		&challenge.ConsumedDisplayName,
		&challenge.ConsumedPictureURL,
		&challenge.RevokedAt,
		&challenge.CreatedAt,
		&challenge.UpdatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return "", LineLinkChallenge{}, ErrLineLinkChallengeInvalid
		}
		return "", LineLinkChallenge{}, fmt.Errorf("create line link challenge: %w", err)
	}

	return normalizedCode, challenge, nil
}

func (s *Store) ConsumeLineLinkChallenge(code, lineUserID, displayName, pictureURL string) (LineLinkChallenge, error) {
	normalizedCode := normalizeLineLinkChallengeCode(code)
	lineUserID = strings.TrimSpace(lineUserID)
	displayName = strings.TrimSpace(displayName)
	pictureURL = strings.TrimSpace(pictureURL)
	if normalizedCode == "" || lineUserID == "" {
		return LineLinkChallenge{}, ErrLineLinkChallengeInvalid
	}

	tokenHash := hashLineLinkChallengeCode(normalizedCode)
	var challenge LineLinkChallenge
	err := s.db.QueryRow(
		`UPDATE line_link_challenges
		 SET consumed_at = NOW(),
		     consumed_line_user_id = $2,
		     consumed_display_name = $3,
		     consumed_picture_url = $4,
		     updated_at = NOW()
		 WHERE challenge_code = $1
		   AND revoked_at IS NULL
		   AND consumed_at IS NULL
		   AND expires_at > NOW()
		 RETURNING id, challenge_code, target_user_id,
		           TO_CHAR(expires_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		           COALESCE(TO_CHAR(consumed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		           COALESCE(consumed_line_user_id, ''),
		           COALESCE(consumed_display_name, ''),
		           COALESCE(consumed_picture_url, ''),
		           COALESCE(TO_CHAR(revoked_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ''),
		           TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		           TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		tokenHash,
		lineUserID,
		displayName,
		pictureURL,
	).Scan(
		&challenge.ID,
		&challenge.ChallengeCode,
		&challenge.TargetUserID,
		&challenge.ExpiresAt,
		&challenge.ConsumedAt,
		&challenge.ConsumedLineUserID,
		&challenge.ConsumedDisplayName,
		&challenge.ConsumedPictureURL,
		&challenge.RevokedAt,
		&challenge.CreatedAt,
		&challenge.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineLinkChallenge{}, ErrLineLinkChallengeInvalid
		}
		return LineLinkChallenge{}, fmt.Errorf("consume line link challenge: %w", err)
	}

	return challenge, nil
}

func (s *Store) CreateLineLoginTicket(lineUserID, purpose string, expiresAt time.Time) (string, error) {
	lineUserID = strings.TrimSpace(lineUserID)
	purpose = defaultString(strings.TrimSpace(purpose), "line_sso")
	if lineUserID == "" {
		return "", ErrLineIdentityRequired
	}
	if expiresAt.IsZero() {
		return "", errors.New("expires at is required")
	}

	rawToken, tokenHash, err := generateLineLoginToken()
	if err != nil {
		return "", err
	}

	_, err = s.db.Exec(
		`INSERT INTO auth_login_tickets (
			token_hash, line_user_id, purpose, expires_at
		)
		VALUES ($1, $2, $3, $4)`,
		tokenHash,
		lineUserID,
		purpose,
		expiresAt.UTC(),
	)
	if err != nil {
		return "", fmt.Errorf("create line login ticket: %w", err)
	}

	return rawToken, nil
}

func (s *Store) ConsumeLineLoginTicket(ticket, ip, userAgent, purpose string) (LineLoginTicket, error) {
	ticket = strings.TrimSpace(ticket)
	purpose = defaultString(strings.TrimSpace(purpose), "line_sso")
	if ticket == "" {
		return LineLoginTicket{}, ErrLineTicketInvalid
	}

	tokenHash := hashLineLoginToken(ticket)
	var consumed LineLoginTicket
	err := s.db.QueryRow(
		`UPDATE auth_login_tickets
		 SET consumed_at = NOW(),
		     consumed_ip = $2,
		     consumed_user_agent = $3,
		     updated_at = NOW()
		 WHERE token_hash = $1
		   AND purpose = $4
		   AND revoked_at IS NULL
		   AND consumed_at IS NULL
		   AND expires_at > NOW()
		 RETURNING id, token_hash, line_user_id, purpose,
		           TO_CHAR(expires_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		           TO_CHAR(consumed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		           COALESCE(consumed_ip, ''),
		           COALESCE(consumed_user_agent, ''),
		           TO_CHAR(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		           TO_CHAR(updated_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		tokenHash,
		strings.TrimSpace(ip),
		strings.TrimSpace(userAgent),
		purpose,
	).Scan(
		&consumed.ID,
		&consumed.TokenHash,
		&consumed.LineUserID,
		&consumed.Purpose,
		&consumed.ExpiresAt,
		&consumed.ConsumedAt,
		&consumed.ConsumedIP,
		&consumed.ConsumedUserAgent,
		&consumed.CreatedAt,
		&consumed.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return LineLoginTicket{}, ErrLineTicketInvalid
		}
		return LineLoginTicket{}, fmt.Errorf("consume line login ticket: %w", err)
	}

	return consumed, nil
}

func (s *Store) RecordAuthEvent(eventType string, userID *int64, lineUserID, ip, userAgent string, meta any) error {
	payload, err := jsonMarshalOrEmpty(meta)
	if err != nil {
		return err
	}

	_, err = s.db.Exec(
		`INSERT INTO auth_events (
			event_type, user_id, line_user_id, ip, user_agent, meta
		)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)`,
		strings.TrimSpace(eventType),
		userID,
		strings.TrimSpace(lineUserID),
		strings.TrimSpace(ip),
		strings.TrimSpace(userAgent),
		payload,
	)
	if err != nil {
		return fmt.Errorf("record auth event: %w", err)
	}

	return nil
}

func generateLineLoginToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate line login token: %w", err)
	}

	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, hashLineLoginToken(token), nil
}

func hashLineLoginToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func generateLineLinkChallengeCode() (string, string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate line link challenge code: %w", err)
	}

	normalized := "LNK" + strings.ToUpper(hex.EncodeToString(raw))
	return normalized, hashLineLinkChallengeCode(normalized), nil
}

func hashLineLinkChallengeCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeLineLinkChallengeCode(code)))
	return hex.EncodeToString(sum[:])
}

func FormatLineLinkChallengeCode(code string) string {
	normalized := normalizeLineLinkChallengeCode(code)
	if normalized == "" {
		return ""
	}
	if len(normalized) <= 3 {
		return normalized
	}

	var parts []string
	parts = append(parts, normalized[:3])
	rest := normalized[3:]
	for len(rest) > 0 {
		if len(rest) <= 4 {
			parts = append(parts, rest)
			break
		}
		parts = append(parts, rest[:4])
		rest = rest[4:]
	}

	return strings.Join(parts, "-")
}

func normalizeLineLinkChallengeCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return ""
	}

	var builder strings.Builder
	builder.Grow(len(code))
	for _, r := range code {
		switch {
		case r >= 'A' && r <= 'Z':
			builder.WriteRune(r)
		case r >= '0' && r <= '9':
			builder.WriteRune(r)
		}
	}

	return builder.String()
}

func jsonMarshalOrEmpty(value any) (string, error) {
	if value == nil {
		return "{}", nil
	}

	switch typed := value.(type) {
	case string:
		if strings.TrimSpace(typed) == "" {
			return "{}", nil
		}
		return typed, nil
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal auth event meta: %w", err)
	}
	if len(payload) == 0 {
		return "{}", nil
	}
	return string(payload), nil
}
