package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultOllamaBaseURL = "http://127.0.0.1:11434"
	maxOllamaBodyBytes   = 8 << 20
)

// OllamaConfig configures the local OpenAI-compatible Ollama adapter.
type OllamaConfig struct {
	BaseURL        string
	TriageModel    string
	ReasonerModel  string
	EmbeddingModel string
	HTTPClient     *http.Client
}

// OllamaProvider implements Provider and VisionProvider against a local OpenAI-compatible Ollama endpoint.
type OllamaProvider struct {
	baseURL        string
	triageModel    string
	reasonerModel  string
	embeddingModel string
	client         *http.Client
}

var _ VisionProvider = (*OllamaProvider)(nil)

// NewOllamaProvider constructs an OllamaProvider.
func NewOllamaProvider(cfg OllamaConfig) *OllamaProvider {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = defaultOllamaBaseURL
	}
	triage := strings.TrimSpace(cfg.TriageModel)
	if triage == "" {
		triage = "qwen3:8b"
	}
	reasoner := strings.TrimSpace(cfg.ReasonerModel)
	if reasoner == "" {
		reasoner = "qwen3:14b"
	}
	embed := strings.TrimSpace(cfg.EmbeddingModel)
	if embed == "" {
		embed = "nomic-embed-text"
	}
	cli := cfg.HTTPClient
	if cli == nil {
		cli = &http.Client{Timeout: 90 * time.Second}
	}
	return &OllamaProvider{
		baseURL:        base,
		triageModel:    triage,
		reasonerModel:  reasoner,
		embeddingModel: embed,
		client:         cli,
	}
}

func (o *OllamaProvider) ID() string { return providerOllama }

func (o *OllamaProvider) Triage(ctx context.Context, req TriageRequest) (TriageResult, error) {
	prompt := buildTriagePrompt(req)

	res, err := o.chatCompletion(ctx, o.triageModel, triageSystemInstruction(), []ChatMessage{
		{Role: roleUser, Content: prompt},
	}, nil, 0)
	if err != nil {
		return TriageResult{}, err
	}
	return parseTriageJSON(res.Text)
}

func (o *OllamaProvider) Reason(ctx context.Context, req ReasonRequest) (ReasonResponse, error) {
	return o.chatCompletion(ctx, o.reasonerModel, req.SystemInstruction, req.Messages, req.Tools, req.MaxOutputTokens)
}

func (o *OllamaProvider) Transcribe(context.Context, []byte, string) (string, error) {
	return "", fmt.Errorf("%w: ollama does not support audio transcription", ErrUnsupportedOperation)
}

// DescribeImage analyzes an image or Zalo sticker using Ollama's multimodal OpenAI-compatible chat completions endpoint.
func (o *OllamaProvider) DescribeImage(ctx context.Context, imageBytes []byte, mimeType string, prompt string) (string, error) {
	if len(imageBytes) == 0 {
		return "", errors.New("image payload is empty")
	}
	mt := normalizeVisionImageMIME(mimeType)
	b64 := base64.StdEncoding.EncodeToString(imageBytes)
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		cleanPrompt = imageVisionPrompt
	}

	payload := map[string]any{
		keyModel: o.reasonerModel,
		"stream": false,
		"messages": []map[string]any{
			{
				wireKeyRole: roleUser,
				wireKeyContent: []map[string]any{
					{wireKeyType: keyText, keyText: cleanPrompt},
					{wireKeyType: "image_url", "image_url": map[string]any{"url": "data:" + mt + ";base64," + b64}},
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama vision request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaBodyBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ollama vision HTTP %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("decode ollama vision response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}

func (o *OllamaProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	payload := map[string]any{
		keyModel: o.embeddingModel,
		"input":  texts,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/v1/embeddings", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama embeddings request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaBodyBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ollama embeddings HTTP %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode ollama embeddings: %w", err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("ollama embeddings returned %d vectors, want %d", len(parsed.Data), len(texts))
	}

	out := make([][]float32, len(parsed.Data))
	for i, item := range parsed.Data {
		normed, err := NormalizeOrProjectVector(item.Embedding)
		if err != nil {
			return nil, err
		}
		out[i] = normed
	}
	return out, nil
}

const (
	wireKeyRole        = "role"
	wireKeyContent     = "content"
	wireKeyFunction    = "function"
	wireKeyDescription = "description"
)

func (o *OllamaProvider) chatCompletion(ctx context.Context, model, system string, messages []ChatMessage, tools []ToolDefinition, maxOutputTokens int) (ReasonResponse, error) {
	wireMsgs := make([]map[string]any, 0, len(messages)+1)
	if strings.TrimSpace(system) != "" {
		wireMsgs = append(wireMsgs, map[string]any{
			wireKeyRole:    "system",
			wireKeyContent: system,
		})
	}
	for _, m := range messages {
		switch m.Role {
		case roleUser:
			wireMsgs = append(wireMsgs, map[string]any{wireKeyRole: roleUser, wireKeyContent: m.Content})
		case roleAssistant:
			entry := map[string]any{wireKeyRole: roleAssistant}
			if m.Content != "" {
				entry[wireKeyContent] = m.Content
			}
			if len(m.ToolCalls) > 0 {
				tcs := make([]map[string]any, len(m.ToolCalls))
				for i, tc := range m.ToolCalls {
					args := tc.Arguments
					if args == nil {
						args = map[string]any{}
					}
					argBytes, err := json.Marshal(args)
					if err != nil {
						argBytes = []byte("{}")
					}
					tcs[i] = map[string]any{
						"id":        tc.ID,
						wireKeyType: wireKeyFunction,
						wireKeyFunction: map[string]any{
							keyName:     tc.Name,
							"arguments": string(argBytes),
						},
					}
				}
				entry["tool_calls"] = tcs
			}
			wireMsgs = append(wireMsgs, entry)
		case roleTool:
			for _, tr := range m.ToolResults {
				wireMsgs = append(wireMsgs, map[string]any{
					wireKeyRole:    roleTool,
					"tool_call_id": tr.CallID,
					wireKeyContent: tr.Content,
				})
			}
		}
	}

	payload := map[string]any{
		keyModel:   model,
		"messages": wireMsgs,
		"stream":   false,
	}
	if maxOutputTokens > 0 {
		payload["max_tokens"] = maxOutputTokens
	}
	if len(tools) > 0 {
		wireTools := make([]map[string]any, len(tools))
		for i, td := range tools {
			wireTools[i] = map[string]any{
				wireKeyType: wireKeyFunction,
				wireKeyFunction: map[string]any{
					keyName:            td.Name,
					wireKeyDescription: td.Description,
					"parameters":       td.Parameters,
				},
			}
		}
		payload["tools"] = wireTools
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return ReasonResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return ReasonResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.client.Do(req)
	if err != nil {
		return ReasonResponse{}, fmt.Errorf("ollama chat request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaBodyBytes))
	if err != nil {
		return ReasonResponse{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ReasonResponse{}, fmt.Errorf("ollama HTTP %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ReasonResponse{}, fmt.Errorf("decode ollama response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return ReasonResponse{}, nil
	}

	msg := parsed.Choices[0].Message
	out := ReasonResponse{
		Text: strings.TrimSpace(msg.Content),
	}
	for _, tc := range msg.ToolCalls {
		var args map[string]any
		if strings.TrimSpace(tc.Function.Arguments) != "" {
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: args,
		})
	}
	return out, nil
}
