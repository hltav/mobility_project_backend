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
	"go.laravel.com/model"

	"app/models"
)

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

func (g SanctumGuard) Authenticate(ctx context.Context, bearer string) (*SanctumIdentity, error) {
	id, hash, valid := parseSanctumToken(bearer)
	if !valid {
		return nil, nil
	}

	return db.TransactionValue(ctx, func(tx context.Context) (*SanctumIdentity, error) {
		const selectToken = `SELECT id,tokenable_type,tokenable_id,token,abilities,created_at,expires_at
			FROM public.personal_access_tokens WHERE `
		query, arg := selectToken+"token = ? FOR UPDATE", any(hash)
		if id != nil {
			query, arg = selectToken+"id = ? FOR UPDATE", *id
		}
		record, err := db.From(tx).SelectOne[sanctumTokenRow](tx, query, arg)
		if _, missing := errors.AsType[*db.NotFoundError](err); missing {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		now := date.Now(tx).UTC()
		if !g.validRecord(record, hash, now) {
			return nil, nil
		}
		user, err := model.Query[models.User]().Find(tx, record.TokenableID)
		if _, missing := errors.AsType[*db.NotFoundError](err); missing {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		// Eloquent's timestamp storage format writes whole seconds and skips
		// a save during the same second when the recorded value is unchanged.
		stamp := now.Truncate(time.Second)
		const track = `UPDATE public.personal_access_tokens SET last_used_at=?, updated_at=?
			WHERE id=? AND last_used_at IS DISTINCT FROM ?`
		if _, err := db.From(tx).Exec(tx, track, stamp, stamp, record.ID, stamp); err != nil {
			return nil, err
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
	})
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
