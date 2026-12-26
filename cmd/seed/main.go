// Command seed 幂等初始化演示租户、钱包余额（$10）、Agent 硬预算 API Key（$5）与默认上游模型。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/config"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/db"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/auth"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/catalog"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/domain/ledger"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/jwt"
)

const (
	demoUsername    = "okabe"
	demoPassword    = "el-psy-kongroo"
	demoTopUpMicros = 10_000_000 // $10.00
	demoKeyBudget   = 5_000_000  // $5.00
	demoKeyRPM      = 600
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	mysqlDB, err := db.Open(ctx, cfg.MySQL)
	if err != nil {
		slog.Error("open mysql", "error", err)
		os.Exit(1)
	}
	defer func() {
		_ = mysqlDB.Close()
	}()

	jwtMgr := jwt.NewManager(cfg.JWT.Secret, cfg.JWT.TTL, cfg.JWT.Issuer)
	authRepo := auth.NewMySQLRepository(mysqlDB)
	authSvc := auth.NewService(authRepo, jwtMgr, nil)
	catalogSvc := catalog.NewService(catalog.NewMySQLRepository(mysqlDB))
	ledgerSvc := ledger.NewService(ledger.NewMySQLRepository(mysqlDB), nil)

	userID, err := ensureDemoUser(ctx, authRepo, authSvc)
	if err != nil {
		slog.Error("seed demo user", "error", err)
		os.Exit(1)
	}

	wallet, err := ledgerSvc.GetWallet(ctx, userID)
	if err != nil {
		slog.Error("query wallet", "error", err)
		os.Exit(1)
	}
	if wallet.BalanceMicros == 0 {
		res, err := ledgerSvc.TopUp(ctx, userID, demoTopUpMicros)
		if err != nil {
			slog.Error("topup demo wallet", "error", err)
			os.Exit(1)
		}
		slog.Info("topped up demo wallet", "user_id", userID, "balance_micros", res.BalanceAfterMicros)
	}

	keys, err := authSvc.ListAPIKeys(ctx, userID)
	if err != nil {
		slog.Error("list demo api keys", "error", err)
		os.Exit(1)
	}
	if len(keys) == 0 {
		created, err := authSvc.CreateAPIKey(ctx, auth.CreateAPIKeyInput{
			UserID:            userID,
			Name:              "demo-coding-agent",
			BudgetLimitMicros: demoKeyBudget,
			RPMLimit:          demoKeyRPM,
		})
		if err != nil {
			slog.Error("create demo api key", "error", err)
			os.Exit(1)
		}
		// 仅首次初始化时向标准输出打印明文密钥，供本地 curl / k6 直接使用。
		fmt.Printf("DEMO_USER=%s DEMO_PASSWORD=%s\n", demoUsername, demoPassword)
		fmt.Printf("DEMO_API_KEY=%s (budget=$5.00, rpm=%d)\n", created.PlaintextKey, demoKeyRPM)
	} else {
		slog.Info("demo api keys already exist", "count", len(keys))
	}

	mockAddr := os.Getenv("MOCK_LLM_ADDR")
	if mockAddr == "" {
		mockAddr = ":8090"
	}
	mockBaseURL := "http://127.0.0.1" + mockAddr
	seedModels := []catalog.CreateModelInput{
		{
			ModelKey:          "mock-gpt",
			Provider:          "mock",
			UpstreamBaseURL:   mockBaseURL,
			UpstreamModel:     "mock-gpt",
			InputMicrosPer1M:  500_000,   // $0.50 / 1M input
			OutputMicrosPer1M: 1_500_000, // $1.50 / 1M output
			DefaultMaxTokens:  1024,
		},
		{
			ModelKey:          "deepseek-chat",
			Provider:          "deepseek",
			UpstreamBaseURL:   "https://api.deepseek.com",
			UpstreamModel:     "deepseek-chat",
			UpstreamAPIKeyEnv: "DEEPSEEK_API_KEY",
			InputMicrosPer1M:  270_000,   // $0.27 / 1M input
			OutputMicrosPer1M: 1_100_000, // $1.10 / 1M output
			DefaultMaxTokens:  2048,
		},
	}

	for _, in := range seedModels {
		if _, err := catalogSvc.Create(ctx, in); err != nil {
			var appErr *errs.AppError
			if errors.As(err, &appErr) && appErr.Code == errs.CodeModelExists {
				continue
			}
			slog.Error("seed model", "model_key", in.ModelKey, "error", err)
			os.Exit(1)
		}
		slog.Info("seeded model", "model_key", in.ModelKey)
	}

	slog.Info("amadeus-gate seed completed", "user_id", userID)
}

func ensureDemoUser(ctx context.Context, repo auth.Repository, svc *auth.Service) (uint64, error) {
	existing, err := repo.GetUserByUsername(ctx, demoUsername)
	if err != nil {
		return 0, err
	}
	if existing != nil {
		return existing.ID, nil
	}
	return svc.Register(ctx, demoUsername, demoPassword)
}
