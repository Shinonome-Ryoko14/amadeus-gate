package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/jwt"
)

const (
	apiKeyRawPrefix    = "ag-"
	apiKeyCachePrefix  = "ag:apikey:"
	apiKeyCacheTTL     = 5 * time.Minute
	defaultRPMLimit    = 60
	maxRPMLimit        = 100000
	apiKeyRandomBytes  = 24
	apiKeyPrefixLength = 12
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,32}$`)

// APIKeyCache 抽象 API Key 元数据缓存，允许在测试中替换为 nil 或 fake 实现。
type APIKeyCache interface {
	Get(ctx context.Context, keyHash string) (*APIKey, bool, error)
	Set(ctx context.Context, keyHash string, k *APIKey, ttl time.Duration) error
	Delete(ctx context.Context, keyHash string) error
}

// RedisAPIKeyCache 基于 Redis 缓存已鉴权的 API Key 元数据。
type RedisAPIKeyCache struct {
	client *redis.Client
}

var _ APIKeyCache = (*RedisAPIKeyCache)(nil)

// NewRedisAPIKeyCache 构造 RedisAPIKeyCache。
func NewRedisAPIKeyCache(client *redis.Client) *RedisAPIKeyCache {
	return &RedisAPIKeyCache{client: client}
}

// Get 读取 API Key 缓存；未命中返回 (nil, false, nil)。
func (c *RedisAPIKeyCache) Get(ctx context.Context, keyHash string) (*APIKey, bool, error) {
	raw, err := c.client.Get(ctx, apiKeyCachePrefix+keyHash).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var k APIKey
	if err := json.Unmarshal(raw, &k); err != nil {
		// 脏缓存尽力删除并回源 MySQL。
		_ = c.client.Del(ctx, apiKeyCachePrefix+keyHash).Err()
		return nil, false, nil
	}
	return &k, true, nil
}

// Set 写入 API Key 缓存。
func (c *RedisAPIKeyCache) Set(ctx context.Context, keyHash string, k *APIKey, ttl time.Duration) error {
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, apiKeyCachePrefix+keyHash, raw, ttl).Err()
}

// Delete 删除 API Key 缓存。
func (c *RedisAPIKeyCache) Delete(ctx context.Context, keyHash string) error {
	return c.client.Del(ctx, apiKeyCachePrefix+keyHash).Err()
}

// CreateAPIKeyInput 定义签发新 Agent API Key 的业务参数。
type CreateAPIKeyInput struct {
	UserID            uint64
	Name              string
	BudgetLimitMicros int64
	RPMLimit          uint32
}

// Service 提供用户认证与 API Key 生命周期管理。
type Service struct {
	repo   Repository
	tokens *jwt.Manager
	cache  APIKeyCache
}

// NewService 构造 auth.Service，cache 允许为 nil（退化为直查 MySQL）。
func NewService(repo Repository, tokens *jwt.Manager, cache APIKeyCache) *Service {
	return &Service{repo: repo, tokens: tokens, cache: cache}
}

func validateCredentials(username, password string) error {
	if !usernamePattern.MatchString(username) {
		return errs.New(errs.CodeInvalidParam, "invalid username", http.StatusBadRequest)
	}
	if len(password) < 8 || len(password) > 72 {
		return errs.New(errs.CodeInvalidParam, "invalid password", http.StatusBadRequest)
	}
	return nil
}

func loginFailed() error {
	return errs.New(errs.CodeLoginFailed, "invalid username or password", http.StatusUnauthorized)
}

// Register 校验入参、bcrypt 哈希并创建用户与初始钱包。
func (s *Service) Register(ctx context.Context, username, password string) (uint64, error) {
	if err := validateCredentials(username, password); err != nil {
		return 0, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("hash password: %w", err)
	}
	return s.repo.CreateUserWithWallet(ctx, &User{
		Username:     username,
		PasswordHash: string(hash),
	})
}

// Login 校验账号密码并签发 JWT。
func (s *Service) Login(ctx context.Context, username, password string) (string, error) {
	u, err := s.repo.GetUserByUsername(ctx, username)
	if err != nil {
		return "", err
	}
	if u == nil {
		return "", loginFailed()
	}

	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return "", loginFailed()
		}
		return "", fmt.Errorf("compare password hash: %w", err)
	}

	token, err := s.tokens.Generate(u.ID)
	if err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return token, nil
}

// CreateAPIKey 生成 ag-... 密钥，持久化 SHA-256 哈希并返回一次性明文。
func (s *Service) CreateAPIKey(ctx context.Context, in CreateAPIKeyInput) (*CreateAPIKeyResult, error) {
	name := strings.TrimSpace(in.Name)
	if in.UserID == 0 || name == "" || len(name) > 64 {
		return nil, errs.New(errs.CodeAPIKeyInvalid, "invalid api key name", http.StatusBadRequest)
	}
	if in.BudgetLimitMicros <= 0 {
		return nil, errs.New(errs.CodeAPIKeyInvalid, "budget_limit_micros must be positive", http.StatusBadRequest)
	}
	rpm := in.RPMLimit
	if rpm == 0 {
		rpm = defaultRPMLimit
	}
	if rpm > maxRPMLimit {
		return nil, errs.New(errs.CodeAPIKeyInvalid, "rpm_limit exceeds maximum", http.StatusBadRequest)
	}

	rawKey, err := generateRawAPIKey()
	if err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}
	keyHash := HashAPIKey(rawKey)
	prefix := rawKey[:apiKeyPrefixLength]

	k := &APIKey{
		UserID:            in.UserID,
		Name:              name,
		KeyPrefix:         prefix,
		KeyHash:           keyHash,
		BudgetLimitMicros: in.BudgetLimitMicros,
		RPMLimit:          rpm,
		Status:            APIKeyStatusActive,
	}
	id, err := s.repo.CreateAPIKey(ctx, k)
	if err != nil {
		return nil, err
	}
	k.ID = id
	return &CreateAPIKeyResult{Key: k, PlaintextKey: rawKey}, nil
}

// ListAPIKeys 返回用户的所有 API Key（不含明文）。
func (s *Service) ListAPIKeys(ctx context.Context, userID uint64) ([]*APIKey, error) {
	if userID == 0 {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized)
	}
	return s.repo.ListAPIKeysByUser(ctx, userID)
}

// RevokeAPIKey 吊销用户自己的 API Key，并尽力删除 Redis 缓存。
func (s *Service) RevokeAPIKey(ctx context.Context, userID, keyID uint64) error {
	if userID == 0 || keyID == 0 {
		return errs.New(errs.CodeAPIKeyInvalid, "invalid api key id", http.StatusBadRequest)
	}
	keyHash, err := s.repo.RevokeAPIKey(ctx, userID, keyID)
	if err != nil {
		if errors.Is(err, ErrAPIKeyNotFound) {
			return errs.New(errs.CodeAPIKeyNotFound, "api key not found", http.StatusNotFound)
		}
		return err
	}
	if s.cache != nil {
		if err := s.cache.Delete(ctx, keyHash); err != nil {
			slog.Warn("delete api key cache after revoke", "key_id", keyID, "error", err)
		}
	}
	return nil
}

// AuthenticateKey 验证 ag-... 密钥并返回注入上下文的凭证快照；先走缓存、故障降级 MySQL。
func (s *Service) AuthenticateKey(ctx context.Context, rawKey string) (ctxkey.APIKeyAuth, error) {
	if !strings.HasPrefix(rawKey, apiKeyRawPrefix) || len(rawKey) < apiKeyPrefixLength {
		return ctxkey.APIKeyAuth{}, errs.New(errs.CodeUnauthorized, "invalid api key", http.StatusUnauthorized)
	}

	keyHash := HashAPIKey(rawKey)
	var k *APIKey

	if s.cache != nil {
		cached, hit, err := s.cache.Get(ctx, keyHash)
		if err != nil {
			slog.Warn("get api key cache", "error", err)
		} else if hit {
			k = cached
		}
	}

	if k == nil {
		var err error
		k, err = s.repo.GetAPIKeyByHash(ctx, keyHash)
		if err != nil {
			return ctxkey.APIKeyAuth{}, err
		}
		if k == nil {
			return ctxkey.APIKeyAuth{}, errs.New(errs.CodeUnauthorized, "invalid api key", http.StatusUnauthorized)
		}
		if s.cache != nil && k.Status == APIKeyStatusActive {
			if err := s.cache.Set(ctx, keyHash, k, apiKeyCacheTTL); err != nil {
				slog.Warn("set api key cache", "key_id", k.ID, "error", err)
			}
		}
	}

	if k.Status != APIKeyStatusActive {
		return ctxkey.APIKeyAuth{}, errs.New(errs.CodeAPIKeyRevoked, "api key revoked", http.StatusUnauthorized)
	}

	return ctxkey.APIKeyAuth{
		KeyID:             k.ID,
		UserID:            k.UserID,
		BudgetLimitMicros: k.BudgetLimitMicros,
		RPMLimit:          k.RPMLimit,
	}, nil
}

// HashAPIKey 计算明文 API Key 的 SHA-256 十六进制哈希。
func HashAPIKey(rawKey string) string {
	sum := sha256.Sum256([]byte(rawKey))
	return hex.EncodeToString(sum[:])
}

func generateRawAPIKey() (string, error) {
	buf := make([]byte, apiKeyRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return apiKeyRawPrefix + hex.EncodeToString(buf), nil
}
