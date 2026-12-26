package catalog

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/response"
)

type catalogService interface {
	Create(ctx context.Context, in CreateModelInput) (*Model, error)
	GetByKey(ctx context.Context, modelKey string) (*Model, error)
	List(ctx context.Context, page, pageSize int) ([]*Model, int64, error)
}

// Handler 处理模型目录 HTTP 请求。
type Handler struct {
	svc catalogService
}

// NewHandler 构造 catalog.Handler。
func NewHandler(svc catalogService) *Handler {
	return &Handler{svc: svc}
}

type createModelRequest struct {
	ModelKey          string `json:"model_key"`
	Provider          string `json:"provider"`
	UpstreamBaseURL   string `json:"upstream_base_url"`
	UpstreamModel     string `json:"upstream_model"`
	UpstreamAPIKeyEnv string `json:"upstream_api_key_env"`
	InputMicrosPer1M  uint64 `json:"input_micros_per_1m"`
	OutputMicrosPer1M uint64 `json:"output_micros_per_1m"`
	DefaultMaxTokens  uint32 `json:"default_max_tokens"`
}

// Create 处理 POST /api/v1/models（JWT 鉴权）。
func (h *Handler) Create(c *gin.Context) {
	var req createModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c.Writer, errs.New(errs.CodeModelInvalid, "invalid model payload", http.StatusBadRequest))
		return
	}

	m, err := h.svc.Create(c.Request.Context(), CreateModelInput(req))
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, m)
}

// GetByKey 处理 GET /api/v1/models/:model_key。
func (h *Handler) GetByKey(c *gin.Context) {
	m, err := h.svc.GetByKey(c.Request.Context(), c.Param("model_key"))
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	response.OK(c.Writer, m)
}

// List 处理 GET /api/v1/models。
func (h *Handler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))

	items, total, err := h.svc.List(c.Request.Context(), page, pageSize)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	if items == nil {
		items = []*Model{}
	}
	response.OK(c.Writer, gin.H{"items": items, "total": total})
}

// ListOpenAI 处理 OpenAI 兼容的 GET /v1/models。
func (h *Handler) ListOpenAI(c *gin.Context) {
	items, _, err := h.svc.List(c.Request.Context(), 1, maxListLimit)
	if err != nil {
		response.Fail(c.Writer, err)
		return
	}
	data := make([]gin.H, 0, len(items))
	for _, m := range items {
		if m.Status != ModelStatusEnabled {
			continue
		}
		data = append(data, gin.H{
			"id":       m.ModelKey,
			"object":   "model",
			"created":  m.CreatedAt.Unix(),
			"owned_by": m.Provider,
		})
	}
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": data})
}
