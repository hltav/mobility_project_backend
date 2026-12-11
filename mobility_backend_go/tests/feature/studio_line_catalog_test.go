package feature_test

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/dto"
	"app/services"
	"app/tests/fixtures"
)

const studioLineCatalogURL = "/api/v1/admin/gtfs/catalog/lines"

func TestStudioLineCatalogRequiresSanctum(t *testing.T) {
	app := infrastructureApp(t, map[string]string{
		"GTFS_STUDIO_ENABLED": "true", "GTFS_STUDIO_ADMIN_IDS": "1",
	})
	app.GetJSON(studioLineCatalogURL).AssertStatus(401)
}

func TestStudioLineCatalogPostgres(t *testing.T) {
	socket := filepath.Clean(os.Getenv("OPE68_FIXTURE_SOCKET"))
	if socket == "." {
		t.Skip("requires the disposable OPE-68 PostgreSQL socket")
	}
	if filepath.Dir(socket) != "/tmp" || !strings.HasPrefix(filepath.Base(socket), "ope68-catalog.") {
		t.Fatal("expected a disposable PostgreSQL fixture directory under /tmp")
	}
	dsn := url.URL{Scheme: "postgres", User: url.User("ope68_fixture"), Host: "localhost", Path: "/ope68_catalog"}
	dsn.RawQuery = url.Values{"host": {socket}, "port": {"55472"}, "sslmode": {"disable"}}.Encode()
	newApp := func(env, enabled string) *laraveltest.Client {
		options := bootstrap.Options()
		options.Env = config.NewEnv(map[string]string{
			"APP_ENV": env, "APP_URL": "http://example.com", "APP_BASE_PATH": t.TempDir(), "DATABASE_URL": dsn.String(),
			"PASSWORD_PEPPER": fixtures.PasswordPepper, "SESSION_DRIVER": "memory", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync",
			"GTFS_STUDIO_ENABLED": enabled, "GTFS_STUDIO_ADMIN_IDS": "1", "OTEL_SDK_DISABLED": "true",
		})
		return laraveltest.New(t, options)
	}

	app := newApp("testing", "true")
	ctx := app.Context()
	fake := httpclienttest.New(app).PreventStrayRequests()
	auth := services.Auth{}
	admin, err := auth.Register(ctx, "Fixture admin", "admin@example.invalid", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	other, err := auth.Register(ctx, "Fixture user", "user@example.invalid", "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	app.WithHeader("Authorization", "Bearer "+other.Token).GetJSON(studioLineCatalogURL).AssertStatus(403)
	for _, cfg := range [][2]string{{"testing", "false"}, {"production", "true"}} {
		newApp(cfg[0], cfg[1]).WithHeader("Authorization", "Bearer "+admin.Token).
			GetJSON(studioLineCatalogURL).AssertStatus(404)
	}
	adminClient := app.WithHeader("Authorization", "Bearer "+admin.Token)
	adminClient.GetJSON(studioLineCatalogURL).AssertOK().AssertJSON(map[string]any{
		"data": map[string]any{"total": 0, "records": []any{}},
	})
	const insert = `INSERT INTO public.lines
		(provider,sptrans_line_id,display_code,display_name,sptrans_direction,headsign_primary_to_secondary,headsign_secondary_to_primary)
		VALUES ('sptrans',11,'8-10','Raw A',1,' Centro ',' Bairro '),
		       ('sptrans',12,'8-10','Raw B',2,' Centro ',' Bairro '),
		       ('gtfs-fixture',NULL,'8-10','Another provider',NULL,NULL,'São Bento')`
	if _, err := db.From(ctx).Exec(ctx, insert); err != nil {
		t.Fatal(err)
	}
	if _, err := db.From(ctx).Exec(ctx, `INSERT INTO public.lines (provider,display_code,display_name)
		SELECT 'gtfs-fixture', 'Z-' || n, 'Fixture ' || n FROM generate_series(1,100) n`); err != nil {
		t.Fatal(err)
	}
	result := adminClient.GetJSON(studioLineCatalogURL).AssertOK().AssertHeader("Cache-Control", "no-store").
		AssertJSONPath("data.total", 103).AssertJSONCount("data.records", 103).
		AssertJSONPath("data.records.0", map[string]any{
			"id": 1, "code": "8-10", "name": "Bairro - Centro", "origin": "Bairro", "destination": "Centro",
			"provider": "sptrans", "sptrans_id": 11, "feed_source_id": nil,
		}).AssertJSONPath("data.records.1", map[string]any{
		"id": 2, "code": "8-10", "name": "Centro - Bairro", "origin": "Centro", "destination": "Bairro",
		"provider": "sptrans", "sptrans_id": 12, "feed_source_id": nil,
	}).AssertJSONPath("data.records.2", map[string]any{
		"id": 3, "code": "8-10", "name": "Another provider", "origin": nil, "destination": "São Bento",
		"provider": "gtfs-fixture", "sptrans_id": nil, "feed_source_id": nil,
	}).JSON[struct{ Data dto.LineCatalog }]()

	type page struct {
		Data struct {
			Data []struct{ ID int64 }
		}
	}
	var paginatedIDs []int64
	for n, size := range []int{100, 3} {
		old := adminClient.GetJSON(fmt.Sprintf("/api/lines?per_page=100&page=%d", n+1)).AssertOK().
			AssertJSONPath("data.total", 103).AssertJSONCount("data.data", size).JSON[page]()
		for _, line := range old.Data.Data {
			paginatedIDs = append(paginatedIDs, line.ID)
		}
	}
	ids := make([]int64, 0, len(result.Data.Records))
	for _, line := range result.Data.Records {
		ids = append(ids, line.ID)
	}
	slices.Sort(ids)
	slices.Sort(paginatedIDs)
	if !slices.Equal(ids, paginatedIDs) {
		t.Fatal("catalog did not preserve the exact operational row set")
	}
	adminClient.GetJSON("/api/lines?per_page=101").AssertOK().
		AssertJSONPath("data.per_page", 15).AssertJSONCount("data.data", 15)
	fake.AssertNothingSent()
}
