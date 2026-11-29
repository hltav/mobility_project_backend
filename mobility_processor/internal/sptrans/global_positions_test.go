package sptrans

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

const syntheticGlobalPositions = `{"hr":"10:17","l":[{"cl":2506,"c":"8000-1","sl":1,"lt0":"Centro","lt1":"Lapa","qv":3,"vs":[
	{"p":123456789012345678901,"a":true,"ta":"2026-11-27T13:16:05.120Z","py":-23.51,"px":-46.70},
	{"p":"00017","a":false,"ta":"2026-11-27T13:16:09+00:00","py":-23.52,"px":-46.69},
	{"p":"00018","a":true,"py":-23.55,"px":-46.65}
]}]}`

func TestGlobalPositionsHTTPSAndSession(t *testing.T) {
	client, err := NewGlobalPositionClient("synthetic")
	if err != nil {
		t.Fatal(err)
	}
	logins, requests := 0, 0
	client.httpClient.Transport = predictionRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" {
			t.Fatal("global collection and authentication must use HTTPS")
		}
		switch r.URL.Path {
		case "/v2.1/Login/Autenticar":
			logins++
			if r.Method != http.MethodPost || r.URL.Query().Get("token") != "synthetic" {
				t.Fatal("wrong login request")
			}
			response := syntheticHTTP(200, "true")
			response.Header.Set("Set-Cookie", "session=synthetic; Path=/; Secure")
			return response, nil
		case "/v2.1/Posicao":
			requests++
			cookie, err := r.Cookie("session")
			if r.Method != http.MethodGet || r.URL.RawQuery != "" || err != nil || cookie.Value != "synthetic" {
				t.Fatal("expected a global request with the session cookie")
			}
			return syntheticHTTP(200, syntheticGlobalPositions), nil
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
			return nil, nil
		}
	})
	for range 2 {
		snapshot, err := client.GetGlobalPositions(context.Background(), DefaultGlobalPositionBytes)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.ReferenceTime != "10:17" || snapshot.ReceivedAt.IsZero() || len(snapshot.Lines) != 1 {
			t.Fatalf("unexpected snapshot: %+v", snapshot)
		}
		line := snapshot.Lines[0]
		if line.CL != 2506 || line.Code != "8000-1" || line.SL != 1 ||
			line.Origin != "Lapa" || line.Destination != "Centro" || len(line.Vehicles) != 3 {
			t.Fatalf("unexpected line: %+v", line)
		}
		a, b, missing := line.Vehicles[0], line.Vehicles[1], line.Vehicles[2]
		if a.Prefix != "123456789012345678901" || b.Prefix != "00017" ||
			a.CapturedAt == nil || *a.CapturedAt != "2026-11-27T13:16:05.120Z" ||
			len(a.Issues) != 0 || len(b.Issues) != 0 || missing.CapturedAt != nil || len(missing.Issues) == 0 {
			t.Fatalf("unexpected positions: %+v", line.Vehicles)
		}
	}
	if logins != 1 || requests != 2 {
		t.Fatalf("request counts: login=%d global=%d", logins, requests)
	}
}

func TestGlobalPositionsRejectsIncompletePayloadsAndHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		limit      int64
		want       error
	}{
		{"missing lines", `{"hr":"10:17"}`, 200, 200, ErrIncompleteResponse},
		{"truncated JSON", `{"hr":"10:17","l":[`, 200, 200, ErrIncompleteResponse},
		{"invalid JSON", `{"hr":!}`, 200, 200, ErrInvalidPositionResponse},
		{"vehicle count mismatch", `{"hr":"10:17","l":[{"cl":1,"c":"1000-10","sl":1,"lt0":"B","lt1":"A","qv":1,"vs":[]}]}`, 200, 200, ErrIncompleteResponse},
		{"oversize", syntheticGlobalPositions, 200, 100, ErrResponseTooLarge},
		{"invalid HTTP status", "{}", 503, 200, ErrHTTPStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := syntheticClient(t, func(*http.Request) (*http.Response, error) { return syntheticHTTP(tc.status, tc.body), nil }, true)
			result, err := client.GetGlobalPositions(context.Background(), tc.limit)
			if result != nil || !errors.Is(err, tc.want) {
				t.Fatalf("got (%+v, %v), want %v", result, err, tc.want)
			}
		})
	}
}

func TestGlobalPositionsCancelsInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := syntheticClient(t, func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, r.Context().Err()
	}, true)
	result, err := client.GetGlobalPositions(ctx, DefaultGlobalPositionBytes)
	if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("got (%+v, %v), want cancellation", result, err)
	}
}
