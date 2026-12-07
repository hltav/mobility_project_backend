package feature_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/bootstrap"
	openmiddleware "app/middleware"
	"app/models"
	"app/routes"
	"app/services"
	"app/tests/fixtures"
)

type phpTokenRow struct {
	ID            int64  `json:"id"`
	TokenableType string `json:"tokenable_type"`
	TokenableID   int64  `json:"tokenable_id"`
	Name          string `json:"name"`
	Token         string `json:"token"`
	Abilities     string `json:"abilities"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

func TestSanctumPHPGoInteroperability(t *testing.T) {
	socket, database, vendor := os.Getenv("SANCTUM_FIXTURE_SOCKET"), os.Getenv("SANCTUM_FIXTURE_DB"), os.Getenv("SANCTUM_PHP_VENDOR")
	if socket == "" || database == "" || vendor == "" {
		t.Skip("requires the isolated PostgreSQL and locked PHP fixture")
	}
	if !strings.HasPrefix(filepath.Clean(socket), "/tmp/open-transit-sanctum.") ||
		!strings.HasPrefix(database, "sanctum_fixture_") {
		t.Fatal("expected a disposable Sanctum fixture")
	}
	const password = "fixture-only-password"
	var minted struct {
		Bearer       string      `json:"bearer"`
		UserID       int64       `json:"user_id"`
		PasswordHash string      `json:"password_hash"`
		Row          phpTokenRow `json:"row"`
	}
	runSanctumPHP(t, "mint", map[string]string{"password": password, "pepper": fixtures.PasswordPepper}, &minted)

	dsn := url.URL{Scheme: "postgres", User: url.User("sanctum_fixture"), Host: "localhost", Path: "/" + database}
	dsn.RawQuery = url.Values{"host": {socket}, "port": {"55461"}, "sslmode": {"disable"}}.Encode()
	options := bootstrap.Options()
	options.Env = config.NewEnv(map[string]string{
		"APP_ENV": "testing", "PASSWORD_PEPPER": fixtures.PasswordPepper, "APP_BASE_PATH": t.TempDir(), "DATABASE_URL": dsn.String(),
		"SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync", "OTEL_SDK_DISABLED": "true",
		"GTFS_STUDIO_ENABLED": "true", "GTFS_STUDIO_ADMIN_IDS": "1", "GTFS_PREVIEW_ENABLED": "false",
		"PROCESSOR_URL": "http://processor.invalid", "PROCESSOR_ADMIN_TOKEN": strings.Repeat("x", 32),
	})
	options.Routes.API = func(r *routing.Router, cfg *config.Config) {
		routes.API(r, cfg)
		guard := r.Middleware(openmiddleware.Sanctum{})
		guard.Get("/identity", func(r *web.Request) *web.Response {
			id := openmiddleware.SanctumIdentity(r)
			return web.JSON(map[string]any{"user_id": models.CurrentUser(r).ID,
				"read": id.Can("read:fixtures"), "other": id.Can("other")})
		})
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	client := laraveltest.New(t, options).TravelTo(now)
	ctx := client.Context()
	userID := fixtureInsert(t, ctx, "public.users", db.Values{"name": "PHP fixture", "email": "php-fixture@example.invalid", "password": minted.PasswordHash})
	if userID != minted.UserID {
		t.Fatal("PHP fixture user ID was not preserved")
	}
	issued := minted.Row
	phpID := fixtureInsert(t, ctx, "public.personal_access_tokens", db.Values{
		"tokenable_type": issued.TokenableType, "tokenable_id": issued.TokenableID, "name": issued.Name,
		"token": issued.Token, "abilities": issued.Abilities, "created_at": now, "updated_at": now,
	})
	if phpID != issued.ID {
		t.Fatal("PHP fixture token ID was not preserved")
	}
	assertIdentity := func(token string) {
		t.Helper()
		client.WithHeader("Authorization", "Bearer "+token).GetJSON("/api/identity").AssertOK().
			AssertJSON(map[string]any{"user_id": userID, "read": true, "other": false})
	}
	assertIdentity(minted.Bearer)
	_, legacy, _ := strings.Cut(minted.Bearer, "|")
	assertIdentity(legacy)
	lastUsed, err := db.From(ctx).SelectOne[time.Time](ctx, "SELECT last_used_at FROM public.personal_access_tokens WHERE id=?", phpID)
	if err != nil || !lastUsed.Equal(now) {
		t.Fatal("Go did not track the PHP token at the frozen instant")
	}

	client.GetJSON("/api/identity").AssertStatus(401)
	for _, bearer := range []string{"bogus", "1|", minted.Bearer + "x"} {
		client.WithHeader("Authorization", "Bearer "+bearer).GetJSON("/api/identity").AssertStatus(401)
	}
	for _, tc := range []struct {
		owner   int64
		kind    string
		expires any
		secret  string
	}{
		{userID, issued.TokenableType, now.Add(-time.Second), "expired"},
		{99, issued.TokenableType, nil, "missing-user"},
		{userID, `App\Models\Other`, nil, "wrong-type"},
	} {
		const query = `INSERT INTO public.personal_access_tokens(tokenable_type,tokenable_id,name,token,abilities,expires_at)
			VALUES (?,?, 'fixture',encode(sha256(convert_to(?,'UTF8')),'hex'),'["*"]',?)`
		if _, err := db.From(ctx).Exec(ctx, query, tc.kind, tc.owner, tc.secret, tc.expires); err != nil {
			t.Fatal(err)
		}
		client.WithHeader("Authorization", "Bearer "+tc.secret).GetJSON("/api/identity").AssertStatus(401)
	}

	goLogin, err := (services.Auth{TokenPrefix: "go_fixture_"}).Login(ctx, "php-fixture@example.invalid", password)
	if err != nil || goLogin == nil {
		t.Fatal("Go could not verify the password produced by PHP")
	}
	goRow, err := db.From(ctx).SelectOne[phpTokenRow](ctx, `SELECT id, tokenable_type, tokenable_id, name, token, abilities,
		to_char(created_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS') AS created_at,
		to_char(updated_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS') AS updated_at
		FROM public.personal_access_tokens WHERE token LIKE '%' AND id > ? ORDER BY id DESC LIMIT 1`, phpID)
	if err != nil {
		t.Fatal(err)
	}
	goHash, err := services.From(ctx).Passwords.Hash(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	var phpVerified struct {
		Authenticated bool
		AllAbilities  bool `json:"all_abilities"`
		PasswordValid bool `json:"password_valid"`
		Tracked       bool
	}
	runSanctumPHP(t, "verify", map[string]any{"bearer": goLogin.Token, "row": goRow, "password_hash": goHash, "password": password, "pepper": fixtures.PasswordPepper}, &phpVerified)
	if !phpVerified.Authenticated || !phpVerified.AllAbilities || !phpVerified.PasswordValid || !phpVerified.Tracked {
		t.Fatalf("PHP rejected a Go credential or failed to track it: %+v", phpVerified)
	}

	fake := httpclienttest.New(client).PreventStrayRequests().Respond("*/admin/gtfs/routes/8-10", httpclienttest.JSON(map[string]bool{"found": true}))
	client.WithHeader("Authorization", "Bearer "+minted.Bearer).GetJSON("/api/v1/admin/gtfs/routes/8-10").AssertOK()
	otherID := fixtureInsert(t, ctx, "public.users", db.Values{"name": "Non-admin", "email": "non-admin@example.invalid", "password": minted.PasswordHash})
	other, err := (services.Auth{}).Login(ctx, "non-admin@example.invalid", password)
	if err != nil || other == nil || other.User.ID != otherID {
		t.Fatal("could not issue non-admin fixture token")
	}
	client.WithHeader("Authorization", "Bearer "+other.Token).GetJSON("/api/v1/admin/gtfs/routes/8-10").AssertStatus(403)
	fake.AssertSentCount(1)
	client.WithHeader("Authorization", "Bearer "+minted.Bearer).GetJSON("/api/v1/gtfs/preview/feeds/1/routes/2/journey-patterns").AssertStatus(404)
	for i := 0; i < 5; i++ {
		client.WithHeader("Authorization", "Bearer "+minted.Bearer).PostJSON("/api/v1/admin/gtfs/normalizations", map[string]any{}).AssertStatus(422)
	}
	client.WithHeader("Authorization", "Bearer "+minted.Bearer).PostJSON("/api/v1/admin/gtfs/normalizations", map[string]any{}).AssertStatus(429)
	client.WithHeader("Authorization", "Bearer "+minted.Bearer).PostJSON("/api/auth/logout", nil).AssertOK()
	for _, token := range []string{minted.Bearer, goLogin.Token} {
		client.WithHeader("Authorization", "Bearer "+token).GetJSON("/api/identity").AssertStatus(401)
	}
	client.WithHeader("Authorization", "Bearer "+other.Token).GetJSON("/api/identity").AssertOK()
}

func fixtureInsert(t *testing.T, ctx context.Context, table string, values db.Values) int64 {
	t.Helper()
	id, err := db.Table(table).InsertGetID(ctx, values)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func runSanctumPHP(t *testing.T, mode string, payload any, output any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "php", "../fixtures/sanctum.php", mode)
	command.Stdin = bytes.NewReader(data)
	raw, err := command.Output()
	if err != nil {
		t.Fatalf("Sanctum PHP %s fixture failed: %v", mode, err)
	}
	if err := json.Unmarshal(raw, output); err != nil {
		t.Fatalf("invalid Sanctum PHP %s response", mode)
	}
}
