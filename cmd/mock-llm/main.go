// Command mock-llm 提供零 API 费用的 OpenAI 兼容模拟上游服务，支持非流式、SSE 流式及故障/挂起注入。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultMockAddr      = ":8090"
	defaultMockLatencyMs = 30
)

type chatRequest struct {
	Model         string         `json:"model"`
	Messages      []chatMessage  `json:"messages"`
	MaxTokens     int            `json:"max_tokens"`
	Stream        bool           `json:"stream"`
	StreamOptions *streamOptions `json:"stream_options,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

func main() {
	addr := os.Getenv("MOCK_LLM_ADDR")
	if addr == "" {
		addr = defaultMockAddr
	}
	defaultLatency := defaultMockLatencyMs
	if raw := os.Getenv("MOCK_LLM_LATENCY_MS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
			defaultLatency = parsed
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","service":"amadeus-mock-llm"}`))
	})
	mux.HandleFunc("POST /v1/chat/completions", newCompletionsHandler(time.Duration(defaultLatency)*time.Millisecond))

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("amadeus mock-llm listening", "addr", addr, "latency_ms", defaultLatency)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		slog.Error("mock-llm error", "error", err)
		os.Exit(1)
	case sig := <-sigCh:
		slog.Info("shutting down mock-llm", "signal", sig.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func newCompletionsHandler(defaultLatency time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 故障注入 1：按请求头返回指定 HTTP 错误码（验证 Quota Release）。
		if rawFail := r.Header.Get("X-Mock-Fail"); rawFail != "" {
			if code, err := strconv.Atoi(rawFail); err == nil && code >= 400 && code < 600 {
				http.Error(w, fmt.Sprintf(`{"error":{"message":"mock injected failure %d"}}`, code), code)
				return
			}
		}

		// 故障注入 2：按请求头挂起指定毫秒数（验证客户端断流与 ZSET 租约超时回补）。
		if rawHang := r.Header.Get("X-Mock-Hang-Ms"); rawHang != "" {
			if hangMs, err := strconv.Atoi(rawHang); err == nil && hangMs > 0 {
				select {
				case <-time.After(time.Duration(hangMs) * time.Millisecond):
				case <-r.Context().Done():
					return
				}
			}
		}

		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":{"message":"invalid json"}}`, http.StatusBadRequest)
			return
		}
		if req.Model == "" {
			req.Model = "mock-gpt"
		}

		promptTokens := estimatePromptTokens(req.Messages)
		completionTokens := 32
		if rawTok := r.Header.Get("X-Mock-Completion-Tokens"); rawTok != "" {
			if parsed, err := strconv.Atoi(rawTok); err == nil && parsed > 0 {
				completionTokens = parsed
			}
		}
		if req.MaxTokens > 0 && completionTokens > req.MaxTokens {
			completionTokens = req.MaxTokens
		}

		if defaultLatency > 0 {
			select {
			case <-time.After(defaultLatency):
			case <-r.Context().Done():
				return
			}
		}

		if req.Stream {
			writeSSEStream(w, r, req, promptTokens, completionTokens)
			return
		}

		writeJSONCompletion(w, req.Model, promptTokens, completionTokens)
	}
}

func writeJSONCompletion(w http.ResponseWriter, modelName string, promptTokens, completionTokens int) {
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{
		"id":      fmt.Sprintf("chatcmpl-mock-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   modelName,
		"choices": []map[string]any{
			{
				"index": 0,
				"message": map[string]string{
					"role":    "assistant",
					"content": "El Psy Kongroo. AmadeusGate mock upstream responded deterministically.",
				},
				"finish_reason": "stop",
			},
		},
		"usage": map[string]int{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		},
	}
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		slog.Warn("encode mock json completion", "error", err)
	}
}

func writeSSEStream(w http.ResponseWriter, r *http.Request, req chatRequest, promptTokens, completionTokens int) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":{"message":"streaming unsupported"}}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	chunks := []string{"El ", "Psy ", "Kongroo. ", "Worldline ", "converged ", "at ", "0.000000%."}
	id := fmt.Sprintf("chatcmpl-mock-%d", time.Now().UnixNano())
	now := time.Now().Unix()

	for _, piece := range chunks {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
		payload := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": now,
			"model":   req.Model,
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]string{"content": piece},
				},
			},
		}
		writeSSEData(w, payload)
		flusher.Flush()
	}

	stopChunk := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": now,
		"model":   req.Model,
		"choices": []map[string]any{
			{
				"index":         0,
				"delta":         map[string]string{},
				"finish_reason": "stop",
			},
		},
	}
	writeSSEData(w, stopChunk)
	flusher.Flush()

	if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
		usageChunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": now,
			"model":   req.Model,
			"choices": []map[string]any{},
			"usage": map[string]int{
				"prompt_tokens":     promptTokens,
				"completion_tokens": completionTokens,
				"total_tokens":      promptTokens + completionTokens,
			},
		}
		writeSSEData(w, usageChunk)
		flusher.Flush()
	}

	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func writeSSEData(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
}

func estimatePromptTokens(msgs []chatMessage) int {
	chars := 0
	for _, m := range msgs {
		chars += len(strings.TrimSpace(m.Content))
	}
	if chars == 0 {
		return 16
	}
	tokens := chars/4 + 8
	return tokens
}
