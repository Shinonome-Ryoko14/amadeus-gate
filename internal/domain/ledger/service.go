package ledger

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
)

const (
	defaultEntriesLimit = 20
	maxEntriesLimit     = 100
)

// BalanceSyncHook 在充值成功后通知实时配额层（M2 Redis 钱包池）同步增量余额。
type BalanceSyncHook interface {
	OnWalletTopUp(ctx context.Context, userID uint64, deltaMicros int64) error
}

// Service 提供钱包查询、充值、账本查询、V0 同步扣款与 M3 异步幂等落账业务。
type Service struct {
	repo     Repository
	syncHook BalanceSyncHook
}

// NewService 构造 ledger.Service，syncHook 允许为 nil（M1 同步模式）。
func NewService(repo Repository, syncHook BalanceSyncHook) *Service {
	return &Service{repo: repo, syncHook: syncHook}
}

// GetWallet 查询指定用户的钱包快照。
func (s *Service) GetWallet(ctx context.Context, userID uint64) (*Wallet, error) {
	if userID == 0 {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized)
	}
	w, err := s.repo.GetWallet(ctx, userID)
	if err != nil {
		if errors.Is(err, ErrWalletNotFound) {
			return nil, errs.New(errs.CodeWalletNotFound, "wallet not found", http.StatusNotFound)
		}
		return nil, err
	}
	return w, nil
}

// TopUp 为用户钱包原子充值（单位：微美元），并触发可选的 Redis 额度同步钩子。
func (s *Service) TopUp(ctx context.Context, userID uint64, amountMicros int64) (*TopUpResult, error) {
	if userID == 0 {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized)
	}
	if amountMicros <= 0 {
		return nil, errs.New(errs.CodeLedgerInvalid, "amount_micros must be positive", http.StatusBadRequest)
	}

	entryNo := ulid.Make().String()
	balanceAfter, err := s.repo.TopUpTx(ctx, userID, amountMicros, entryNo)
	if err != nil {
		if errors.Is(err, ErrWalletNotFound) {
			return nil, errs.New(errs.CodeWalletNotFound, "wallet not found", http.StatusNotFound)
		}
		return nil, fmt.Errorf("topup wallet: %w", err)
	}

	if s.syncHook != nil {
		if err := s.syncHook.OnWalletTopUp(ctx, userID, amountMicros); err != nil {
			// MySQL 充值已成功提交，Redis 增量失败由 Worldline Reconciler 兜底收敛。
			slog.Warn("sync wallet topup to redis", "user_id", userID, "delta_micros", amountMicros, "error", err)
		}
	}

	return &TopUpResult{
		EntryNo:            entryNo,
		UserID:             userID,
		AmountMicros:       amountMicros,
		BalanceAfterMicros: balanceAfter,
	}, nil
}

// DeductDirect 是 V0 同步直连 MySQL 双层硬预算防超扣入口（供 V0 基线压测使用）。
func (s *Service) DeductDirect(ctx context.Context, in DirectDeductInput) (*DirectDeductResult, error) {
	if in.UserID == 0 || in.KeyID == 0 || strings.TrimSpace(in.ModelKey) == "" || in.CostMicros <= 0 {
		return nil, errs.New(errs.CodeLedgerInvalid, "invalid direct deduct input", http.StatusBadRequest)
	}

	rsvID := strings.TrimSpace(in.ReservationID)
	if rsvID == "" {
		rsvID = ulid.Make().String()
	}
	if len(rsvID) > 26 {
		return nil, errs.New(errs.CodeLedgerInvalid, "reservation_id exceeds 26 chars", http.StatusBadRequest)
	}

	ev := &UsageEvent{
		EventID:          ulid.Make().String(),
		ReservationID:    rsvID,
		UserID:           in.UserID,
		KeyID:            in.KeyID,
		ModelKey:         strings.TrimSpace(in.ModelKey),
		PromptTokens:     in.PromptTokens,
		CompletionTokens: in.CompletionTokens,
		FreezeMicros:     in.CostMicros,
		ActualMicros:     in.CostMicros,
		Status:           UsageStatusSettled,
		TraceID:          in.TraceID,
	}
	entryNo := ulid.Make().String()

	balanceAfter, err := s.repo.DeductDirectTx(ctx, ev, entryNo)
	if err != nil {
		switch {
		case errors.Is(err, ErrDuplicateEvent):
			return nil, errs.Wrap(err, errs.CodeDuplicateEvent, "duplicate reservation_id", http.StatusConflict)
		case errors.Is(err, ErrInsufficientBalance):
			return nil, errs.Wrap(err, errs.CodeInsufficientBalance, "insufficient wallet balance", http.StatusPaymentRequired)
		case errors.Is(err, ErrKeyBudgetExceeded):
			return nil, errs.Wrap(err, errs.CodeKeyBudgetExceeded, "api key budget exceeded", http.StatusPaymentRequired)
		default:
			return nil, fmt.Errorf("deduct direct: %w", err)
		}
	}

	return &DirectDeductResult{
		EventID:            ev.EventID,
		ReservationID:      ev.ReservationID,
		EntryNo:            entryNo,
		CostMicros:         ev.ActualMicros,
		BalanceAfterMicros: balanceAfter,
	}, nil
}

// SettleEvent 供 M3 Kafka 异步消费者调用，保证按 reservation_id 精确一次落账。
func (s *Service) SettleEvent(ctx context.Context, in SettleEventInput) (bool, error) {
	if in.EventID == "" || in.ReservationID == "" || in.UserID == 0 || in.KeyID == 0 {
		return false, errs.New(errs.CodeLedgerInvalid, "invalid settle event", http.StatusBadRequest)
	}
	ev := &UsageEvent{
		EventID:          in.EventID,
		ReservationID:    in.ReservationID,
		UserID:           in.UserID,
		KeyID:            in.KeyID,
		ModelKey:         in.ModelKey,
		PromptTokens:     in.PromptTokens,
		CompletionTokens: in.CompletionTokens,
		FreezeMicros:     in.FreezeMicros,
		ActualMicros:     in.ActualMicros,
		Status:           in.Status,
		TraceID:          in.TraceID,
	}
	return s.repo.SettleEventTx(ctx, ev, ulid.Make().String())
}

// ListLedgerEntries 分页查询用户的双分录资金流水。
func (s *Service) ListLedgerEntries(ctx context.Context, userID uint64, page, pageSize int) ([]*Entry, error) {
	if userID == 0 {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized)
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultEntriesLimit
	}
	if pageSize > maxEntriesLimit {
		pageSize = maxEntriesLimit
	}
	return s.repo.ListLedgerEntries(ctx, userID, pageSize, (page-1)*pageSize)
}
