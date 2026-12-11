package feature_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestStopProgressProfileKeepsAuthenticationAndOmitsBearer(t *testing.T) {
	const rawBearer = "bogus fixture bearer"
	var records bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&records, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	client := infrastructureApp(t, map[string]string{"STOP_PROGRESS_PROFILING": "true"})
	client.WithHeader("Authorization", "Bearer "+rawBearer).
		GetJSON("/api/v1/lines/1/vehicles/stop-progress").AssertStatus(401).
		AssertJSON(map[string]string{"message": "Unauthenticated."})
	out := records.String()
	if !strings.Contains(out, `"msg":"stop progress profile"`) ||
		!strings.Contains(out, `"authentication":`) ||
		!strings.Contains(out, `"handler_total":`) || strings.Contains(out, rawBearer) {
		t.Fatal("a profile with safe authentication and total timings was expected")
	}
}
