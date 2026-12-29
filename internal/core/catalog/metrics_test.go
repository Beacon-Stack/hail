package catalog

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/beacon-stack/pulse/pkg/metrics"
)

// Every way a call can end is counted as itself, and says the right thing
// about whether the app is there.
func TestMetrics_HowACallEnded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{}`))
		case "/garbled":
			_, _ = w.Write([]byte(`<html>`))
		case "/refused":
			w.WriteHeader(http.StatusConflict)
		case "/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/slow":
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	const untouched = -1
	for name, tc := range map[string]struct {
		url       string
		path      string
		locateErr error
		ctx       func() (context.Context, context.CancelFunc)
		outcome   string
		located   int
		reachable int
	}{
		"ok":          {url: srv.URL, path: "/ok", outcome: "ok", located: 1, reachable: 1},
		"not found":   {url: srv.URL, path: "/nothing", outcome: "not_found", located: 1, reachable: 1},
		"refused":     {url: srv.URL, path: "/refused", outcome: "refused", located: 1, reachable: 1},
		"broken":      {url: srv.URL, path: "/broken", outcome: "error", located: 1, reachable: 1},
		"garbled":     {url: srv.URL, path: "/garbled", outcome: "error", located: 1, reachable: 1},
		"unreachable": {url: gone.URL, path: "/ok", outcome: "unreachable", located: 1, reachable: 0},
		"not located": {locateErr: ErrNoApp, outcome: "not_located", located: 0, reachable: 0},
		"timeout": {url: srv.URL, path: "/slow", outcome: "timeout", located: 1, reachable: 0, ctx: func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 20*time.Millisecond)
		}},
		"canceled": {url: srv.URL, path: "/slow", outcome: "canceled", located: 1, reachable: untouched, ctx: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(20*time.Millisecond, cancel)
			return ctx, cancel
		}},
		"canceled while locating": {locateErr: context.Canceled, outcome: "canceled", located: untouched, reachable: untouched},
	} {
		t.Run(name, func(t *testing.T) {
			svc := New(func(context.Context, Kind) (App, error) {
				return App{URL: tc.url, APIKey: "k"}, tc.locateErr
			}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
			m := metrics.New(metrics.Options{App: "hail"})
			svc.Instrument(m.Registerer())

			ctx, cancel := context.Background(), context.CancelFunc(func() {})
			if tc.ctx != nil {
				ctx, cancel = tc.ctx()
			}
			defer cancel()
			var out struct{}
			if err := svc.get(ctx, Show, tc.path, nil, &out); (err == nil) != (tc.outcome == "ok") {
				t.Fatalf("the call ended with %v", err)
			} else if err != nil && !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrNotFound) {
				t.Errorf("the error lost its kind: %v", err)
			}

			rec := httptest.NewRecorder()
			m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			body := rec.Body.String()
			for _, line := range strings.Split(body, "\n") {
				if !strings.HasPrefix(line, "hail_catalog_calls_total{") {
					continue
				}
				want := strings.Contains(line, `outcome="`+tc.outcome+`",target="pilot"`)
				if got := strings.HasSuffix(line, " 1"); got != want {
					t.Errorf("counted %s", line)
				}
			}
			for gauge, want := range map[string]int{"hail_catalog_located": tc.located, "hail_catalog_reachable": tc.reachable} {
				series := gauge + `{app="hail",target="pilot"} `
				switch {
				case want == untouched && strings.Contains(body, series):
					t.Errorf("%s was set by a call that says nothing about it", gauge)
				case want != untouched && !strings.Contains(body, series+map[int]string{0: "0", 1: "1"}[want]+"\n"):
					t.Errorf("%s is not %d", gauge, want)
				}
			}
		})
	}
}
