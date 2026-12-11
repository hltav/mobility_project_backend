package feature_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/models"
	"app/tests/fixtures"
)

func TestPasswordPepperRequiredAtStartup(t *testing.T) {
	for _, test := range []struct{ name, value string }{
		{"absent", ""},
		{"too short", strings.Repeat("01", 31)},
		{"too long", strings.Repeat("01", 33)},
		{"invalid hex", strings.Repeat("g1", 32)},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings := map[string]string{"ARGON2ID_MEMORY_KIB": "24576",
				"ARGON2ID_ITERATIONS":     "2",
				"ARGON2ID_PARALLELISM":    "2",
				"ARGON2ID_SALT_BYTES":     "16",
				"ARGON2ID_HASH_BYTES":     "32",
				"ARGON2ID_MAX_CONCURRENT": "2",
				"APP_ENV":                 "testing", "APP_BASE_PATH": t.TempDir()}
			if test.value != "" {
				settings["PASSWORD_PEPPER"] = test.value
			}
			options := bootstrap.Options()
			options.Env = config.NewEnv(settings)
			app, err := laravel.New(options)
			if app != nil {
				_ = app.Close()
				t.Fatal("application started without a valid pepper")
			}
			if err == nil || !strings.Contains(err.Error(), "PASSWORD_PEPPER") {
				t.Fatal("startup did not report the pepper configuration error")
			}
			if test.value != "" && strings.Contains(err.Error(), test.value) {
				t.Fatal("startup error included the invalid pepper value")
			}
		})
	}
}

func TestPasswordAuthArgon2idHTTP(t *testing.T) {
	socket, database := os.Getenv("SANCTUM_FIXTURE_SOCKET"), os.Getenv("SANCTUM_FIXTURE_DB")
	if socket == "" || database == "" {
		t.Skip("requires a disposable PostgreSQL fixture")
	}
	if !strings.HasPrefix(filepath.Clean(socket), "/tmp/open-transit-sanctum.") ||
		!strings.HasPrefix(database, "sanctum_fixture_") {
		t.Fatal("expected a disposable Sanctum fixture")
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
		"APP_ENV":                 "testing", "PASSWORD_PEPPER": fixtures.PasswordPepper, "APP_BASE_PATH": t.TempDir(), "DATABASE_URL": dsn.String(),
		"SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync", "OTEL_SDK_DISABLED": "true",
	})
	client := laraveltest.New(t, options)
	ctx := client.Context()

	const email, password = "argon-http@example.invalid", "oté-2026"
	const short = "oté2026"
	client.PostJSON("/api/auth/register", map[string]string{
		"name": "Argon test user", "email": email, "password": short, "password_confirmation": short,
	}).AssertStatus(422).AssertJSONPath("errors.password.0", "A senha deve ter no mínimo 8 caracteres.")
	client.PostJSON("/api/auth/register", map[string]string{
		"name": "Argon test user", "email": email, "password": password, "password_confirmation": password,
	}).AssertStatus(201)
	user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
	if err != nil || user.Password == nil || !strings.HasPrefix(*user.Password, "$argon2id$v=19$m=24576,t=2,p=2$") {
		t.Fatal("registration did not persist the expected PHC hash")
	}

	legacy, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	legacyHash := string(legacy)
	const legacyEmail, socialEmail = "legacy-http@example.invalid", "social-http@example.invalid"
	for _, user := range []models.User{
		{Name: "Legacy fixture", Email: legacyEmail, Password: &legacyHash},
		{Name: "Social fixture", Email: socialEmail},
	} {
		if err := model.Create(ctx, &user); err != nil {
			t.Fatal("could not create the disposable account fixture")
		}
	}
	for _, credentials := range []map[string]string{
		{"email": email, "password": "incorrect-password"},
		{"email": "absent@example.invalid", "password": password},
		{"email": legacyEmail, "password": password},
		{"email": socialEmail, "password": password},
	} {
		client.PostJSON("/api/auth/login", credentials).AssertStatus(401).
			AssertJSON(map[string]string{"message": "Credenciais inválidas."})
	}

	client.PostJSON("/api/auth/login", map[string]string{"email": email, "password": password}).AssertOK()
	stored, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
	if err != nil || stored.Password == nil || *stored.Password != *user.Password {
		t.Fatal("login modified the password hash")
	}
}
