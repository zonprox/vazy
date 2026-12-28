package ai

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/shared"
)

func normalizeOpenAICompatBaseURL(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	for _, suffix := range []string{"/chat/completions", "/completions", "/embeddings", "/models"} {
		if strings.HasSuffix(strings.ToLower(base), suffix) {
			base = strings.TrimRight(base[:len(base)-len(suffix)], "/")
		}
	}
	return base
}

func isUnsupportedMaxCompletionTokensError(err error) bool {
	apiErr, ok := errors.AsType[*openai.Error](err)
	if !ok || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	msg := strings.ToLower(extractProviderErrorDetail(err))
	return strings.Contains(msg, "max_completion_tokens")
}

func isUnsupportedToolsError(err error) bool {
	apiErr, ok := errors.AsType[*openai.Error](err)
	if !ok || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	msg := strings.ToLower(extractProviderErrorDetail(err))
	return strings.Contains(msg, "does not support tools") ||
		strings.Contains(msg, "tool use is not supported") ||
		strings.Contains(msg, "function calling is not supported") ||
		strings.Contains(msg, "tools is not supported") ||
		strings.Contains(msg, "tools are not supported") ||
		strings.Contains(msg, "tool_choice") ||
		(strings.Contains(msg, "tool") && strings.Contains(msg, "not supported"))
}

// OpenAICompatibleConfig configures a custom OpenAI-compatible Chat Completions / Embeddings endpoint.
type OpenAICompatibleConfig struct {
	ID             string
	APIKey         string
	BaseURL        string
	TriageModel    string
	ReasonerModel  string
	EmbeddingModel string
	HTTPClient     *http.Client
}

// OpenAICompatibleProvider implements Provider against any OpenAI-compatible HTTP endpoint
// (e.g., OpenRouter, DeepSeek, Groq, Together, LiteLLM, vLLM, LM Studio, or custom gateways).
type OpenAICompatibleProvider struct {
	id             string
	apiKey         string
	client         openai.Client
	triageModel    string
	reasonerModel  string
	embeddingModel string
}

var _ VisionProvider = (*OpenAICompatibleProvider)(nil)

// NewOpenAICompatibleProvider constructs an OpenAICompatibleProvider.
// It always sets WithAPIKey explicitly (even if empty) so ambient OPENAI_API_KEY env vars
// are never leaked to custom third-party or local endpoints.
func NewOpenAICompatibleProvider(cfg OpenAICompatibleConfig) *OpenAICompatibleProvider {
	apiKey := strings.TrimSpace(cfg.APIKey)
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
	}
	if base := normalizeOpenAICompatBaseURL(cfg.BaseURL); base != "" {
		opts = append(opts, option.WithBaseURL(base))
		if isLoopbackHTTPURL(base) {
			opts = append(opts, option.WithUnsafeAllowHTTP())
		}
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(cfg.HTTPClient))
	}

	id := strings.TrimSpace(cfg.ID)
	if id == "" {
		id = providerOpenAICompatible
	}

	return &OpenAICompatibleProvider{
		id:             id,
		apiKey:         apiKey,
		client:         openai.NewClient(opts...),
		triageModel:    strings.TrimSpace(cfg.TriageModel),
		reasonerModel:  strings.TrimSpace(cfg.ReasonerModel),
		embeddingModel: strings.TrimSpace(cfg.EmbeddingModel),
	}
}

func (p *OpenAICompatibleProvider) ID() string { return p.id }

func (p *OpenAICompatibleProvider) Triage(ctx context.Context, req TriageRequest) (TriageResult, error) {
	prompt := buildTriagePrompt(req)

	res, err := p.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model: p.triageModel,
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(triageSystemInstruction()),
			openai.UserMessage(prompt),
		},
	})
	if err != nil {
		return TriageResult{}, fmt.Errorf("openai-compatible triage completion: %s", SanitizeProviderError(err, p.apiKey))
	}
	if len(res.Choices) == 0 {
		return TriageResult{}, fmt.Errorf("openai-compatible triage returned no choices")
	}
	return parseTriageJSON(res.Choices[0].Message.Content)
}

func (p *OpenAICompatibleProvider) Reason(ctx context.Context, req ReasonRequest) (ReasonResponse, error) {
	msgs := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.SystemInstruction) != "" {
		msgs = append(msgs, openai.SystemMessage(req.SystemInstruction))
	}
	for _, msg := range req.Messages {
		switch msg.Role {
		case roleUser:
			msgs = append(msgs, openai.UserMessage(msg.Content))
		case roleAssistant:
			assistant := openai.ChatCompletionAssistantMessageParam{}
			if strings.TrimSpace(msg.Content) != "" {
				assistant.Content.OfString = openai.String(msg.Content)
			}
			if len(msg.ToolCalls) > 0 {
				tcs := make([]openai.ChatCompletionMessageToolCallUnionParam, len(msg.ToolCalls))
				for i, tc := range msg.ToolCalls {
					args := tc.Arguments
					if args == nil {
						args = map[string]any{}
					}
					argsJSON, _ := json.Marshal(args)
					tcs[i] = openai.ChatCompletionMessageToolCallUnionParam{
						OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
							ID: tc.ID,
							Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
								Name:      tc.Name,
								Arguments: string(argsJSON),
							},
						},
					}
				}
				assistant.ToolCalls = tcs
			}
			msgs = append(msgs, openai.ChatCompletionMessageParamUnion{OfAssistant: &assistant})
		case roleTool:
			for _, tr := range msg.ToolResults {
				msgs = append(msgs, openai.ToolMessage(tr.Content, tr.CallID))
			}
		}
	}

	params := openai.ChatCompletionNewParams{
		Model:    p.reasonerModel,
		Messages: msgs,
	}
	if req.MaxOutputTokens > 0 {
		params.MaxCompletionTokens = openai.Int(int64(req.MaxOutputTokens))
	}
	if len(req.Tools) > 0 {
		tools := make([]openai.ChatCompletionToolUnionParam, len(req.Tools))
		for i, td := range req.Tools {
			fn := shared.FunctionDefinitionParam{
				Name:       td.Name,
				Parameters: shared.FunctionParameters(td.Parameters),
			}
			if td.Description != "" {
				fn.Description = openai.String(td.Description)
			}
			tools[i] = openai.ChatCompletionFunctionTool(fn)
		}
		params.Tools = tools
	}

	resp, err := p.client.Chat.Completions.New(ctx, params)
	if err != nil && req.MaxOutputTokens > 0 && isUnsupportedMaxCompletionTokensError(err) {
		params.MaxCompletionTokens = openai.ChatCompletionNewParams{}.MaxCompletionTokens
		resp, err = p.client.Chat.Completions.New(ctx, params, option.WithJSONSet("max_tokens", req.MaxOutputTokens))
	}
	if err != nil && len(params.Tools) > 0 && isUnsupportedToolsError(err) {
		params.Tools = nil
		if req.MaxOutputTokens > 0 && !params.MaxCompletionTokens.Valid() {
			resp, err = p.client.Chat.Completions.New(ctx, params, option.WithJSONSet("max_tokens", req.MaxOutputTokens))
		} else {
			resp, err = p.client.Chat.Completions.New(ctx, params)
		}
	}
	if err != nil {
		return ReasonResponse{}, fmt.Errorf("openai-compatible chat completion: %s", SanitizeProviderError(err, p.apiKey))
	}
	if len(resp.Choices) == 0 {
		return ReasonResponse{}, nil
	}

	choice := resp.Choices[0].Message
	out := ReasonResponse{
		Text: strings.TrimSpace(choice.Content),
	}
	for _, tc := range choice.ToolCalls {
		fn := tc.AsFunction()
		if fn.Function.Name == "" {
			continue
		}
		var args map[string]any
		if strings.TrimSpace(fn.Function.Arguments) != "" {
			_ = json.Unmarshal([]byte(fn.Function.Arguments), &args)
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{
			ID:        fn.ID,
			Name:      fn.Function.Name,
			Arguments: args,
		})
	}
	return out, nil
}

func (p *OpenAICompatibleProvider) Transcribe(context.Context, []byte, string) (string, error) {
	return "", fmt.Errorf("%w: openai-compatible provider does not support audio transcription", ErrUnsupportedOperation)
}

// DescribeImage analyzes an image or Zalo sticker via OpenAI-compatible multimodal chat completions.
func (p *OpenAICompatibleProvider) DescribeImage(ctx context.Context, imageBytes []byte, mimeType string, prompt string) (string, error) {
	if len(imageBytes) == 0 {
		return "", errors.New("image payload is empty")
	}
	mt := normalizeVisionImageMIME(mimeType)
	b64 := base64.StdEncoding.EncodeToString(imageBytes)
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		cleanPrompt = imageVisionPrompt
	}

	params := openai.ChatCompletionNewParams{
		Model:               p.reasonerModel,
		MaxCompletionTokens: openai.Int(512),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage([]openai.ChatCompletionContentPartUnionParam{
				openai.TextContentPart(cleanPrompt),
				openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{
					URL: "data:" + mt + ";base64," + b64,
				}),
			}),
		},
	}

	resp, err := p.client.Chat.Completions.New(ctx, params)
	if err != nil && isUnsupportedMaxCompletionTokensError(err) {
		params.MaxCompletionTokens = openai.ChatCompletionNewParams{}.MaxCompletionTokens
		resp, err = p.client.Chat.Completions.New(ctx, params, option.WithJSONSet("max_tokens", 512))
	}
	if err != nil {
		return "", fmt.Errorf("openai-compatible describe image: %s", SanitizeProviderError(err, p.apiKey))
	}
	if len(resp.Choices) == 0 {
		return "", nil
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), nil
}

func (p *OpenAICompatibleProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if p.embeddingModel == "" {
		return nil, fmt.Errorf("%w: embedding model is not configured for %s", ErrUnsupportedOperation, p.id)
	}
	if len(texts) == 0 {
		return nil, nil
	}
	res, err := p.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model: p.embeddingModel,
		Input: openai.EmbeddingNewParamsInputUnion{
			OfArrayOfStrings: texts,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("openai-compatible embeddings: %s", SanitizeProviderError(err, p.apiKey))
	}
	if len(res.Data) != len(texts) {
		return nil, fmt.Errorf("openai-compatible embeddings returned %d vectors, want %d", len(res.Data), len(texts))
	}

	out := make([][]float32, len(res.Data))
	for i, item := range res.Data {
		f32, err := decodeOpenAIEmbedding(item.Embedding)
		if err != nil {
			return nil, fmt.Errorf("openai-compatible embeddings[%d]: %w", i, err)
		}
		normed, err := NormalizeOrProjectVector(f32)
		if err != nil {
			return nil, err
		}
		out[i] = normed
	}
	return out, nil
}
