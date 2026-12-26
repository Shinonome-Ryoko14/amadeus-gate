package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/singleflight"
)

const modelCacheKeyPrefix = "ag:model:"

// ModelCache 抽象模型单点缓存，便于单测注入 fake 实现。
type ModelCache interface {
	Get(ctx context.Context, modelKey string) (*Model, bool, error)
	Set(ctx context.Context, modelKey string, m *Model, ttl time.Duration) error
	Delete(ctx context.Context, modelKey string) error
}

// RedisModelCache 基于 Redis 实现模型目录缓存：负缓存存 JSON null，脏数据自动自愈删除。
type RedisModelCache struct {
	client *redis.Client
}

var _ ModelCache = (*RedisModelCache)(nil)

// NewRedisModelCache 构造 RedisModelCache。
func NewRedisModelCache(client *redis.Client) *RedisModelCache {
	return &RedisModelCache{client: client}
}

// Get 读取模型缓存；miss 与负缓存通过 hit 区分。
func (c *RedisModelCache) Get(ctx context.Context, modelKey string) (*Model, bool, error) {
	key := modelCacheKeyPrefix + modelKey
	raw, err := c.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	var m *Model
	if err := json.Unmarshal(raw, &m); err != nil {
		// 脏缓存不应永久阻塞读取：尽力删除并回源 MySQL。
		_ = c.client.Del(ctx, key).Err()
		return nil, false, nil
	}
	return m, true, nil
}

// Set 写入模型缓存；m == nil 时写入 JSON null 负缓存。
func (c *RedisModelCache) Set(ctx context.Context, modelKey string, m *Model, ttl time.Duration) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, modelCacheKeyPrefix+modelKey, raw, ttl).Err()
}

// Delete 删除缓存。
func (c *RedisModelCache) Delete(ctx context.Context, modelKey string) error {
	return c.client.Del(ctx, modelCacheKeyPrefix+modelKey).Err()
}

// CachedRepository 用完整缓存三兄弟（Cache Aside + 负缓存防穿透 + singleflight 防击穿 + TTL 抖动防雪崩 + Redis 故障降级）装饰 Repository。
type CachedRepository struct {
	repo    Repository
	cache   ModelCache
	ttl     time.Duration
	nullTTL time.Duration
	jitter  func(base time.Duration) time.Duration
	sf      singleflight.Group
}

var _ Repository = (*CachedRepository)(nil)

// NewCachedRepository 构造带完整缓存保护的目录仓储。
func NewCachedRepository(repo Repository, cache ModelCache, ttl, nullTTL time.Duration) *CachedRepository {
	return &CachedRepository{
		repo:    repo,
		cache:   cache,
		ttl:     ttl,
		nullTTL: nullTTL,
		jitter:  defaultTTLJitter,
	}
}

// Create 写入 MySQL 后尽力清理可能存在的负缓存。
func (r *CachedRepository) Create(ctx context.Context, m *Model) (uint64, error) {
	id, err := r.repo.Create(ctx, m)
	if err != nil {
		return 0, err
	}
	if err := r.cache.Delete(ctx, m.ModelKey); err != nil {
		slog.Warn("delete model cache after create", "model_key", m.ModelKey, "error", err)
	}
	return id, nil
}

// GetByKey 先读缓存；未命中或缓存故障时经 singleflight 合并回源并带抖动回填。
func (r *CachedRepository) GetByKey(ctx context.Context, modelKey string) (*Model, error) {
	m, hit, err := r.cache.Get(ctx, modelKey)
	if err != nil {
		slog.Warn("get model cache", "model_key", modelKey, "error", err)
	} else if hit {
		return m, nil
	}

	val, err, _ := r.sf.Do(modelKey, func() (any, error) {
		// 使用无取消信号的上下文回源，防止首个等待者超时取消连带拖垮同 key 的其他并发请求。
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()

		row, dbErr := r.repo.GetByKey(dbCtx, modelKey)
		if dbErr != nil {
			return nil, dbErr
		}
		if row == nil {
			if setErr := r.cache.Set(dbCtx, modelKey, nil, r.nullTTL); setErr != nil {
				slog.Warn("set model null cache", "model_key", modelKey, "error", setErr)
			}
			return (*Model)(nil), nil
		}
		if setErr := r.cache.Set(dbCtx, modelKey, row, r.jitter(r.ttl)); setErr != nil {
			slog.Warn("set model cache", "model_key", modelKey, "error", setErr)
		}
		return row, nil
	})
	if err != nil {
		return nil, err
	}
	res, _ := val.(*Model)
	return res, nil
}

// List 透传 DB 查询，不做列表缓存。
func (r *CachedRepository) List(ctx context.Context, limit, offset int) ([]*Model, error) {
	return r.repo.List(ctx, limit, offset)
}

// Count 透传 DB 查询。
func (r *CachedRepository) Count(ctx context.Context) (int64, error) {
	return r.repo.Count(ctx)
}

// defaultTTLJitter 在 [0.85*base, 1.15*base] 范围内增加随机抖动以防止缓存雪崩。
func defaultTTLJitter(base time.Duration) time.Duration {
	if base <= 0 {
		return base
	}
	// factor in [0.85, 1.15)
	factor := 0.85 + rand.Float64()*0.30
	return time.Duration(float64(base) * factor)
}
