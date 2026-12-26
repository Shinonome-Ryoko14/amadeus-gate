package middleware

import (
	"context"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/response"
)

// APIKeyAuthenticator 定义从明文 ag-... API Key 解析并验证租户与预算元数据的接口。
type APIKeyAuthenticator interface {
	AuthenticateKey(ctx context.Context, rawKey string) (ctxkey.APIKeyAuth, error)
}

// APIKeyAuth 校验 Authorization: Bearer ag-...，成功后将 APIKeyAuth 与 UserID 注入上下文。
func APIKeyAuth(authenticator APIKeyAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawKey, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			unauthorized(c)
			return
		}

		info, err := authenticator.AuthenticateKey(c.Request.Context(), rawKey)
		if err != nil {
			response.Fail(c.Writer, err)
			c.Abort()
			return
		}

		ctx := ctxkey.WithAPIKeyAuth(c.Request.Context(), info)
		ctx = ctxkey.WithUserID(ctx, info.UserID)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
