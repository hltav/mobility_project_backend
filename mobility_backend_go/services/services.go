package services

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/httpclient"
)

type Services struct {
	GTFSPreviewEnabled    bool
	GTFSStudioEnabled     bool
	GTFSStudioAdminIDs    []string
	Auth                  Auth
	Passwords             *Passwords
	StopProgressProfiling bool
	Processor             *httpclient.Client
	ProcessorAdminToken   string
}

func Register(app *laravel.Registrar) error {
	env := app.Env()
	passwords, err := newPasswords(env)
	if err != nil {
		return err
	}
	baseURL := env.Value("PROCESSOR_URL", "http://localhost:8080", processorURL)
	timeout := env.Value("PROCESSOR_HTTP_TIMEOUT", 5*time.Second, positiveDuration)
	connectTimeout := env.Value("PROCESSOR_CONNECT_TIMEOUT", 2*time.Second, positiveDuration)
	app.Services(&Services{
		GTFSPreviewEnabled:    env.Bool("GTFS_PREVIEW_ENABLED", false),
		GTFSStudioEnabled:     env.Bool("GTFS_STUDIO_ENABLED", false),
		GTFSStudioAdminIDs:    env.List("GTFS_STUDIO_ADMIN_IDS"),
		Auth:                  Auth{TokenPrefix: env.String("SANCTUM_TOKEN_PREFIX", "")},
		Passwords:             passwords,
		StopProgressProfiling: env.Bool("STOP_PROGRESS_PROFILING", false),
		Processor: httpclient.BaseURL(baseURL).
			AcceptJSON().
			Timeout(timeout).
			ConnectTimeout(connectTimeout).
			CheckRedirect(func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}).
			EnsureSuccessful(),
		ProcessorAdminToken: env.String("PROCESSOR_ADMIN_TOKEN", ""),
	})
	return nil
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}

func processorURL(value string) (string, error) {
	endpoint, err := url.Parse(value)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return "", errors.New("expected an HTTP(S) base URL without credentials")
	}
	return value, nil
}

func positiveDuration(value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, errors.New("expected a positive duration such as 2s")
	}
	return duration, nil
}
