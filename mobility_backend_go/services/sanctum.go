package services

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

const sanctumUsageInterval = 5 * time.Minute

type SanctumGuard struct {
	// The PHP configuration leaves global expiration disabled. Individual
	// tokens can still expire according to their expires_at column.
	Expiration time.Duration
}

type SanctumIdentity struct {
	User      models.User
	TokenID   int64
	Abilities []string
}

func (i SanctumIdentity) Can(ability string) bool {
	return slices.Contains(i.Abilities, "*") || slices.Contains(i.Abilities, ability)
}

type sanctumTokenRow struct {
	ID            int64
	TokenableType string
	TokenableID   int64
	Token         string
	Abilities     *string
	CreatedAt     *time.Time
	ExpiresAt     *time.Time
}

type sanctumJoinedRow struct {
	TokenID         int64
	TokenableType   string
	TokenableID     int64
	Token           string
	Abilities       *string
	TokenCreatedAt  *time.Time
	LastUsedAt      *time.Time
	ExpiresAt       *time.Time
	UserID          int64
	Name            string
	Email           string
	EmailVerifiedAt *time.Time
	GoogleID        *string
	Avatar          *string
	UserCreatedAt   *time.Time
	UserUpdatedAt   *time.Time
}

func (g SanctumGuard) Authenticate(ctx context.Context, bearer string) (*SanctumIdentity, error) {
	id, hash, valid := parseSanctumToken(bearer)
	if !valid {
		return nil, nil
	}

	return g.authenticateSQL(ctx, id, hash, true)
}

func (g SanctumGuard) authenticateSQL(ctx context.Context, id *int64, hash string, trackUsage bool) (*SanctumIdentity, error) {

	const selectToken = `SELECT
		t.id AS token_id, t.tokenable_type, t.tokenable_id,
		t.token, t.abilities, t.created_at AS token_created_at,
		t.expires_at, t.last_used_at, u.id AS user_id, u.name, u.email,
		u.email_verified_at, u.google_id, u.avatar,
		u.created_at AS user_created_at, u.updated_at AS user_updated_at
		FROM public.personal_access_tokens t
		JOIN public.users u ON u.id = t.tokenable_id
		WHERE t.tokenable_type = ? AND `

	query, arg := selectToken+"t.token = ?", any(hash)
	if id != nil {
		query, arg = selectToken+"t.id = ?", *id
	}

	row, err := db.From(ctx).SelectOne[sanctumJoinedRow](ctx, query, sanctumUserType, arg)
	if _, missing := errors.AsType[*db.NotFoundError](err); missing {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	record := sanctumTokenRow{
		ID: row.TokenID, TokenableType: row.TokenableType,
		TokenableID: row.TokenableID, Token: row.Token,
		Abilities: row.Abilities, CreatedAt: row.TokenCreatedAt,
		ExpiresAt: row.ExpiresAt,
	}

	now := date.Now(ctx).UTC()
	if !g.validRecord(record, hash, now) {
		return nil, nil
	}

	user := models.User{
		ID: row.UserID, Name: row.Name, Email: row.Email,
		EmailVerifiedAt: row.EmailVerifiedAt, GoogleID: row.GoogleID,
		Avatar: row.Avatar, CreatedAt: row.UserCreatedAt,
		UpdatedAt: row.UserUpdatedAt,
	}

	stamp := now.Truncate(time.Second)
	cutoff := stamp.Add(-sanctumUsageInterval)
	if trackUsage && (row.LastUsedAt == nil || !row.LastUsedAt.After(cutoff)) {
		const track = `UPDATE public.personal_access_tokens SET last_used_at=?, updated_at=?
			WHERE id=? AND (last_used_at IS NULL OR last_used_at <= ?)`
		result, err := db.From(ctx).Exec(ctx, track, stamp, stamp, record.ID, cutoff)
		if err != nil {
			return nil, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if affected == 0 {
			return g.authenticateSQL(ctx, id, hash, false)
		}
	}
	var abilities []string
	if record.Abilities != nil {
		// Malformed abilities grant no capabilities. Core routes do not
		// require token abilities in the PHP application.
		if err := json.Unmarshal([]byte(*record.Abilities), &abilities); err != nil {
			abilities = nil
		}
	}
	return &SanctumIdentity{User: user, TokenID: record.ID, Abilities: abilities}, nil
}

func (g SanctumGuard) validRecord(record sanctumTokenRow, digest string, now time.Time) bool {
	return subtle.ConstantTimeCompare([]byte(record.Token), []byte(digest)) == 1 &&
		record.TokenableType == sanctumUserType && record.TokenableID > 0 &&
		(record.ExpiresAt == nil || !record.ExpiresAt.Before(now)) &&
		(g.Expiration <= 0 || (record.CreatedAt != nil && record.CreatedAt.After(now.Add(-g.Expiration))))
}

func parseSanctumToken(bearer string) (*int64, string, bool) {
	secret := bearer
	var id *int64
	if rawID, suffix, hasID := strings.Cut(bearer, "|"); hasID {
		if rawID == "" || strings.ContainsFunc(rawID, func(r rune) bool { return r < '0' || r > '9' }) {
			return nil, "", false
		}
		number, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || number <= 0 {
			return nil, "", false
		}
		id, secret = &number, suffix
	}
	if secret == "" || secret == "0" {
		return nil, "", false
	}
	digest := sha256.Sum256([]byte(secret))
	return id, hex.EncodeToString(digest[:]), true
}
