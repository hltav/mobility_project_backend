package bootstrap

import (
	"net"
	"net/url"
	"strings"

	"go.laravel.com/config"
)

func configureInfrastructure(cfg *config.Config, env *config.Env) {
	// PHP uses pgsql as a driver name. Laravel Go selects the driver from the URL.
	if cfg.Database.Default == "pgsql" {
		cfg.Database.Default = ""
	}
	if cfg.Database.URL == "" {
		cfg.Database.URL = env.String("PGSQL_URL", "")
		if cfg.Database.URL == "" {
			cfg.Database.URL = postgresURL(env)
		}
	}
	cfg.Database.URL = postgresConnectTimeout(cfg.Database.URL)
	cfg.Database.WriteURL = postgresConnectTimeout(cfg.Database.WriteURL)
	if cfg.Database.URL != "" || cfg.Database.WriteURL != "" {
		cfg.Database.Init = append(cfg.Database.Init, "SET search_path TO public")
	}

	address := env.String("REDIS_URL", "")
	if address == "" {
		endpoint := url.URL{
			Scheme: "redis",
			Host:   net.JoinHostPort(env.String("REDIS_HOST", "127.0.0.1"), env.String("REDIS_PORT", "6379")),
		}
		username, password := env.String("REDIS_USERNAME", ""), env.String("REDIS_PASSWORD", "")
		if password != "" {
			endpoint.User = url.UserPassword(username, password)
		} else if username != "" {
			endpoint.User = url.User(username)
		}
		address = endpoint.String()
	}
	address = valkeyTimeouts(address)
	for _, name := range []string{"default", "cache"} {
		connection := cfg.Redis.Connections[name]
		connection.URL = address
		cfg.Redis.Connections[name] = connection
	}
}

func postgresURL(env *config.Env) string {
	host := env.String("PGSQL_HOST", "")
	if host == "" {
		return ""
	}
	endpoint := url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(host, env.String("PGSQL_PORT", "5432")),
		Path:   "/" + env.String("PGSQL_DATABASE", "open_transit"),
		User:   url.User(env.String("PGSQL_USERNAME", "mobility_pg")),
	}
	if password := env.String("PGSQL_PASSWORD", ""); password != "" {
		endpoint.User = url.UserPassword(endpoint.User.Username(), password)
	}
	options := url.Values{"sslmode": {env.String("PGSQL_SSLMODE", "prefer")}}
	endpoint.RawQuery = options.Encode()
	return endpoint.String()
}

func postgresConnectTimeout(address string) string {
	if !strings.HasPrefix(address, "postgres://") && !strings.HasPrefix(address, "postgresql://") {
		return address
	}
	return withURLDefaults(address, url.Values{"connect_timeout": {"5"}})
}

func valkeyTimeouts(address string) string {
	return withURLDefaults(address, url.Values{
		"dial_timeout":  {"2s"},
		"read_timeout":  {"2s"},
		"write_timeout": {"2s"},
		"pool_timeout":  {"2s"},
	})
}

func withURLDefaults(address string, defaults url.Values) string {
	endpoint, err := url.Parse(address)
	if err != nil {
		return address
	}
	options, err := url.ParseQuery(endpoint.RawQuery)
	if err != nil {
		return address
	}
	for name, value := range defaults {
		if !options.Has(name) {
			options[name] = value
		}
	}
	endpoint.RawQuery = options.Encode()
	return endpoint.String()
}
