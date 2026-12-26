package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-sql-driver/mysql"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
)

// ErrAPIKeyNotFound 表示指定的 API Key 不存在或不属于当前用户。
var ErrAPIKeyNotFound = errors.New("api key not found")

// Repository 定义账号与 API Key 的数据访问契约。
type Repository interface {
	CreateUserWithWallet(ctx context.Context, u *User) (uint64, error)
	GetUserByUsername(ctx context.Context, username string) (*User, error)
	CreateAPIKey(ctx context.Context, k *APIKey) (uint64, error)
	GetAPIKeyByHash(ctx context.Context, hash string) (*APIKey, error)
	ListAPIKeysByUser(ctx context.Context, userID uint64) ([]*APIKey, error)
	RevokeAPIKey(ctx context.Context, userID, keyID uint64) (string, error)
}

// MySQLRepository 是基于 database/sql 的 auth 仓储实现。
type MySQLRepository struct {
	db *sql.DB
}

var _ Repository = (*MySQLRepository)(nil)

// NewMySQLRepository 构造 MySQLRepository。
func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

// CreateUserWithWallet 在单个事务内创建用户并初始化 0 余额钱包。
func (r *MySQLRepository) CreateUserWithWallet(ctx context.Context, u *User) (userID uint64, retErr error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			retErr = errors.Join(retErr, fmt.Errorf("rollback tx: %w", rbErr))
		}
	}()

	res, err := tx.ExecContext(ctx, "INSERT INTO users(username, password_hash) VALUES(?, ?)",
		u.Username, u.PasswordHash)
	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			return 0, errs.New(errs.CodeUserExists, "username already exists", http.StatusConflict)
		}
		return 0, fmt.Errorf("create user: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("get last insert id: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		"INSERT INTO wallets(user_id, balance_micros, total_topup_micros, total_spent_micros) VALUES(?, 0, 0, 0)",
		id); err != nil {
		return 0, fmt.Errorf("init wallet: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit tx: %w", err)
	}

	return uint64(id), nil
}

// GetUserByUsername 按用户名查询用户；未找到返回 (nil, nil)。
func (r *MySQLRepository) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	row := r.db.QueryRowContext(ctx,
		"SELECT id, username, password_hash, created_at, updated_at FROM users WHERE username = ?",
		username)
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get user by username: %w", err)
	}
	return &u, nil
}

// CreateAPIKey 写入新 API Key 并返回自增 ID。
func (r *MySQLRepository) CreateAPIKey(ctx context.Context, k *APIKey) (uint64, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO api_keys(user_id, name, key_prefix, key_hash, budget_limit_micros, spent_micros, rpm_limit, status)
		 VALUES(?, ?, ?, ?, ?, 0, ?, ?)`,
		k.UserID, k.Name, k.KeyPrefix, k.KeyHash, k.BudgetLimitMicros, k.RPMLimit, k.Status)
	if err != nil {
		return 0, fmt.Errorf("insert api key: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("api key last insert id: %w", err)
	}
	return uint64(id), nil
}

// GetAPIKeyByHash 按 SHA-256 哈希查询 API Key；未找到返回 (nil, nil)。
func (r *MySQLRepository) GetAPIKeyByHash(ctx context.Context, hash string) (*APIKey, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT id, user_id, name, key_prefix, key_hash, budget_limit_micros, spent_micros, rpm_limit, status, created_at, updated_at
		 FROM api_keys WHERE key_hash = ?`, hash)
	var k APIKey
	err := row.Scan(
		&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash,
		&k.BudgetLimitMicros, &k.SpentMicros, &k.RPMLimit, &k.Status,
		&k.CreatedAt, &k.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get api key by hash: %w", err)
	}
	return &k, nil
}

// ListAPIKeysByUser 列出指定租户名下的全部 API Key。
func (r *MySQLRepository) ListAPIKeysByUser(ctx context.Context, userID uint64) ([]*APIKey, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, user_id, name, key_prefix, key_hash, budget_limit_micros, spent_micros, rpm_limit, status, created_at, updated_at
		 FROM api_keys WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer func() {
		// 读取结果集结束后关闭游标，best-effort 释放连接。
		_ = rows.Close()
	}()

	var list []*APIKey
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(
			&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash,
			&k.BudgetLimitMicros, &k.SpentMicros, &k.RPMLimit, &k.Status,
			&k.CreatedAt, &k.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan api key: %w", err)
		}
		list = append(list, &k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api keys: %w", err)
	}
	return list, nil
}

// RevokeAPIKey 将属于指定用户的 API Key 标记为吊销，返回其 key_hash 供调用方清理缓存。
func (r *MySQLRepository) RevokeAPIKey(ctx context.Context, userID, keyID uint64) (string, error) {
	var hash string
	err := r.db.QueryRowContext(ctx,
		"SELECT key_hash FROM api_keys WHERE id = ? AND user_id = ?", keyID, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrAPIKeyNotFound
	}
	if err != nil {
		return "", fmt.Errorf("query api key for revoke: %w", err)
	}

	if _, err := r.db.ExecContext(ctx,
		"UPDATE api_keys SET status = ? WHERE id = ? AND user_id = ?",
		APIKeyStatusRevoked, keyID, userID); err != nil {
		return "", fmt.Errorf("revoke api key: %w", err)
	}
	return hash, nil
}
