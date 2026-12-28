package ai

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// AnthropicConfig configures the Anthropic Messages API adapter.
type AnthropicConfig struct {
	APIKey        string
	BaseURL       string
	TriageModel   string
	ReasonerModel string
	HTTPClient    *http.Client
}

// AnthropicProvider implements Provider and VisionProvider using github.com/anthropics/anthropic-sdk-go/v2.
type AnthropicProvider struct {
	client        anthropic.Client
	triageModel   string
	reasonerModel string
}

var _ VisionProvider = (*AnthropicProvider)(nil)

// NewAnthropicProvider constructs an AnthropicProvider.
func NewAnthropicProvider(cfg AnthropicConfig) *AnthropicProvider {
	opts := []option.RequestOption{
		option.WithAPIKey(strings.TrimSpace(cfg.APIKey)),
	}
	if base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"); base != "" {
		opts = append(opts, option.WithBaseURL(base))
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(cfg.HTTPClient))
	}

	triageModel := strings.TrimSpace(cfg.TriageModel)
	if triageModel == "" {
		triageModel = anthropic.ModelClaudeHaiku5_5
	}
	reasonerModel := strings.TrimSpace(cfg.ReasonerModel)
	if reasonerModel == "" {
		reasonerModel = anthropic.ModelClaudeSonnet5_6
	}

	return &AnthropicProvider{
		client:        anthropic.NewClient(opts...),
		triageModel:   triageModel,
		reasonerModel: reasonerModel,
	}
}

func (a *AnthropicProvider) ID() string { return providerAnthropic }

func (a *AnthropicProvider) Triage(ctx context.Context, req TriageRequest) (TriageResult, error) {
	prompt := buildTriagePrompt(req)

	msg, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     a.triageModel,
		MaxTokens: 512,
		System: []anthropic.TextBlockParam{
			{Text: triageSystemInstruction()},
		},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(prompt)),
		},
	})
	if err != nil {
		return TriageResult{}, fmt.Errorf("anthropic triage message: %w", err)
	}
	return parseTriageJSON(extractAnthropicText(msg))
}

func (a *AnthropicProvider) Reason(ctx context.Context, req ReasonRequest) (ReasonResponse, error) {
	msgs := make([]anthropic.MessageParam, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case roleUser:
			msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(m.Content)))
		case roleAssistant:
			blocks := make([]anthropic.ContentBlockParamUnion, 0, 1+len(m.ToolCalls))
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			for _, tc := range m.ToolCalls {
				args := tc.Arguments
				if args == nil {
					args = map[string]any{}
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, args, tc.Name))
			}
			if len(blocks) > 0 {
				msgs = append(msgs, anthropic.NewAssistantMessage(blocks...))
			}
		case roleTool:
			blocks := make([]anthropic.ContentBlockParamUnion, 0, len(m.ToolResults))
			for _, tr := range m.ToolResults {
				blocks = append(blocks, anthropic.NewToolResultBlock(tr.CallID, tr.Content, tr.IsError))
			}
			if len(blocks) > 0 {
				msgs = append(msgs, anthropic.NewUserMessage(blocks...))
			}
		}
	}

	tools := make([]anthropic.ToolUnionParam, 0, len(req.Tools))
	for _, td := range req.Tools {
		props, _ := td.Parameters["properties"]
		var required []string
		if reqRaw, ok := td.Parameters["required"].([]string); ok {
			required = reqRaw
		} else if reqAny, ok := td.Parameters["required"].([]any); ok {
			for _, item := range reqAny {
				if s, ok := item.(string); ok {
					required = append(required, s)
				}
			}
		}
		tp := anthropic.ToolParam{
			Name:        td.Name,
			Description: anthropic.String(td.Description),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: props,
				Required:   required,
			},
		}
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &tp})
	}

	maxTokens := int64(req.MaxOutputTokens)
	if maxTokens <= 0 {
		maxTokens = 2048
	}

	params := anthropic.MessageNewParams{
		Model:     a.reasonerModel,
		MaxTokens: maxTokens,
		Messages:  msgs,
		Tools:     tools,
	}
	if strings.TrimSpace(req.SystemInstruction) != "" {
		params.System = []anthropic.TextBlockParam{{Text: req.SystemInstruction}}
	}

	resp, err := a.client.Messages.New(ctx, params)
	if err != nil {
		return ReasonResponse{}, fmt.Errorf("anthropic messages create: %w", err)
	}

	out := ReasonResponse{
		Text: extractAnthropicText(resp),
	}
	for _, block := range resp.Content {
		if tu, ok := block.AsAny().(anthropic.ToolUseBlock); ok {
			var args map[string]any
			if len(tu.Input) > 0 {
				_ = json.Unmarshal(tu.Input, &args)
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        tu.ID,
				Name:      tu.Name,
				Arguments: args,
			})
		}
	}
	return out, nil
}

func (a *AnthropicProvider) Transcribe(context.Context, []byte, string) (string, error) {
	return "", fmt.Errorf("%w: anthropic does not support audio transcription", ErrUnsupportedOperation)
}

// DescribeImage analyzes an image or Zalo sticker via the Anthropic Messages API.
func (a *AnthropicProvider) DescribeImage(ctx context.Context, imageBytes []byte, mimeType string, prompt string) (string, error) {
	if len(imageBytes) == 0 {
		return "", errors.New("image payload is empty")
	}
	mt := normalizeVisionImageMIME(mimeType)
	b64 := base64.StdEncoding.EncodeToString(imageBytes)
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		cleanPrompt = imageVisionPrompt
	}

	msg, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     a.reasonerModel,
		MaxTokens: 512,
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(
				anthropic.NewImageBlockBase64(mt, b64),
				anthropic.NewTextBlock(cleanPrompt),
			),
		},
	})
	if err != nil {
		return "", fmt.Errorf("anthropic describe image: %w", err)
	}
	return extractAnthropicText(msg), nil
}

func (a *AnthropicProvider) Embed(context.Context, []string) ([][]float32, error) {
	return nil, fmt.Errorf("%w: anthropic does not support embeddings", ErrUnsupportedOperation)
}

func extractAnthropicText(msg *anthropic.Message) string {
	if msg == nil {
		return ""
	}
	var parts []string
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.TextBlock); ok && strings.TrimSpace(tb.Text) != "" {
			parts = append(parts, tb.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
