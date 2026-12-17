package api_test

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"yice/internal/api"
	"yice/internal/store"
)

type discardWriter struct {
	hdr http.Header
}

func (d *discardWriter) Header() http.Header {
	if d.hdr == nil {
		d.hdr = make(http.Header)
	}
	return d.hdr
}
func (d *discardWriter) WriteHeader(int) {}
func (d *discardWriter) Write(p []byte) (int, error) {
	return len(p), nil
}

func newAuthBenchHandler(b *testing.B) (http.Handler, string, string) {
	b.Helper()
	st, err := store.Open(filepath.Join(b.TempDir(), "yice.db"))
	if err != nil {
		b.Fatalf("open store: %v", err)
	}
	b.Cleanup(func() { st.Close() })
	ctx := b.Context()
	raw, _, err := st.EnsureSetupToken(ctx, time.Hour)
	if err != nil {
		b.Fatal(err)
	}
	u, err := st.SetupOwner(ctx, raw, "owner", "owner@example.com", "password12345")
	if err != nil {
		b.Fatal(err)
	}
	pat, _, err := st.CreateAPIToken(ctx, u.ID, "bench", "write", 30)
	if err != nil {
		b.Fatal(err)
	}
	sess, _, err := st.CreateSession(ctx, u.ID, store.ClientIOS, "bench", "UA", "127.0.0.1", 0)
	if err != nil {
		b.Fatal(err)
	}
	// Warm last_seen_at so the throttle path (no write) is measured for both.
	if _, _, err := st.AuthenticateAPIToken(ctx, pat); err != nil {
		b.Fatal(err)
	}
	if _, _, err := st.AuthenticateSession(ctx, sess); err != nil {
		b.Fatal(err)
	}
	srv := api.New(st, log.New(io.Discard, "", 0))
	return srv.Handler(), pat, sess
}

func BenchmarkAuthMiddleware(b *testing.B) {
	handler, pat, sess := newAuthBenchHandler(b)
	b.Run("HealthzNoAuth", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			handler.ServeHTTP(&discardWriter{}, req)
		}
	})
	b.Run("APITokenMe", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			req.Header.Set("Authorization", "Bearer "+pat)
			handler.ServeHTTP(&discardWriter{}, req)
		}
	})
	b.Run("SessionBearerMe", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			req.Header.Set("Authorization", "Bearer "+sess)
			handler.ServeHTTP(&discardWriter{}, req)
		}
	})
	b.Run("SessionCookieMe", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			req.AddCookie(&http.Cookie{Name: "yice_session", Value: sess})
			handler.ServeHTTP(&discardWriter{}, req)
		}
	})
}
