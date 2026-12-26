// Package ledger 实现 MySQL 单一事实源钱包余额、双分录不可变账本与 V0/V2 扣款结算事务。
package ledger

import "time"

// UsageEvent 状态枚举。
const (
	UsageStatusSettled  int8 = 1
	UsageStatusReleased int8 = 2
	UsageStatusExpired  int8 = 3
)

// LedgerEntry 账本流水类型枚举。
const (
	EntryTypeTopUp       int8 = 1
	EntryTypeUsageSettle int8 = 2
	EntryTypeAdjust      int8 = 3
)

// Wallet 是租户账户总余额实体（单一事实源，单位：微美元）。
type Wallet struct {
	UserID           uint64    `json:"user_id"`
	BalanceMicros    int64     `json:"balance_micros"`
	TotalTopUpMicros int64     `json:"total_topup_micros"`
	TotalSpentMicros int64     `json:"total_spent_micros"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// UsageEvent 是用量结算幂等记录实体，reservation_id 全局唯一。
type UsageEvent struct {
	ID               uint64    `json:"id"`
	EventID          string    `json:"event_id"`
	ReservationID    string    `json:"reservation_id"`
	UserID           uint64    `json:"user_id"`
	KeyID            uint64    `json:"key_id"`
	ModelKey         string    `json:"model_key"`
	PromptTokens     uint32    `json:"prompt_tokens"`
	CompletionTokens uint32    `json:"completion_tokens"`
	FreezeMicros     int64     `json:"freeze_micros"`
	ActualMicros     int64     `json:"actual_micros"`
	Status           int8      `json:"status"`
	TraceID          string    `json:"trace_id"`
	CreatedAt        time.Time `json:"created_at"`
}

// Entry 是不可变双分录资金流水实体。
type Entry struct {
	ID                 uint64    `json:"id"`
	EntryNo            string    `json:"entry_no"`
	UserID             uint64    `json:"user_id"`
	KeyID              uint64    `json:"key_id"`
	ReservationID      string    `json:"reservation_id,omitempty"`
	EntryType          int8      `json:"entry_type"`
	DeltaMicros        int64     `json:"delta_micros"`
	BalanceAfterMicros int64     `json:"balance_after_micros"`
	OverageMicros      int64     `json:"overage_micros"`
	CreatedAt          time.Time `json:"created_at"`
}

// TopUpResult 是钱包充值事务成功后的返回结果。
type TopUpResult struct {
	EntryNo            string `json:"entry_no"`
	UserID             uint64 `json:"user_id"`
	AmountMicros       int64  `json:"amount_micros"`
	BalanceAfterMicros int64  `json:"balance_after_micros"`
}

// DirectDeductInput 是 V0 同步直连 MySQL 扣款建账的业务入参。
type DirectDeductInput struct {
	UserID           uint64
	KeyID            uint64
	ModelKey         string
	ReservationID    string
	PromptTokens     uint32
	CompletionTokens uint32
	CostMicros       int64
	TraceID          string
}

// DirectDeductResult 是 V0 同步直连扣款成功后的结果快照。
type DirectDeductResult struct {
	EventID            string `json:"event_id"`
	ReservationID      string `json:"reservation_id"`
	EntryNo            string `json:"entry_no"`
	CostMicros         int64  `json:"cost_micros"`
	BalanceAfterMicros int64  `json:"balance_after_micros"`
}

// SettleEventInput 是 M3 Kafka 异步消费者落账事务的入参契约。
type SettleEventInput struct {
	EventID          string
	ReservationID    string
	UserID           uint64
	KeyID            uint64
	ModelKey         string
	PromptTokens     uint32
	CompletionTokens uint32
	FreezeMicros     int64
	ActualMicros     int64
	Status           int8
	TraceID          string
}
