package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
)

type fakeAPIKeyAuthenticator struct {
	auth ctxkey.APIKeyAuth
	err  error
	got  string
}

func (f *fakeAPIKeyAuthenticator) AuthenticateKey(_ context.Context, rawKey string) (ctxkey.APIKeyAuth, error) {
	f.got = rawKey
	return f.auth, f.err
}

func TestAPIKeyAuthSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeAPIKeyAuthenticator{
		auth: ctxkey.APIKeyAuth{KeyID: 9, UserID: 42, BudgetLimitMicros: 5_000_000, RPMLimit: 60},
	}

	var gotAuth ctxkey.APIKeyAuth
	var gotUserID uint64
	r := gin.New()
	r.Use(APIKeyAuth(fake))
	r.GET("/v1/chat/completions", func(c *gin.Context) {
		gotAuth, _ = ctxkey.APIKey(c.Request.Context())
		gotUserID, _ = ctxkey.UserID(c.Request.Context())
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/chat/completions", nil)
	req.Header.Set("Authorization", "Bearer ag-secret-key-123")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if fake.got != "ag-secret-key-123" {
		t.Errorf("authenticator got %q, want ag-secret-key-123", fake.got)
	}
	if gotAuth.KeyID != 9 || gotUserID != 42 {
		t.Errorf("ctx = (%+v, uid=%d), want key=9 uid=42", gotAuth, gotUserID)
	}
}

func TestAPIKeyAuthRejectsRevoked(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := &fakeAPIKeyAuthenticator{
		err: errs.New(errs.CodeAPIKeyRevoked, "api key revoked", http.StatusUnauthorized),
	}

	r := gin.New()
	r.Use(APIKeyAuth(fake))
	r.GET("/v1/chat/completions", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/chat/completions", nil)
	req.Header.Set("Authorization", "Bearer ag-revoked")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	var body struct {
		Code errs.Code `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Code != errs.CodeAPIKeyRevoked {
		t.Errorf("code = %d, want %d", body.Code, errs.CodeAPIKeyRevoked)
	}
}
