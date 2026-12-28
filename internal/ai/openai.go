package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
)

// OpenAIConfig configures the OpenAI Responses + Embeddings + Transcribe adapter.
type OpenAIConfig struct {
	APIKey         string
	BaseURL        string
	TriageModel    string
	ReasonerModel  string
	EmbeddingModel string
	HTTPClient     *http.Client
}

// OpenAIProvider implements Provider and VisionProvider using github.com/openai/openai-go/v4/responses.
type OpenAIProvider struct {
	client         openai.Client
	triageModel    string
	reasonerModel  string
	embeddingModel string
}

var _ VisionProvider = (*OpenAIProvider)(nil)

// NewOpenAIProvider constructs an OpenAIProvider.
func NewOpenAIProvider(cfg OpenAIConfig) *OpenAIProvider {
	opts := []option.RequestOption{
		option.WithAPIKey(strings.TrimSpace(cfg.APIKey)),
	}
	if base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"); base != "" {
		opts = append(opts, option.WithBaseURL(base))
		if isLoopbackHTTPURL(base) {
			opts = append(opts, option.WithUnsafeAllowHTTP())
		}
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, option.WithHTTPClient(cfg.HTTPClient))
	}

	triageModel := strings.TrimSpace(cfg.TriageModel)
	if triageModel == "" {
		triageModel = "gpt-5.4-mini"
	}
	reasonerModel := strings.TrimSpace(cfg.ReasonerModel)
	if reasonerModel == "" {
		reasonerModel = "gpt-5.5"
	}
	embedModel := strings.TrimSpace(cfg.EmbeddingModel)
	if embedModel == "" {
		embedModel = "text-embedding-3-small"
	}

	return &OpenAIProvider{
		client:         openai.NewClient(opts...),
		triageModel:    triageModel,
		reasonerModel:  reasonerModel,
		embeddingModel: embedModel,
	}
}

func (o *OpenAIProvider) ID() string { return providerOpenAI }

func (o *OpenAIProvider) Triage(ctx context.Context, req TriageRequest) (TriageResult, error) {
	prompt := buildTriagePrompt(req)

	resp, err := o.client.Responses.New(ctx, responses.ResponseNewParams{
		Model:        o.triageModel,
		Store:        openai.Bool(false),
		Instructions: openai.String(triageSystemInstruction()),
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openai.String(prompt),
		},
	})
	if err != nil {
		return TriageResult{}, fmt.Errorf("openai triage response: %w", err)
	}
	return parseTriageJSON(resp.OutputText())
}

func (o *OpenAIProvider) Reason(ctx context.Context, req ReasonRequest) (ReasonResponse, error) {
	items := make(responses.ResponseInputParam, 0, len(req.Messages)*2)
	for _, msg := range req.Messages {
		switch msg.Role {
		case roleUser:
			items = append(items, responses.ResponseInputItemParamOfMessage(msg.Content, responses.EasyInputMessageRoleUser))
		case roleAssistant:
			if strings.TrimSpace(msg.Content) != "" {
				items = append(items, responses.ResponseInputItemParamOfMessage(msg.Content, responses.EasyInputMessageRoleAssistant))
			}
			for _, tc := range msg.ToolCalls {
				args := tc.Arguments
				if args == nil {
					args = map[string]any{}
				}
				argsJSON, err := json.Marshal(args)
				if err != nil {
					argsJSON = []byte("{}")
				}
				items = append(items, responses.ResponseInputItemParamOfFunctionCall(string(argsJSON), tc.ID, tc.Name))
			}
		case roleTool:
			for _, tr := range msg.ToolResults {
				item := responses.ResponseInputItemParamOfFunctionCallOutput(tr.Content)
				if item.OfFunctionCallOutput != nil {
					item.OfFunctionCallOutput.CallID = openai.String(tr.CallID)
				}
				items = append(items, item)
			}
		}
	}

	tools := make([]responses.ToolUnionParam, 0, len(req.Tools))
	for _, td := range req.Tools {
		tp := responses.ToolParamOfFunction(td.Name, td.Parameters, false)
		if tp.OfFunction != nil && td.Description != "" {
			tp.OfFunction.Description = openai.String(td.Description)
		}
		tools = append(tools, tp)
	}

	params := responses.ResponseNewParams{
		Model:        o.reasonerModel,
		Store:        openai.Bool(false),
		Instructions: openai.String(req.SystemInstruction),
		Input: responses.ResponseNewParamsInputUnion{
			OfInputItemList: items,
		},
		Tools: tools,
	}
	if req.MaxOutputTokens > 0 {
		params.MaxOutputTokens = openai.Int(int64(req.MaxOutputTokens))
	}

	resp, err := o.client.Responses.New(ctx, params)
	if err != nil {
		return ReasonResponse{}, fmt.Errorf("openai responses create: %w", err)
	}

	out := ReasonResponse{
		Text: strings.TrimSpace(resp.OutputText()),
	}
	for _, item := range resp.Output {
		if fc, ok := item.AsAny().(responses.ResponseFunctionToolCall); ok {
			var args map[string]any
			if strings.TrimSpace(fc.Arguments) != "" {
				_ = json.Unmarshal([]byte(fc.Arguments), &args)
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{
				ID:        fc.CallID,
				Name:      fc.Name,
				Arguments: args,
			})
		}
	}
	return out, nil
}

func (o *OpenAIProvider) Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("audio payload is empty")
	}
	ext := "mp3"
	lowMIME := strings.ToLower(mimeType)
	switch {
	case strings.Contains(lowMIME, "wav"):
		ext = "wav"
	case strings.Contains(lowMIME, "ogg"):
		ext = "ogg"
	case strings.Contains(lowMIME, "m4a"), strings.Contains(lowMIME, "mp4"):
		ext = "m4a"
	}
	fileReader := openai.File(bytes.NewReader(audio), "audio."+ext, mimeType)

	res, err := o.client.Audio.Transcriptions.New(ctx, openai.AudioTranscriptionNewParams{
		File:  fileReader,
		Model: openai.AudioModelGPTTranscribe,
	})
	if err != nil {
		return "", fmt.Errorf("openai transcribe: %w", err)
	}
	return strings.TrimSpace(res.Text), nil
}

// DescribeImage analyzes an image or Zalo sticker using the OpenAI Responses API multimodal input.
func (o *OpenAIProvider) DescribeImage(ctx context.Context, imageBytes []byte, mimeType string, prompt string) (string, error) {
	if len(imageBytes) == 0 {
		return "", errors.New("image payload is empty")
	}
	mt := normalizeVisionImageMIME(mimeType)
	b64 := base64.StdEncoding.EncodeToString(imageBytes)
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		cleanPrompt = imageVisionPrompt
	}

	content := responses.ResponseInputMessageContentListParam{
		responses.ResponseInputContentParamOfInputText(cleanPrompt),
		{
			OfInputImage: &responses.ResponseInputImageParam{
				Detail:   responses.ResponseInputImageDetailAuto,
				ImageURL: openai.String("data:" + mt + ";base64," + b64),
			},
		},
	}

	resp, err := o.client.Responses.New(ctx, responses.ResponseNewParams{
		Model:           o.reasonerModel,
		Store:           openai.Bool(false),
		MaxOutputTokens: openai.Int(512),
		Input: responses.ResponseNewParamsInputUnion{
			OfInputItemList: responses.ResponseInputParam{
				responses.ResponseInputItemParamOfMessage(content, responses.EasyInputMessageRoleUser),
			},
		},
	})
	if err != nil {
		return "", fmt.Errorf("openai describe image: %w", err)
	}
	return strings.TrimSpace(resp.OutputText()), nil
}

func (o *OpenAIProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	res, err := o.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model:      o.embeddingModel,
		Dimensions: openai.Int(VectorDims),
		Input: openai.EmbeddingNewParamsInputUnion{
			OfArrayOfStrings: texts,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("openai embeddings: %w", err)
	}
	if len(res.Data) != len(texts) {
		return nil, fmt.Errorf("openai embeddings returned %d vectors, want %d", len(res.Data), len(texts))
	}

	out := make([][]float32, len(res.Data))
	for i, item := range res.Data {
		f32, err := decodeOpenAIEmbedding(item.Embedding)
		if err != nil {
			return nil, fmt.Errorf("openai embeddings[%d]: %w", i, err)
		}
		normed, err := ValidateAndNormalizeVector(f32)
		if err != nil {
			return nil, err
		}
		out[i] = normed
	}
	return out, nil
}

func isLoopbackHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "http") || u.Opaque != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	ip, parseErr := netip.ParseAddr(host)
	return parseErr == nil && ip.Unmap().IsLoopback()
}

func decodeOpenAIEmbedding(u openai.EmbeddingEmbeddingUnion) ([]float32, error) {
	if floats := u.AsFloatArray(); len(floats) > 0 {
		f32 := make([]float32, len(floats))
		for j, v := range floats {
			f32[j] = float32(v)
		}
		return f32, nil
	}
	if b64 := strings.TrimSpace(u.AsString()); b64 != "" {
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("decode base64 embedding: %w", err)
		}
		if len(raw) == 0 || len(raw)%4 != 0 {
			return nil, fmt.Errorf("invalid base64 embedding byte length %d", len(raw))
		}
		f32 := make([]float32, len(raw)/4)
		for j := range f32 {
			f32[j] = math.Float32frombits(binary.LittleEndian.Uint32(raw[j*4 : j*4+4]))
		}
		return f32, nil
	}
	return nil, errors.New("embedding vector is empty")
}
