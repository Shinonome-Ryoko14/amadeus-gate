package auth

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/ctxkey"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/response"
)

type authService interface {
	Register(ctx context.Context, username, password string) (uint64, error)
	Login(ctx context.Context, username, password string) (string, error)
	CreateAPIKey(ctx context.Context, in CreateAPIKeyInput) (*CreateAPIKeyResult, error)
	ListAPIKeys(ctx context.Context, userID uint64) ([]*APIKey, error)
	RevokeAPIKey(ctx context.Context, userID, keyID uint64) error
}

// Handler 处理注册、登录与 API Key 管理 HTTP 请求。
type Handler struct {
	svc authService
}

// NewHandler 构造 auth.Handler。
func NewHandler(svc authService) *Handler {
	return &Handler{svc: svc}
}

type credentialsRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type createKeyRequest struct {
	Name              string `json:"name"`
	BudgetLimitMicros int64  `json:"budget_limit_micros"`
	RPMLimit          uint32 `json:"rpm_limit"`
}

// Register 处理 POST /api/v1/auth/register。
func (h *Handler) Register(c *gin.Context) {
	var req credentialsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c.Writer, errs.New(errs.CodeInvalidParam, "invalid param", http.StatusBadRequest))
		return
	}

	id, err := h.svc.Register(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, gin.H{"id": id})
}

// Login 处理 POST /api/v1/auth/login。
func (h *Handler) Login(c *gin.Context) {
	var req credentialsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c.Writer, errs.New(errs.CodeInvalidParam, "invalid param", http.StatusBadRequest))
		return
	}

	token, err := h.svc.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, gin.H{"token": token})
}

// CreateAPIKey 处理 POST /api/v1/keys（JWT 鉴权）。
func (h *Handler) CreateAPIKey(c *gin.Context) {
	userID, ok := ctxkey.UserID(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}

	var req createKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c.Writer, errs.New(errs.CodeAPIKeyInvalid, "invalid api key payload", http.StatusBadRequest))
		return
	}

	res, err := h.svc.CreateAPIKey(c.Request.Context(), CreateAPIKeyInput{
		UserID:            userID,
		Name:              req.Name,
		BudgetLimitMicros: req.BudgetLimitMicros,
		RPMLimit:          req.RPMLimit,
	})
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, res)
}

// ListAPIKeys 处理 GET /api/v1/keys（JWT 鉴权）。
func (h *Handler) ListAPIKeys(c *gin.Context) {
	userID, ok := ctxkey.UserID(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}

	keys, err := h.svc.ListAPIKeys(c.Request.Context(), userID)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	if keys == nil {
		keys = []*APIKey{}
	}
	response.OK(c.Writer, gin.H{"items": keys})
}

// RevokeAPIKey 处理 DELETE /api/v1/keys/:id（JWT 鉴权）。
func (h *Handler) RevokeAPIKey(c *gin.Context) {
	userID, ok := ctxkey.UserID(c.Request.Context())
	if !ok {
		response.Fail(c.Writer, errs.New(errs.CodeUnauthorized, "unauthorized", http.StatusUnauthorized))
		return
	}

	keyID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || keyID == 0 {
		response.Fail(c.Writer, errs.New(errs.CodeAPIKeyInvalid, "invalid api key id", http.StatusBadRequest))
		return
	}

	if err := h.svc.RevokeAPIKey(c.Request.Context(), userID, keyID); err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, gin.H{"revoked": true})
}
