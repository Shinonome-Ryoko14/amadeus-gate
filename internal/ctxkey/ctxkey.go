// Package ctxkey 定义 context 中跨层传递的关键键（trace_id、user_id、api_key）。
package ctxkey

import "context"

type key int

const (
	traceIDKey key = iota
	userIDKey
	apiKeyAuthKey
)

// APIKeyAuth 是经网关 API Key 中间件鉴权后注入上下文的凭证快照。
type APIKeyAuth struct {
	KeyID             uint64
	UserID            uint64
	BudgetLimitMicros int64
	RPMLimit          uint32
}

// WithTraceID 把 trace_id 注入 ctx，供跨层日志与下游调用透传。
func WithTraceID(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, traceIDKey, traceID)
}

// TraceID 读取 ctx 中的 trace_id。
func TraceID(ctx context.Context) (string, bool) {
	traceID, ok := ctx.Value(traceIDKey).(string)
	return traceID, ok
}

// WithUserID 把已鉴权的用户 ID 注入 ctx，供 service 层使用。
func WithUserID(ctx context.Context, userID uint64) context.Context {
	return context.WithValue(ctx, userIDKey, userID)
}

// UserID 读取 ctx 中已鉴权的用户 ID。
func UserID(ctx context.Context) (uint64, bool) {
	userID, ok := ctx.Value(userIDKey).(uint64)
	return userID, ok
}

// WithAPIKeyAuth 把已鉴权的 API Key 快照注入 ctx。
func WithAPIKeyAuth(ctx context.Context, auth APIKeyAuth) context.Context {
	return context.WithValue(ctx, apiKeyAuthKey, auth)
}

// APIKey 读取 ctx 中已鉴权的 API Key 快照。
func APIKey(ctx context.Context) (APIKeyAuth, bool) {
	auth, ok := ctx.Value(apiKeyAuthKey).(APIKeyAuth)
	return auth, ok
}
