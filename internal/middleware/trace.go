package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/oklog/ulid/v2"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
)

// TraceIDHeader 是跨链路透传的请求追踪头名称。
const TraceIDHeader = "X-Trace-Id"

// TraceID 从请求头读取或生成新的 ULID trace_id，写入 request context 与响应头。
func TraceID() gin.HandlerFunc {
	return func(c *gin.Context) {
		traceID := strings.TrimSpace(c.GetHeader(TraceIDHeader))
		if traceID == "" || len(traceID) > 64 {
			traceID = ulid.Make().String()
		}

		ctx := ctxkey.WithTraceID(c.Request.Context(), traceID)
		c.Request = c.Request.WithContext(ctx)
		c.Header(TraceIDHeader, traceID)
		c.Next()
	}
}
