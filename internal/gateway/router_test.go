package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/auth"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/catalog"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/ledger"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/jwt"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/middleware"
)

type noopKeyAuth struct{}

func (noopKeyAuth) AuthenticateKey(_ context.Context, _ string) (ctxkey.APIKeyAuth, error) {
	return ctxkey.APIKeyAuth{}, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized)
}

func TestRouterHealthzNotFoundAndAuthGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)
	jwtMgr := jwt.NewManager("0123456789abcdef0123456789abcdef", time.Hour, "amadeus-gate")

	r := NewRouter(Dependencies{
		AuthHandler:    auth.NewHandler(nil),
		CatalogHandler: catalog.NewHandler(nil),
		LedgerHandler:  ledger.NewHandler(nil),
		JWTAuth:        middleware.Auth(jwtMgr),
		APIKeyAuth:     middleware.APIKeyAuth(noopKeyAuth{}),
	})

	t.Run("healthz returns 200 and trace header", func(t *testing.T) {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if w.Header().Get(middleware.TraceIDHeader) == "" {
			t.Error("expected non-empty X-Trace-Id header")
		}
	})

	t.Run("unknown route returns unified JSON 404", func(t *testing.T) {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/does-not-exist", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
		var body struct {
			Code errs.Code `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal 404 body: %v", err)
		}
		if body.Code != errs.CodeInternal {
			t.Errorf("code = %d, want %d", body.Code, errs.CodeInternal)
		}
	})

	t.Run("protected routes require auth", func(t *testing.T) {
		protected := []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/v1/wallet"},
			{http.MethodPost, "/api/v1/keys"},
			{http.MethodPost, "/api/v1/models"},
			{http.MethodPost, "/api/v1/quota/direct-deduct"},
		}
		for _, tc := range protected {
			req := httptest.NewRequestWithContext(context.Background(), tc.method, tc.path, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s status = %d, want 401", tc.method, tc.path, w.Code)
			}
		}
	})
}
