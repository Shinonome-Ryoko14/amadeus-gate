package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-sql-driver/mysql"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
)

// Repository 定义模型目录的数据访问契约。
type Repository interface {
	Create(ctx context.Context, m *Model) (uint64, error)
	GetByKey(ctx context.Context, modelKey string) (*Model, error)
	List(ctx context.Context, limit, offset int) ([]*Model, error)
	Count(ctx context.Context) (int64, error)
}

// MySQLRepository 是基于 database/sql 的模型目录仓储实现。
type MySQLRepository struct {
	db *sql.DB
}

var _ Repository = (*MySQLRepository)(nil)

// NewMySQLRepository 构造 MySQLRepository。
func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

// Create 插入新模型配置；model_key 重复返回 CodeModelExists。
func (r *MySQLRepository) Create(ctx context.Context, m *Model) (uint64, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO models(model_key, provider, upstream_base_url, upstream_model, upstream_api_key_env,
		 input_micros_per_1m, output_micros_per_1m, default_max_tokens, status)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ModelKey, m.Provider, m.UpstreamBaseURL, m.UpstreamModel, m.UpstreamAPIKeyEnv,
		m.InputMicrosPer1M, m.OutputMicrosPer1M, m.DefaultMaxTokens, m.Status)
	if err != nil {
		var me *mysql.MySQLError
		if errors.As(err, &me) && me.Number == 1062 {
			return 0, errs.New(errs.CodeModelExists, "model_key already exists", http.StatusConflict)
		}
		return 0, fmt.Errorf("insert model: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("model last insert id: %w", err)
	}
	return uint64(id), nil
}

// GetByKey 按对外 model_key 查询模型；未找到返回 (nil, nil)。
func (r *MySQLRepository) GetByKey(ctx context.Context, modelKey string) (*Model, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT id, model_key, provider, upstream_base_url, upstream_model, upstream_api_key_env,
		 input_micros_per_1m, output_micros_per_1m, default_max_tokens, status, created_at, updated_at
		 FROM models WHERE model_key = ?`, modelKey)
	var m Model
	err := row.Scan(
		&m.ID, &m.ModelKey, &m.Provider, &m.UpstreamBaseURL, &m.UpstreamModel, &m.UpstreamAPIKeyEnv,
		&m.InputMicrosPer1M, &m.OutputMicrosPer1M, &m.DefaultMaxTokens, &m.Status,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get model by key: %w", err)
	}
	return &m, nil
}

// List 分页查询模型列表。
func (r *MySQLRepository) List(ctx context.Context, limit, offset int) ([]*Model, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, model_key, provider, upstream_base_url, upstream_model, upstream_api_key_env,
		 input_micros_per_1m, output_micros_per_1m, default_max_tokens, status, created_at, updated_at
		 FROM models ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	defer func() {
		// 遍历完成后释放结果集游标。
		_ = rows.Close()
	}()

	var list []*Model
	for rows.Next() {
		var m Model
		if err := rows.Scan(
			&m.ID, &m.ModelKey, &m.Provider, &m.UpstreamBaseURL, &m.UpstreamModel, &m.UpstreamAPIKeyEnv,
			&m.InputMicrosPer1M, &m.OutputMicrosPer1M, &m.DefaultMaxTokens, &m.Status,
			&m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan model: %w", err)
		}
		list = append(list, &m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate models: %w", err)
	}
	return list, nil
}

// Count 统计模型总数。
func (r *MySQLRepository) Count(ctx context.Context) (int64, error) {
	var total int64
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM models").Scan(&total); err != nil {
		return 0, fmt.Errorf("count models: %w", err)
	}
	return total, nil
}
