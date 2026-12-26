package catalog

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
)

const (
	defaultListLimit = 20
	maxListLimit     = 100
	defaultMaxTokens = 2048
)

var modelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{2,64}$`)

// CreateModelInput 定义注册上游模型路由与计价规则的业务参数。
type CreateModelInput struct {
	ModelKey          string
	Provider          string
	UpstreamBaseURL   string
	UpstreamModel     string
	UpstreamAPIKeyEnv string
	InputMicrosPer1M  uint64
	OutputMicrosPer1M uint64
	DefaultMaxTokens  uint32
}

// Service 提供模型目录管理与查询业务。
type Service struct {
	repo Repository
}

// NewService 构造 catalog.Service。
func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// Create 校验模型参数并持久化。
func (s *Service) Create(ctx context.Context, in CreateModelInput) (*Model, error) {
	modelKey := strings.TrimSpace(in.ModelKey)
	provider := strings.TrimSpace(in.Provider)
	baseURL := strings.TrimRight(strings.TrimSpace(in.UpstreamBaseURL), "/")
	upstreamModel := strings.TrimSpace(in.UpstreamModel)

	if !modelKeyPattern.MatchString(modelKey) {
		return nil, errs.New(errs.CodeModelInvalid, "invalid model_key", http.StatusBadRequest)
	}
	if provider == "" || len(provider) > 32 {
		return nil, errs.New(errs.CodeModelInvalid, "invalid provider", http.StatusBadRequest)
	}
	parsed, err := url.ParseRequestURI(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errs.New(errs.CodeModelInvalid, "invalid upstream_base_url", http.StatusBadRequest)
	}
	if upstreamModel == "" || len(upstreamModel) > 64 {
		return nil, errs.New(errs.CodeModelInvalid, "invalid upstream_model", http.StatusBadRequest)
	}

	maxTokens := in.DefaultMaxTokens
	if maxTokens == 0 {
		maxTokens = defaultMaxTokens
	}

	m := &Model{
		ModelKey:          modelKey,
		Provider:          provider,
		UpstreamBaseURL:   baseURL,
		UpstreamModel:     upstreamModel,
		UpstreamAPIKeyEnv: strings.TrimSpace(in.UpstreamAPIKeyEnv),
		InputMicrosPer1M:  in.InputMicrosPer1M,
		OutputMicrosPer1M: in.OutputMicrosPer1M,
		DefaultMaxTokens:  maxTokens,
		Status:            ModelStatusEnabled,
	}
	id, err := s.repo.Create(ctx, m)
	if err != nil {
		return nil, err
	}
	m.ID = id
	return m, nil
}

// GetByKey 按 model_key 获取模型；不存在返回 CodeModelNotFound。
func (s *Service) GetByKey(ctx context.Context, modelKey string) (*Model, error) {
	key := strings.TrimSpace(modelKey)
	if key == "" {
		return nil, errs.New(errs.CodeModelInvalid, "model_key is required", http.StatusBadRequest)
	}
	m, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errs.New(errs.CodeModelNotFound, "model not found", http.StatusNotFound)
	}
	return m, nil
}

// List 分页查询模型列表与总数。
func (s *Service) List(ctx context.Context, page, pageSize int) ([]*Model, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultListLimit
	}
	if pageSize > maxListLimit {
		pageSize = maxListLimit
	}
	offset := (page - 1) * pageSize

	items, err := s.repo.List(ctx, pageSize, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.repo.Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
