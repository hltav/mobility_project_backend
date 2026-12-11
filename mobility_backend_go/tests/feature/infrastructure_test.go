package feature_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/bootstrap"
	"app/services"
	"app/tests/fixtures"
)

func TestInfrastructureUsesSharedPostgresAndValkeyClients(t *testing.T) {
	client := infrastructureApp(t, map[string]string{
		"DB_CONNECTION":      "pgsql",
		"DB_MAX_CONNECTIONS": "7",
		"PGSQL_HOST":         "postgres.invalid",
		"PGSQL_DATABASE":     "transit",
		"PGSQL_USERNAME":     "example",
		"PGSQL_PASSWORD":     "test@only:/",
		"PGSQL_SSLMODE":      "require",
		"REDIS_HOST":         "valkey.invalid",
		"REDIS_PORT":         "6380",
		"REDIS_PASSWORD":     "test#only",
		"REDIS_DB":           "2",
		"REDIS_CACHE_DB":     "5",
	})
	ctx := client.Context()
	cfg := config.From(ctx)
	dsn := parseConfiguredURL(t, cfg.Database.URL)
	password, _ := dsn.User.Password()
	if dsn.Host != "postgres.invalid:5432" || dsn.Path != "/transit" ||
		dsn.User.Username() != "example" || password != "test@only:/" ||
		dsn.Query().Get("sslmode") != "require" || dsn.Query().Get("connect_timeout") != "5" ||
		!slices.Contains(cfg.Database.Init, "SET search_path TO public") {
		t.Fatal("PostgreSQL connection settings did not match the supplied environment")
	}
	pool := db.From(ctx).Pool()
	if pool == nil || pool.Stats().MaxOpenConnections != 7 || pool != db.From(ctx).Pool() {
		t.Fatal("expected the application to reuse a PostgreSQL pool capped at 7 connections")
	}

	for name, database := range map[string]int{"default": 2, "cache": 5} {
		connection := cfg.Redis.Connections[name]
		endpoint := parseConfiguredURL(t, connection.URL)
		password, _ := endpoint.User.Password()
		if endpoint.Host != "valkey.invalid:6380" || password != "test#only" ||
			endpoint.Query().Get("read_timeout") != "2s" || connection.DB != database {
			t.Fatalf("unexpected Valkey configuration for %s", name)
		}
		if redis.Connection(ctx, name) != redis.Connection(ctx, name) {
			t.Fatalf("expected Valkey connection %s to reuse its client", name)
		}
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := redis.From(ctx).Get(canceled, "example:key").Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Valkey GET on canceled context returned %v", err)
	}
	if err := pool.PingContext(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("PostgreSQL ping on canceled context returned %v", err)
	}
	client.Get("/up").AssertOK()
}

func TestInfrastructureKeepsExplicitConnectionURLs(t *testing.T) {
	client := infrastructureApp(t, map[string]string{
		"DATABASE_URL": "postgres://example@primary.invalid/transit?connect_timeout=3",
		"PGSQL_URL":    "postgres://example@fallback.invalid/transit",
		"PGSQL_HOST":   "ignored.invalid",
		"REDIS_URL":    "rediss://explicit.invalid:6380/4?read_timeout=7s",
		"REDIS_HOST":   "ignored.invalid",
	})
	cfg := config.From(client.Context())
	dsn := parseConfiguredURL(t, cfg.Database.URL)
	if dsn.Hostname() != "primary.invalid" || dsn.Query().Get("connect_timeout") != "3" {
		t.Fatal("DATABASE_URL and its connection timeout must take precedence")
	}
	valkey := parseConfiguredURL(t, cfg.Redis.Connections["default"].URL)
	if valkey.Scheme != "rediss" || valkey.Hostname() != "explicit.invalid" ||
		valkey.Path != "/4" || valkey.Query().Get("read_timeout") != "7s" ||
		valkey.Query().Get("dial_timeout") != "2s" {
		t.Fatal("REDIS_URL must preserve TLS, the database, and provided timeouts")
	}
}

func TestProcessorClientResolvesRelativePathsAndReportsFailures(t *testing.T) {
	client := infrastructureApp(t, map[string]string{
		"PROCESSOR_URL":         "http://processor.invalid:8080",
		"PROCESSOR_ADMIN_TOKEN": "test-only-token",
	})
	fake := httpclienttest.New(client).PreventStrayRequests().
		Respond("*/ready", httpclienttest.Text("ready")).
		Respond("*/unavailable", httpclienttest.Status(http.StatusServiceUnavailable)).
		Respond("*/failed-connection", httpclienttest.FailedConnection())
	ctx := client.Context()
	shared := services.From(ctx)
	if shared.Processor != services.From(ctx).Processor || shared.ProcessorAdminToken != "test-only-token" {
		t.Fatal("expected the configured Processor client and token on application services")
	}

	response, err := shared.Processor.Get(ctx, "/ready")
	if err != nil || response.Text() != "ready" {
		t.Fatalf("Processor success response = %v, %v", response, err)
	}
	first := fake.Sent()[0]
	if first.URL != "http://processor.invalid:8080/ready" ||
		first.Header.Get("Accept") != "application/json" || first.Header.Get("Authorization") != "" {
		t.Fatal("unexpected URL or headers on the Processor request")
	}

	_, err = shared.Processor.Post(ctx, "/unavailable")
	if status, ok := errors.AsType[*httpclient.StatusError](err); !ok || status.Response.Status != 503 {
		t.Fatalf("Processor HTTP 503 returned %v", err)
	}
	_, err = shared.Processor.Get(ctx, "/failed-connection")
	if _, ok := errors.AsType[*httpclient.ConnectionError](err); !ok {
		t.Fatalf("Processor connection failure returned %v", err)
	}
	fake.AssertSentCount(3)
}

func TestProcessorClientHonorsConfiguredTimeoutAndCancellation(t *testing.T) {
	client := infrastructureApp(t, map[string]string{"PROCESSOR_HTTP_TIMEOUT": "15ms"})
	ctx, cancel := context.WithTimeout(client.Context(), time.Second)
	defer cancel()
	processor := services.From(ctx).Processor.Transport(waitForCancellation{})
	_, err := processor.Get(ctx, "/slow")
	if failure, ok := errors.AsType[*httpclient.ConnectionError](err); !ok || !failure.Timeout() || ctx.Err() != nil {
		t.Fatalf("expected the Processor timeout before the parent deadline, got %v", err)
	}
	cancel()
	if _, err := processor.Get(ctx, "/canceled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Processor request on canceled context returned %v", err)
	}
}

type waitForCancellation struct{}

func (waitForCancellation) RoundTrip(request *http.Request) (*http.Response, error) {
	<-request.Context().Done()
	return nil, request.Context().Err()
}

func infrastructureApp(t *testing.T, settings map[string]string) *laraveltest.Client {
	t.Helper()
	options := bootstrap.Options()
	options.Env = config.NewEnv(map[string]string{
		"APP_ENV":           "testing",
		"PASSWORD_PEPPER":   fixtures.PasswordPepper,
		"APP_BASE_PATH":     t.TempDir(),
		"SESSION_DRIVER":    "memory",
		"CACHE_STORE":       "memory",
		"QUEUE_CONNECTION":  "sync",
		"OTEL_SDK_DISABLED": "true",
	})
	return laraveltest.New(t, options, laraveltest.Env(settings))
}

func parseConfiguredURL(t *testing.T, address string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal("connection URL did not parse")
	}
	return parsed
}
