// Package auth 实现租户账号（注册/登录 JWT）与单 Agent 硬预算 API Key 管理。
package auth

import "time"

// API Key 状态枚举。
const (
	APIKeyStatusActive  int8 = 1
	APIKeyStatusRevoked int8 = 2
)

// User 是租户账号实体，PasswordHash 不参与 JSON 序列化。
type User struct {
	ID           uint64    `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// APIKey 是单 Agent 硬预算凭证实体，库中仅存 SHA-256 哈希，不存明文。
type APIKey struct {
	ID                uint64    `json:"id"`
	UserID            uint64    `json:"user_id"`
	Name              string    `json:"name"`
	KeyPrefix         string    `json:"key_prefix"`
	KeyHash           string    `json:"-"`
	BudgetLimitMicros int64     `json:"budget_limit_micros"`
	SpentMicros       int64     `json:"spent_micros"`
	RPMLimit          uint32    `json:"rpm_limit"`
	Status            int8      `json:"status"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// CreateAPIKeyResult 在创建 API Key 时一次性返回明文密钥，后续不再明文展示。
type CreateAPIKeyResult struct {
	Key          *APIKey `json:"key"`
	PlaintextKey string  `json:"plaintext_key"`
}
