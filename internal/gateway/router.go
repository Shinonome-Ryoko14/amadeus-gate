// Package gateway 装配 AmadeusGate 热路径与控制面的 HTTP 路由和公共中间件。
package gateway

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/auth"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/catalog"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/ledger"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/middleware"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/response"
)

// Dependencies 汇总 gateway 路由装配所需的各领域处理器与鉴权中间件。
type Dependencies struct {
	AuthHandler    *auth.Handler
	CatalogHandler *catalog.Handler
	LedgerHandler  *ledger.Handler
	JWTAuth        gin.HandlerFunc
	APIKeyAuth     gin.HandlerFunc
}

// NewRouter 构造统一响应契约、带 trace_id 与统一 panic 兜底的 Gin 引擎。
func NewRouter(deps Dependencies) *gin.Engine {
	r := gin.New()
	r.Use(middleware.TraceID())
	r.Use(unifiedRecovery())

	r.NoRoute(func(c *gin.Context) {
		response.Fail(c.Writer, errs.New(errs.CodeInternal, "route not found", http.StatusNotFound))
	})

	r.GET("/healthz", func(c *gin.Context) {
		response.OK(c.Writer, gin.H{"service": "amadeus-gate-gateway", "status": "ok"})
	})

	// OpenAI 兼容公开模型列表入口（M2 将在此挂载 /v1/chat/completions 透明流式代理）。
	r.GET("/v1/models", deps.CatalogHandler.ListOpenAI)

	v1 := r.Group("/api/v1")
	{
		authGroup := v1.Group("/auth")
		{
			authGroup.POST("/register", deps.AuthHandler.Register)
			authGroup.POST("/login", deps.AuthHandler.Login)
		}

		models := v1.Group("/models")
		{
			models.GET("", deps.CatalogHandler.List)
			models.GET("/:model_key", deps.CatalogHandler.GetByKey)
			models.POST("", deps.JWTAuth, deps.CatalogHandler.Create)
		}

		keys := v1.Group("/keys", deps.JWTAuth)
		{
			keys.POST("", deps.AuthHandler.CreateAPIKey)
			keys.GET("", deps.AuthHandler.ListAPIKeys)
			keys.DELETE("/:id", deps.AuthHandler.RevokeAPIKey)
		}

		wallet := v1.Group("/wallet", deps.JWTAuth)
		{
			wallet.GET("", deps.LedgerHandler.GetWallet)
			wallet.POST("/topup", deps.LedgerHandler.TopUp)
		}

		v1.GET("/ledger/entries", deps.JWTAuth, deps.LedgerHandler.ListLedgerEntries)

		// V0 同步直连 MySQL 基线扣款接口（API Key 鉴权），用于对比 M2/M3 Redis+Lua+Kafka 削峰效果。
		v1.POST("/quota/direct-deduct", deps.APIKeyAuth, deps.LedgerHandler.DirectDeduct)
	}

	return r
}

func unifiedRecovery() gin.HandlerFunc {
	return gin.CustomRecovery(func(c *gin.Context, recovered any) {
		traceID, _ := ctxkey.TraceID(c.Request.Context())
		slog.Error("panic recovered", "trace_id", traceID, "panic", fmt.Sprint(recovered))
		response.Fail(c.Writer, errs.New(errs.CodeInternal, "internal server error", http.StatusInternalServerError))
		c.Abort()
	})
}
