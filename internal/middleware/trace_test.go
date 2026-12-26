package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/oklog/ulid/v2"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
)

func TestTraceIDGeneratesULIDWhenMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var ctxTrace string
	r := gin.New()
	r.Use(TraceID())
	r.GET("/ping", func(c *gin.Context) {
		ctxTrace, _ = ctxkey.TraceID(c.Request.Context())
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/ping", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	headerTrace := w.Header().Get(TraceIDHeader)
	if headerTrace == "" || headerTrace != ctxTrace {
		t.Fatalf("trace mismatch: header=%q ctx=%q", headerTrace, ctxTrace)
	}
	if _, err := ulid.Parse(headerTrace); err != nil {
		t.Errorf("generated trace_id %q is not a valid ULID: %v", headerTrace, err)
	}
}

func TestTraceIDPreservesIncomingHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var ctxTrace string
	r := gin.New()
	r.Use(TraceID())
	r.GET("/ping", func(c *gin.Context) {
		ctxTrace, _ = ctxkey.TraceID(c.Request.Context())
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/ping", nil)
	req.Header.Set(TraceIDHeader, "trace-custom-123")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if got := w.Header().Get(TraceIDHeader); got != "trace-custom-123" || ctxTrace != "trace-custom-123" {
		t.Errorf("trace = (header=%q, ctx=%q), want trace-custom-123", got, ctxTrace)
	}
}
