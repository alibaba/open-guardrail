package bootstrap

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alibaba/open-guardrail/internal/config"
)

type readyLog struct {
	slog.Handler
	url chan string
}

func (l readyLog) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "server ready" {
		record.Attrs(func(a slog.Attr) bool {
			if a.Key == "url" {
				l.url <- a.Value.String()
			}
			return true
		})
	}
	return l.Handler.Handle(ctx, record)
}

func TestServeHandler(t *testing.T) {
	t.Setenv("OPEN_GUARDRAIL_INSTANCE_ID", "test-instance")
	for _, tc := range []struct {
		name, publicURL string
		wrap            bool
	}{
		{"default", "", false},
		{"listener origin", "", true},
		{"public origin", "https://example.org", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config.Config{
				Listen: "127.0.0.1:0", PublicURL: tc.publicURL, DataDir: t.TempDir(),
				Database: config.Database{Driver: "sqlite", MaxConnections: 1, Migrations: "auto"},
			}
			ready := make(chan string, 1)
			logger := slog.New(readyLog{slog.NewTextHandler(t.Output(), nil), ready})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				if !tc.wrap {
					done <- Serve(ctx, c, logger)
					return
				}
				done <- ServeWithOptions(ctx, c, logger, ServeOptions{
					WrapHandler: func(next http.Handler, origin string) http.Handler {
						return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							w.Header().Set("X-Test-Origin", origin)
							next.ServeHTTP(w, r)
						})
					},
				})
			}()
			var url string
			select {
			case err := <-done:
				t.Fatalf("server exited before ready: %v", err)
			case url = <-ready:
			}
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/readyz", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK || resp.Header.Get("X-OpenGuardrail-Instance-Id") != "test-instance" {
				t.Fatalf("unexpected readiness response: %s %v", resp.Status, resp.Header)
			}
			want := tc.publicURL
			if tc.wrap && want == "" {
				want = url
			}
			if got := resp.Header.Get("X-Test-Origin"); got != want {
				t.Fatalf("origin = %q, want %q", got, want)
			}
		})
	}
}

func TestServeRejectsUnsafeInstanceID(t *testing.T) {
	for _, id := range []string{"bad\r\nX-Injected: yes", "a b", strings.Repeat("a", 129)} {
		t.Setenv("OPEN_GUARDRAIL_INSTANCE_ID", id)
		if err := Serve(t.Context(), config.Config{}, nil); err == nil || !strings.Contains(err.Error(), "OPEN_GUARDRAIL_INSTANCE_ID") {
			t.Fatalf("instance ID %q: %v", id, err)
		}
	}
}
