// Command gateway 启动 AmadeusGate 热路径与控制面 HTTP 服务。
// main 仅负责配置加载、依赖装配、路由注册与优雅退出，不包含业务逻辑。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/config"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/db"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/auth"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/catalog"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/ledger"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/gateway"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/jwt"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/log"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/middleware"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/rediscli"
)

const (
	startupTimeout  = 5 * time.Second
	shutdownTimeout = 10 * time.Second
	readHeaderTime  = 5 * time.Second
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	logger := log.New(cfg.Log)
	slog.SetDefault(logger)

	startCtx, cancelStart := context.WithTimeout(context.Background(), startupTimeout)
	mysqlDB, err := db.Open(startCtx, cfg.MySQL)
	if err != nil {
		cancelStart()
		slog.Error("open mysql", "error", err)
		os.Exit(1)
	}
	defer func() {
		if closeErr := mysqlDB.Close(); closeErr != nil {
			slog.Warn("close mysql", "error", closeErr)
		}
	}()

	redisClient := rediscli.New(cfg.Redis)
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			slog.Warn("close redis", "error", closeErr)
		}
	}()
	if err := rediscli.Ping(startCtx, redisClient); err != nil {
		// 保持启动降级能力：Redis 不可用时告警但不阻断目录/账本直连 MySQL。
		slog.Warn("redis ping failed at startup; cache will degrade to mysql", "error", err)
	}
	cancelStart()

	jwtMgr := jwt.NewManager(cfg.JWT.Secret, cfg.JWT.TTL, cfg.JWT.Issuer)

	authRepo := auth.NewMySQLRepository(mysqlDB)
	authSvc := auth.NewService(authRepo, jwtMgr, auth.NewRedisAPIKeyCache(redisClient))
	authHandler := auth.NewHandler(authSvc)

	catalogRepo := catalog.NewCachedRepository(
		catalog.NewMySQLRepository(mysqlDB),
		catalog.NewRedisModelCache(redisClient),
		cfg.Cache.ModelTTL,
		cfg.Cache.ModelNullTTL,
	)
	catalogSvc := catalog.NewService(catalogRepo)
	catalogHandler := catalog.NewHandler(catalogSvc)

	ledgerRepo := ledger.NewMySQLRepository(mysqlDB)
	ledgerSvc := ledger.NewService(ledgerRepo, nil)
	ledgerHandler := ledger.NewHandler(ledgerSvc)

	router := gateway.NewRouter(gateway.Dependencies{
		AuthHandler:    authHandler,
		CatalogHandler: catalogHandler,
		LedgerHandler:  ledgerHandler,
		JWTAuth:        middleware.Auth(jwtMgr),
		APIKeyAuth:     middleware.APIKeyAuth(authSvc),
	})

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           router,
		ReadHeaderTimeout: readHeaderTime,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("amadeus-gate gateway listening", "addr", cfg.HTTP.Addr)
		if serveErr := srv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case serveErr := <-errCh:
		slog.Error("gateway server error", "error", serveErr)
		os.Exit(1)
	case sig := <-sigCh:
		slog.Info("shutting down gateway", "signal", sig.String())
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("gateway shutdown failed", "error", err)
		os.Exit(1)
	}
	slog.Info("amadeus-gate gateway stopped cleanly")
}
