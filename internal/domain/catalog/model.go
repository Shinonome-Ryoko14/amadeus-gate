// Package catalog 实现上游大模型路由与微美元单价目录，含 Cache Aside、负缓存、singleflight 防击穿与 TTL 抖动防雪崩。
package catalog

import "time"

// 模型上下线状态枚举。
const (
	ModelStatusEnabled  int8 = 1
	ModelStatusDisabled int8 = 2
)

// MicrosPerMillion 表示百万 Token 换算基数，用于精确整数计费（向上取整防止极小调用归零）。
const MicrosPerMillion uint64 = 1_000_000

// Model 是上游大模型路由与计价配置实体。
type Model struct {
	ID                uint64    `json:"id"`
	ModelKey          string    `json:"model_key"`
	Provider          string    `json:"provider"`
	UpstreamBaseURL   string    `json:"upstream_base_url"`
	UpstreamModel     string    `json:"upstream_model"`
	UpstreamAPIKeyEnv string    `json:"upstream_api_key_env"`
	InputMicrosPer1M  uint64    `json:"input_micros_per_1m"`
	OutputMicrosPer1M uint64    `json:"output_micros_per_1m"`
	DefaultMaxTokens  uint32    `json:"default_max_tokens"`
	Status            int8      `json:"status"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// CalculateCostMicros 用纯整数向上取整计算输入/输出 Token 对应的微美元费用。
func (m *Model) CalculateCostMicros(promptTokens, completionTokens uint32) int64 {
	inCost := ceilDiv(uint64(promptTokens)*m.InputMicrosPer1M, MicrosPerMillion)
	outCost := ceilDiv(uint64(completionTokens)*m.OutputMicrosPer1M, MicrosPerMillion)
	return int64(inCost + outCost)
}

// MaxOutputTokensForBudget 在严格不超支模式下，按剩余可用预算反推允许生成的最大输出 Token 数。
func (m *Model) MaxOutputTokensForBudget(availMicros int64, promptTokens uint32) uint32 {
	if availMicros <= 0 {
		return 0
	}
	promptCost := ceilDiv(uint64(promptTokens)*m.InputMicrosPer1M, MicrosPerMillion)
	if uint64(availMicros) <= promptCost {
		return 0
	}
	remain := uint64(availMicros) - promptCost
	if m.OutputMicrosPer1M == 0 {
		return m.DefaultMaxTokens
	}
	// 向下取整保证实际生成费用严格 <= remain，实现 0 超刷。
	tokens := (remain * MicrosPerMillion) / m.OutputMicrosPer1M
	if tokens > uint64(m.DefaultMaxTokens) {
		return m.DefaultMaxTokens
	}
	return uint32(tokens)
}

func ceilDiv(numerator, denominator uint64) uint64 {
	if numerator == 0 {
		return 0
	}
	return (numerator + denominator - 1) / denominator
}
