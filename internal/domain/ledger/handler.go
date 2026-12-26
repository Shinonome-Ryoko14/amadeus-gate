package ledger

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/response"
)

type ledgerService interface {
	GetWallet(ctx context.Context, userID uint64) (*Wallet, error)
	TopUp(ctx context.Context, userID uint64, amountMicros int64) (*TopUpResult, error)
	DeductDirect(ctx context.Context, in DirectDeductInput) (*DirectDeductResult, error)
	ListLedgerEntries(ctx context.Context, userID uint64, page, pageSize int) ([]*Entry, error)
}

// Handler 处理钱包查询、充值、账本流水与 V0 同步扣款接口。
type Handler struct {
	svc ledgerService
}

// NewHandler 构造 ledger.Handler。
func NewHandler(svc ledgerService) *Handler {
	return &Handler{svc: svc}
}

type topUpRequest struct {
	AmountMicros int64 `json:"amount_micros"`
}

type directDeductRequest struct {
	ModelKey         string `json:"model_key"`
	ReservationID    string `json:"reservation_id"`
	PromptTokens     uint32 `json:"prompt_tokens"`
	CompletionTokens uint32 `json:"completion_tokens"`
	CostMicros       int64  `json:"cost_micros"`
}

// GetWallet 处理 GET /api/v1/wallet（JWT 鉴权）。
func (h *Handler) GetWallet(c *gin.Context) {
	userID, ok := ctxkey.UserID(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}
	w, err := h.svc.GetWallet(c.Request.Context(), userID)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, w)
}

// TopUp 处理 POST /api/v1/wallet/topup（JWT 鉴权）。
func (h *Handler) TopUp(c *gin.Context) {
	userID, ok := ctxkey.UserID(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}
	var req topUpRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c.Writer, errs.New(errs.CodeLedgerInvalid, "invalid topup payload", http.StatusBadRequest))
		return
	}
	res, err := h.svc.TopUp(c.Request.Context(), userID, req.AmountMicros)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, res)
}

// ListLedgerEntries 处理 GET /api/v1/ledger/entries（JWT 鉴权）。
func (h *Handler) ListLedgerEntries(c *gin.Context) {
	userID, ok := ctxkey.UserID(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))

	items, err := h.svc.ListLedgerEntries(c.Request.Context(), userID, page, pageSize)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	if items == nil {
		items = []*Entry{}
	}
	response.OK(c.Writer, gin.H{"items": items})
}

// DirectDeduct 处理 POST /api/v1/quota/direct-deduct（API Key 鉴权，V0 同步直连 MySQL 基线）。
func (h *Handler) DirectDeduct(c *gin.Context) {
	keyAuth, ok := ctxkey.APIKey(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}
	var req directDeductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c.Writer, errs.New(errs.CodeLedgerInvalid, "invalid deduct payload", http.StatusBadRequest))
		return
	}
	traceID, _ := ctxkey.TraceID(c.Request.Context())
	res, err := h.svc.DeductDirect(c.Request.Context(), DirectDeductInput{
		UserID:           keyAuth.UserID,
		KeyID:            keyAuth.KeyID,
		ModelKey:         req.ModelKey,
		ReservationID:    req.ReservationID,
		PromptTokens:     req.PromptTokens,
		CompletionTokens: req.CompletionTokens,
		CostMicros:       req.CostMicros,
		TraceID:          traceID,
	})
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, res)
}
