package feature_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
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

func TestSanctumGoAuthentication(t *testing.T) {
	socket, database := os.Getenv("SANCTUM_FIXTURE_SOCKET"), os.Getenv("SANCTUM_FIXTURE_DB")
	if socket == "" || database == "" {
		t.Skip("requires isolated PostgreSQL fixture")
	}
	if !strings.HasPrefix(filepath.Clean(socket), "/tmp/open-transit-sanctum.") || !strings.HasPrefix(database, "sanctum_fixture_") {
		t.Fatal("expected disposable fixture")
	}

	dsn := url.URL{Scheme: "postgres", User: url.User("sanctum_fixture"), Host: "localhost", Path: "/" + database}
	dsn.RawQuery = url.Values{"host": {socket}, "port": {"55461"}, "sslmode": {"disable"}}.Encode()

	options := bootstrap.Options()
	options.Env = config.NewEnv(map[string]string{
		"ARGON2ID_MEMORY_KIB":     "24576",
		"ARGON2ID_ITERATIONS":     "2",
		"ARGON2ID_PARALLELISM":    "2",
		"ARGON2ID_SALT_BYTES":     "16",
		"ARGON2ID_HASH_BYTES":     "32",
		"ARGON2ID_MAX_CONCURRENT": "2",
		"APP_ENV":                 "testing",
		"APP_BASE_PATH":           t.TempDir(),
		"PASSWORD_PEPPER":         fixtures.PasswordPepper,
		"DATABASE_URL":            dsn.String(),
		"SESSION_DRIVER":          "memory",
		"CACHE_STORE":             "memory",
		"QUEUE_CONNECTION":        "sync",
		"OTEL_SDK_DISABLED":       "true",
	})

	options.Routes.API = func(r *routing.Router, cfg *config.Config) {
		routes.API(r, cfg)
		guard := r.Middleware(openmiddleware.Sanctum{})
		guard.Get("/identity", func(r *web.Request) *web.Response {
			identity := openmiddleware.SanctumIdentity(r)
			return web.JSON(map[string]any{
				"user_id":  models.CurrentUser(r).ID,
				"token_id": identity.TokenID,
				"allowed":  identity.Can("read"),
			})
		})
	}

	now := time.Now().UTC().Truncate(time.Second)
	client := laraveltest.New(t, options).TravelTo(now)
	ctx := client.Context()

	auth := services.Auth{}
	password := "fixture-only-password"
	suffix := time.Now().UTC().Format("20060102150405.000000000")
	email := "sanctum-" + suffix + "@example.invalid"

	first, err := auth.Register(ctx, "Sanctum fixture", email, password)
	if err != nil || first == nil {
		t.Fatalf("registration failed: %v", err)
	}

	second, err := auth.Login(ctx, email, password)
	if err != nil || second == nil {
		t.Fatalf("login failed: %v", err)
	}

	other, err := auth.Register(ctx, "Other fixture", "other-"+email, password)
	if err != nil || other == nil {
		t.Fatalf("other registration failed: %v", err)
	}

	tokens, err := db.Select[time.Time](ctx,
		"SELECT expires_at FROM public.personal_access_tokens WHERE tokenable_id=?",
		first.User.ID)
	if err != nil || len(tokens) != 2 {
		t.Fatalf("unexpected token records: %v", err)
	}

	for _, expires := range tokens {
		if !expires.Equal(now.Add(7 * 24 * time.Hour)) {
			t.Fatal("unexpected token expiration", expires)
		}
	}

	assertIdentity := func(token string, userID int64) {
		t.Helper()
		client.WithHeader("Authorization", "Bearer "+token).
			GetJSON("/api/identity").
			AssertOK().
			AssertJSON(map[string]any{"user_id": userID, "allowed": true})
	}

	guard := services.SanctumGuard{}

	_, err = db.From(ctx).Exec(ctx, "UPDATE public.personal_access_tokens SET last_used_at = NULL WHERE tokenable_id = ?", first.User.ID)
	if err != nil {
		t.Fatal(err)
	}

	const concurrentRequests = 32
	start := make(chan struct{})
	results := make(chan error, concurrentRequests)

	for i := 0; i < concurrentRequests; i++ {
		go func() {
			<-start
			identity, err := guard.Authenticate(ctx, first.Token)
			if err == nil && (identity == nil || identity.User.ID != first.User.ID) {
				err = fmt.Errorf("valid concurrent authentication rejected")
			}
			results <- err
		}()
	}

	close(start)

	for i := 0; i < concurrentRequests; i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}

	revoked, err := auth.Login(ctx, email, password)
	if err != nil || revoked == nil {
		t.Fatalf("login failed: %v", err)
	}

	identity, err := guard.Authenticate(ctx, revoked.Token)
	if err != nil || identity == nil {
		t.Fatalf("authentication failed: %v", err)
	}

	_, err = db.From(ctx).Exec(ctx, "DELETE FROM public.personal_access_tokens WHERE id = ?", identity.TokenID)
	if err != nil {
		t.Fatal(err)
	}

	client.WithHeader("Authorization", "Bearer "+revoked.Token).
		GetJSON("/api/identity").AssertStatus(401)

	assertIdentity(first.Token, first.User.ID)
	assertIdentity(second.Token, first.User.ID)

	_, secret, _ := strings.Cut(first.Token, "|")
	assertIdentity(secret, first.User.ID)

	for _, token := range []string{"invalid", "1|", first.Token + "x", "999999999|" + secret} {
		client.WithHeader("Authorization", "Bearer "+token).
			GetJSON("/api/identity").AssertStatus(401)
	}

	client.WithHeader("Authorization", "Bearer "+first.Token).
		PostJSON("/api/auth/logout", nil).AssertOK()

	for _, token := range []string{first.Token, second.Token, secret} {
		client.WithHeader("Authorization", "Bearer "+token).
			GetJSON("/api/identity").AssertStatus(401)
	}

	assertIdentity(other.Token, other.User.ID)

	client.TravelTo(now.Add(7*24*time.Hour + time.Second))
	client.WithHeader("Authorization", "Bearer "+other.Token).
		GetJSON("/api/identity").AssertStatus(401)
}
