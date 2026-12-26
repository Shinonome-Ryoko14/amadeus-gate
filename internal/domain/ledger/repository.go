package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
)

// 账本仓储哨兵错误，供 service 层映射为业务错误码。
var (
	ErrWalletNotFound      = errors.New("wallet not found")
	ErrInsufficientBalance = errors.New("insufficient wallet balance")
	ErrKeyBudgetExceeded   = errors.New("api key budget exceeded")
	ErrDuplicateEvent      = errors.New("duplicate usage event")
)

// Repository 定义钱包与双分录账本的数据访问契约。
type Repository interface {
	GetWallet(ctx context.Context, userID uint64) (*Wallet, error)
	TopUpTx(ctx context.Context, userID uint64, amountMicros int64, entryNo string) (int64, error)
	DeductDirectTx(ctx context.Context, ev *UsageEvent, entryNo string) (int64, error)
	SettleEventTx(ctx context.Context, ev *UsageEvent, entryNo string) (bool, error)
	ListLedgerEntries(ctx context.Context, userID uint64, limit, offset int) ([]*Entry, error)
}

// MySQLRepository 是基于 database/sql 手写 SQL 的账本仓储实现。
type MySQLRepository struct {
	db *sql.DB
}

var _ Repository = (*MySQLRepository)(nil)

// NewMySQLRepository 构造 MySQLRepository。
func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

// GetWallet 查询租户钱包快照；不存在返回 (nil, ErrWalletNotFound)。
func (r *MySQLRepository) GetWallet(ctx context.Context, userID uint64) (*Wallet, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT user_id, balance_micros, total_topup_micros, total_spent_micros, created_at, updated_at
		 FROM wallets WHERE user_id = ?`, userID)
	var w Wallet
	err := row.Scan(&w.UserID, &w.BalanceMicros, &w.TotalTopUpMicros, &w.TotalSpentMicros, &w.CreatedAt, &w.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrWalletNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get wallet: %w", err)
	}
	return &w, nil
}

// TopUpTx 在单个 MySQL 事务中原子增加钱包余额并写入不可变充值流水。
func (r *MySQLRepository) TopUpTx(ctx context.Context, userID uint64, amountMicros int64, entryNo string) (balanceAfter int64, retErr error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			retErr = errors.Join(retErr, fmt.Errorf("rollback tx: %w", rbErr))
		}
	}()

	res, err := tx.ExecContext(ctx,
		`UPDATE wallets
		 SET balance_micros = balance_micros + ?, total_topup_micros = total_topup_micros + ?
		 WHERE user_id = ?`,
		amountMicros, amountMicros, userID)
	if err != nil {
		return 0, fmt.Errorf("topup wallet: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("topup rows affected: %w", err)
	}
	if affected == 0 {
		return 0, ErrWalletNotFound
	}

	if err := tx.QueryRowContext(ctx,
		"SELECT balance_micros FROM wallets WHERE user_id = ?", userID).Scan(&balanceAfter); err != nil {
		return 0, fmt.Errorf("query balance after topup: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ledger_entries(entry_no, user_id, key_id, reservation_id, entry_type, delta_micros, balance_after_micros, overage_micros)
		 VALUES(?, ?, 0, '', ?, ?, ?, 0)`,
		entryNo, userID, EntryTypeTopUp, amountMicros, balanceAfter); err != nil {
		return 0, fmt.Errorf("insert topup ledger entry: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit topup tx: %w", err)
	}
	return balanceAfter, nil
}

// DeductDirectTx 是 V0 同步直连 MySQL 基线事务（演进自原 W2-3 CreateWithStock）：
// 同一事务内完成幂等写 usage_events → 条件扣减总钱包余额 → 条件扣减单 Key 硬预算 → 写双分录账本。
// 任意一层预算不足均回滚整个事务，保证严格 0 超刷。
func (r *MySQLRepository) DeductDirectTx(ctx context.Context, ev *UsageEvent, entryNo string) (balanceAfter int64, retErr error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			retErr = errors.Join(retErr, fmt.Errorf("rollback tx: %w", rbErr))
		}
	}()

	// 1. 先插入 usage_events，利用 reservation_id / event_id 唯一索引直接阻断并发重放。
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO usage_events(event_id, reservation_id, user_id, key_id, model_key,
		 prompt_tokens, completion_tokens, freeze_micros, actual_micros, status, trace_id)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.EventID, ev.ReservationID, ev.UserID, ev.KeyID, ev.ModelKey,
		ev.PromptTokens, ev.CompletionTokens, ev.FreezeMicros, ev.ActualMicros, ev.Status, ev.TraceID,
	); err != nil {
		if isDuplicateKey(err) {
			return 0, ErrDuplicateEvent
		}
		return 0, fmt.Errorf("insert usage event: %w", err)
	}

	// 2. 第一层防超刷：条件更新账户总钱包余额（WHERE balance_micros >= cost）。
	res, err := tx.ExecContext(ctx,
		`UPDATE wallets
		 SET balance_micros = balance_micros - ?, total_spent_micros = total_spent_micros + ?
		 WHERE user_id = ? AND balance_micros >= ?`,
		ev.ActualMicros, ev.ActualMicros, ev.UserID, ev.ActualMicros)
	if err != nil {
		return 0, fmt.Errorf("deduct wallet balance: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("wallet rows affected: %w", err)
	}
	if affected == 0 {
		return 0, ErrInsufficientBalance
	}

	// 3. 第二层防超刷：条件更新单 Agent API Key 硬预算（WHERE status = 1 AND spent_micros + cost <= budget_limit_micros）。
	res, err = tx.ExecContext(ctx,
		`UPDATE api_keys
		 SET spent_micros = spent_micros + ?
		 WHERE id = ? AND user_id = ? AND status = 1 AND spent_micros + ? <= budget_limit_micros`,
		ev.ActualMicros, ev.KeyID, ev.UserID, ev.ActualMicros)
	if err != nil {
		return 0, fmt.Errorf("deduct api key budget: %w", err)
	}
	affected, err = res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("api key rows affected: %w", err)
	}
	if affected == 0 {
		return 0, ErrKeyBudgetExceeded
	}

	// 4. 读取变动后快照并追加不可变双分录账本。
	if err := tx.QueryRowContext(ctx,
		"SELECT balance_micros FROM wallets WHERE user_id = ?", ev.UserID).Scan(&balanceAfter); err != nil {
		return 0, fmt.Errorf("query balance after deduct: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ledger_entries(entry_no, user_id, key_id, reservation_id, entry_type, delta_micros, balance_after_micros, overage_micros)
		 VALUES(?, ?, ?, ?, ?, ?, ?, 0)`,
		entryNo, ev.UserID, ev.KeyID, ev.ReservationID, EntryTypeUsageSettle, -ev.ActualMicros, balanceAfter); err != nil {
		return 0, fmt.Errorf("insert settle ledger entry: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit direct deduct tx: %w", err)
	}
	return balanceAfter, nil
}

// SettleEventTx 是供 M3 Kafka 异步消费者调用的幂等落账事务。
// 返回 duplicated=true 表示该 reservation_id 此前已落账，调用方可直接 ACK 跳过。
func (r *MySQLRepository) SettleEventTx(ctx context.Context, ev *UsageEvent, entryNo string) (duplicated bool, retErr error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			retErr = errors.Join(retErr, fmt.Errorf("rollback tx: %w", rbErr))
		}
	}()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO usage_events(event_id, reservation_id, user_id, key_id, model_key,
		 prompt_tokens, completion_tokens, freeze_micros, actual_micros, status, trace_id)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.EventID, ev.ReservationID, ev.UserID, ev.KeyID, ev.ModelKey,
		ev.PromptTokens, ev.CompletionTokens, ev.FreezeMicros, ev.ActualMicros, ev.Status, ev.TraceID,
	); err != nil {
		if isDuplicateKey(err) {
			return true, nil
		}
		return false, fmt.Errorf("insert usage event: %w", err)
	}

	// released / expired 或 0 费用结算只需记录 usage_events 审计轨迹，不产生扣款流水。
	if ev.Status != UsageStatusSettled || ev.ActualMicros <= 0 {
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("commit zero-cost settle tx: %w", err)
		}
		return false, nil
	}

	// 锁定钱包行以精确计算扣减额与可能的外部 SDK 尾差 overage_micros，确保余额永不跌破 0。
	var curBalance int64
	if err := tx.QueryRowContext(ctx,
		"SELECT balance_micros FROM wallets WHERE user_id = ? FOR UPDATE", ev.UserID).Scan(&curBalance); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrWalletNotFound
		}
		return false, fmt.Errorf("lock wallet for settle: %w", err)
	}

	deduct := ev.ActualMicros
	var overage int64
	if deduct > curBalance {
		overage = deduct - curBalance
		deduct = curBalance
	}
	balanceAfter := curBalance - deduct

	if _, err := tx.ExecContext(ctx,
		`UPDATE wallets
		 SET balance_micros = ?, total_spent_micros = total_spent_micros + ?
		 WHERE user_id = ?`,
		balanceAfter, deduct, ev.UserID); err != nil {
		return false, fmt.Errorf("update wallet on settle: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		"UPDATE api_keys SET spent_micros = spent_micros + ? WHERE id = ?",
		deduct, ev.KeyID); err != nil {
		return false, fmt.Errorf("update api key spent on settle: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ledger_entries(entry_no, user_id, key_id, reservation_id, entry_type, delta_micros, balance_after_micros, overage_micros)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		entryNo, ev.UserID, ev.KeyID, ev.ReservationID, EntryTypeUsageSettle, -deduct, balanceAfter, overage); err != nil {
		return false, fmt.Errorf("insert settle ledger entry: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit settle tx: %w", err)
	}
	return false, nil
}

// ListLedgerEntries 按时间倒序分页查询用户的账本流水。
func (r *MySQLRepository) ListLedgerEntries(ctx context.Context, userID uint64, limit, offset int) ([]*Entry, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, entry_no, user_id, key_id, reservation_id, entry_type, delta_micros, balance_after_micros, overage_micros, created_at
		 FROM ledger_entries WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`,
		userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list ledger entries: %w", err)
	}
	defer func() {
		// 遍历完成后释放游标。
		_ = rows.Close()
	}()

	var list []*Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(
			&e.ID, &e.EntryNo, &e.UserID, &e.KeyID, &e.ReservationID,
			&e.EntryType, &e.DeltaMicros, &e.BalanceAfterMicros, &e.OverageMicros, &e.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan ledger entry: %w", err)
		}
		list = append(list, &e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ledger entries: %w", err)
	}
	return list, nil
}

func isDuplicateKey(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}
