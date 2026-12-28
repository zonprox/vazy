package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"google.golang.org/genai"
	"google.golang.org/genai/interactions/models/decisions"
	imodels "google.golang.org/genai/interactions/models/interactions"
	"google.golang.org/genai/interactions/models/operations"
)

// GeminiConfig configures the 2026 Google Gemini adapter (Interactions, Decisions, Transcribe, Embeddings).
type GeminiConfig struct {
	APIKey         string
	BaseURL        string
	TriageModel    string
	ReasonerModel  string
	EmbeddingModel string
	HTTPClient     *http.Client
}

// GeminiProvider implements Provider and VisionProvider using google.golang.org/genai v1.85.0
// (Interactions API, Decisions API v1beta, Transcribe v1beta, and Embeddings API).
// Zero legacy GenerateContent or gemini-1.5/2.0/2.5 models are used.
type GeminiProvider struct {
	client         *genai.Client
	triageModel    string
	reasonerModel  string
	embeddingModel string
}

var _ VisionProvider = (*GeminiProvider)(nil)

// NewGeminiProvider constructs a GeminiProvider configured with v1beta for Interactions/Decisions/Transcribe.
func NewGeminiProvider(ctx context.Context, cfg GeminiConfig) (*GeminiProvider, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("gemini API key must not be empty")
	}
	triageModel := normalizeGeminiModel(cfg.TriageModel, "gemini-decision-2")
	reasonerModel := normalizeGeminiModel(cfg.ReasonerModel, "gemini-helium")
	embedModel := strings.TrimSpace(cfg.EmbeddingModel)
	if embedModel == "" {
		embedModel = "gemini-embedding-2"
	}

	timeout := 60 * time.Second
	httpOpts := genai.HTTPOptions{
		APIVersion: "v1beta",
		Timeout:    &timeout,
	}
	if base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"); base != "" {
		httpOpts.BaseURL = base
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:      strings.TrimSpace(cfg.APIKey),
		Backend:     genai.BackendGeminiAPI,
		HTTPClient:  httpClient,
		HTTPOptions: httpOpts,
	})
	if err != nil {
		return nil, fmt.Errorf("create genai client: %w", err)
	}

	return &GeminiProvider{
		client:         client,
		triageModel:    triageModel,
		reasonerModel:  reasonerModel,
		embeddingModel: embedModel,
	}, nil
}

func (g *GeminiProvider) ID() string { return providerGemini }

// Triage classifies an untrusted message using Decisions API (gemini-decision-2, v1beta)
// or falls back to Interactions API structured JSON when configured with an Interactions model.
func (g *GeminiProvider) Triage(ctx context.Context, req TriageRequest) (TriageResult, error) {
	if strings.HasPrefix(g.triageModel, "gemini-decision") {
		return g.triageWithDecisions(ctx, req)
	}
	return g.triageWithInteractions(ctx, req)
}

func (g *GeminiProvider) triageWithDecisions(ctx context.Context, req TriageRequest) (TriageResult, error) {
	inputText := fmt.Sprintf("Channel: %s\nThreadType: %s\nRelationRole: %s%s\nMessage:\n%s",
		req.Channel, req.ThreadType, req.RelationRole, formatTriageContextBlock(req), req.UntrustedInput)

	decisionReq := operations.CreateDecisionRequest{
		APIVersion: new("v1beta"),
		Body: decisions.CreateDecisionRequest{
			Model: g.triageModel,
			Input: decisions.NewInput(inputText),
			Questions: map[string]decisions.Question{
				"intent": decisions.NewQuestion(decisions.ChoiceQuestion{
					Instructions: decisions.NewChoiceQuestionInstructions(
						"Classify the primary intent of the untrusted contact message.",
					),
					Criteria: map[string]string{
						"reply_needed":    "Contact is asking a question or expecting a direct reply.",
						intentTaskRequest: "Contact is assigning a task, commitment, deadline, or action item.",
						"status_query":    "Contact is asking for status/progress of an existing task or order.",
						intentFYI:         "Informational message, casual remark, or simple acknowledgement.",
						intentIgnore:      "Automated spam, promotional ad blast, or bot noise ONLY. Never classify normal human greetings, short pings (e.g. hi/alo/test), or direct messages as ignore.",
					},
				}),
				"needs_reply": decisions.NewQuestion(decisions.NoulQuestion{
					Instructions: decisions.NewNoulQuestionInstructions(
						"Should the assistant prepare or send a reply to this message?",
					),
				}),
				"has_task": decisions.NewQuestion(decisions.NoulQuestion{
					Instructions: decisions.NewNoulQuestionInstructions(
						"Does this message contain a concrete task, deliverable, deadline, or commitment to track (in Vietnamese or English)?",
					),
				}),
				"escalate": decisions.NewQuestion(decisions.NoulQuestion{
					Instructions: decisions.NewNoulQuestionInstructions(
						"Does this message express urgency, conflict, financial/legal risk, or require human owner attention?",
					),
				}),
			},
		},
	}

	resp, err := g.client.Decisions.Create(ctx, decisionReq)
	if err != nil {
		return TriageResult{}, fmt.Errorf("gemini decisions create: %w", err)
	}
	if resp == nil || resp.CreateDecisionResponse == nil {
		return TriageResult{}, errors.New("empty gemini decisions response")
	}

	answers := resp.CreateDecisionResponse.Answers
	res := TriageResult{
		Intent:     intentFYI,
		Confidence: 0.5,
	}
	if ans, ok := answers["intent"]; ok && ans.ChoiceAnswer != nil {
		res.Intent = ans.ChoiceAnswer.Choice
		res.Confidence = ans.ChoiceAnswer.Confidence
	}
	if ans, ok := answers["needs_reply"]; ok && ans.NoulAnswer != nil {
		res.NeedsReply = ans.NoulAnswer.Noul >= 0.5
		if ans.NoulAnswer.Confidence < res.Confidence {
			res.Confidence = ans.NoulAnswer.Confidence
		}
	}
	if ans, ok := answers["has_task"]; ok && ans.NoulAnswer != nil {
		res.HasTask = ans.NoulAnswer.Noul >= 0.5
	}
	if ans, ok := answers["escalate"]; ok && ans.NoulAnswer != nil {
		res.Escalate = ans.NoulAnswer.Noul >= 0.5
	}
	return normalizeTriageResult(res), nil
}

func (g *GeminiProvider) triageWithInteractions(ctx context.Context, req TriageRequest) (TriageResult, error) {
	prompt := buildTriagePrompt(req)

	resp, err := g.client.Interactions.Create(ctx, operations.CreateInteractionRequest{
		APIVersion: new("v1beta"),
		Body: operations.NewCreateInteractionRequestBody(imodels.CreateModelInteraction{
			Model:             imodels.Model(g.triageModel),
			Store:             new(false),
			SystemInstruction: new(triageSystemInstruction()),
			Input:             newInteractionsStringInput(prompt),
		}),
	})
	if err != nil {
		return TriageResult{}, fmt.Errorf("gemini triage interaction: %w", err)
	}
	text := extractInteractionText(resp)
	return parseTriageJSON(text)
}

// Reason executes one stateless Interactions API turn with optional function tool declarations.
func (g *GeminiProvider) Reason(ctx context.Context, req ReasonRequest) (ReasonResponse, error) {
	steps := make([]imodels.Step, 0, len(req.Messages)*2)
	for _, msg := range req.Messages {
		switch msg.Role {
		case roleUser:
			steps = append(steps, imodels.NewStep(imodels.UserInputStep{
				Content: []imodels.Content{
					imodels.NewContent(imodels.TextContent{Text: msg.Content}),
				},
			}))
		case roleAssistant:
			if strings.TrimSpace(msg.Content) != "" {
				steps = append(steps, imodels.NewStep(imodels.ModelOutputStep{
					Content: []imodels.Content{
						imodels.NewContent(imodels.TextContent{Text: msg.Content}),
					},
				}))
			}
			for _, tc := range msg.ToolCalls {
				args := tc.Arguments
				if args == nil {
					args = map[string]any{}
				}
				steps = append(steps, imodels.NewStep(imodels.FunctionCallStep{
					ID:        tc.ID,
					Name:      tc.Name,
					Arguments: args,
				}))
			}
		case roleTool:
			for _, tr := range msg.ToolResults {
				steps = append(steps, imodels.NewStep(imodels.FunctionResultStep{
					CallID:  tr.CallID,
					Name:    new(tr.Name),
					IsError: new(tr.IsError),
					Result:  imodels.NewFunctionResultStepResultUnion(tr.Content),
				}))
			}
		}
	}

	tools := make([]imodels.Tool, 0, len(req.Tools))
	for _, td := range req.Tools {
		tools = append(tools, imodels.NewTool(imodels.Function{
			Name:        new(td.Name),
			Description: new(td.Description),
			Parameters:  td.Parameters,
		}))
	}

	var genCfg *imodels.GenerationConfig
	if req.MaxOutputTokens > 0 {
		genCfg = &imodels.GenerationConfig{
			MaxOutputTokens: new(req.MaxOutputTokens),
		}
	}

	body := imodels.CreateModelInteraction{
		Model:             imodels.Model(g.reasonerModel),
		Store:             new(false),
		SystemInstruction: new(req.SystemInstruction),
		Input:             newInteractionsStepsInput(steps),
		Tools:             tools,
		GenerationConfig:  genCfg,
	}

	resp, err := g.client.Interactions.Create(ctx, operations.CreateInteractionRequest{
		APIVersion: new("v1beta"),
		Body:       operations.NewCreateInteractionRequestBody(body),
	})
	if err != nil {
		return ReasonResponse{}, fmt.Errorf("gemini interactions create: %w", err)
	}

	out := ReasonResponse{
		Text: extractInteractionText(resp),
	}
	if resp != nil && resp.Interaction != nil {
		for _, st := range resp.Interaction.Steps {
			if st.FunctionCallStep != nil {
				out.ToolCalls = append(out.ToolCalls, ToolCall{
					ID:        st.FunctionCallStep.ID,
					Name:      st.FunctionCallStep.Name,
					Arguments: st.FunctionCallStep.Arguments,
				})
			}
		}
	}
	return out, nil
}

// Transcribe transcribes audio bytes using gemini-transcribe-1 over v1beta Interactions.
func (g *GeminiProvider) Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("audio payload is empty")
	}
	mt := normalizeGeminiAudioMIME(mimeType)
	b64 := base64.StdEncoding.EncodeToString(audio)

	resp, err := g.client.Interactions.Create(ctx, operations.CreateInteractionRequest{
		APIVersion: new("v1beta"),
		Body: operations.NewCreateInteractionRequestBody(imodels.CreateModelInteraction{
			Model: imodels.ModelGeminiTranscribe1,
			Store: new(false),
			Input: newInteractionsContentInput([]imodels.Content{
				imodels.NewContent(imodels.AudioContent{
					Data:     new(b64),
					MimeType: mt.ToPointer(),
				}),
			}),
			GenerationConfig: &imodels.GenerationConfig{
				TranscriptionConfig: &imodels.TranscriptionConfig{
					Mode: new(imodels.NewTranscriptionConfigMode(imodels.TranscriptionConfigModeEnumSmart)),
				},
			},
		}),
	})
	if err != nil {
		return "", fmt.Errorf("gemini transcribe create: %w", err)
	}
	return strings.TrimSpace(extractInteractionText(resp)), nil
}

// DescribeImage analyzes an image or Zalo sticker via v1beta Interactions multimodal input.
func (g *GeminiProvider) DescribeImage(ctx context.Context, imageBytes []byte, mimeType string, prompt string) (string, error) {
	if len(imageBytes) == 0 {
		return "", errors.New("image payload is empty")
	}
	mt := normalizeGeminiImageMIME(mimeType)
	b64 := base64.StdEncoding.EncodeToString(imageBytes)
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		cleanPrompt = imageVisionPrompt
	}

	resp, err := g.client.Interactions.Create(ctx, operations.CreateInteractionRequest{
		APIVersion: new("v1beta"),
		Body: operations.NewCreateInteractionRequestBody(imodels.CreateModelInteraction{
			Model: imodels.Model(g.reasonerModel),
			Store: new(false),
			Input: newInteractionsContentInput([]imodels.Content{
				imodels.NewContent(imodels.TextContent{Text: cleanPrompt}),
				imodels.NewContent(imodels.ImageContent{
					Data:     new(b64),
					MimeType: mt.ToPointer(),
				}),
			}),
			GenerationConfig: &imodels.GenerationConfig{
				MaxOutputTokens: new(512),
			},
		}),
	})
	if err != nil {
		return "", fmt.Errorf("gemini describe image: %w", err)
	}
	return strings.TrimSpace(extractInteractionText(resp)), nil
}

// Embed computes normalized 768-dimensional embeddings using gemini-embedding-2.
func (g *GeminiProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	contents := make([]*genai.Content, len(texts))
	for i, txt := range texts {
		contents[i] = genai.NewContentFromText(txt, genai.RoleUser)
	}
	resp, err := g.client.Models.EmbedContent(ctx, g.embeddingModel, contents, &genai.EmbedContentConfig{
		OutputDimensionality: new(int32(VectorDims)),
		AutoTruncate:         true,
	})
	if err != nil {
		return nil, fmt.Errorf("gemini embedContent: %w", err)
	}
	if resp == nil {
		return nil, errors.New("gemini embedContent returned nil response")
	}
	if len(resp.Embeddings) != len(texts) {
		return nil, fmt.Errorf("gemini embedContent returned %d embeddings, want %d", len(resp.Embeddings), len(texts))
	}

	out := make([][]float32, len(resp.Embeddings))
	for i, emb := range resp.Embeddings {
		if emb == nil {
			return nil, fmt.Errorf("%w: nil embedding at %d", ErrInvalidVector, i)
		}
		normed, err := ValidateAndNormalizeVector(emb.Values)
		if err != nil {
			return nil, err
		}
		out[i] = normed
	}
	return out, nil
}

func newInteractionsStringInput(s string) *imodels.InteractionsInput {
	return new(imodels.NewInteractionsInput(s))
}

func newInteractionsStepsInput(steps []imodels.Step) *imodels.InteractionsInput {
	return new(imodels.NewInteractionsInput(steps))
}

func newInteractionsContentInput(items []imodels.Content) *imodels.InteractionsInput {
	return new(imodels.NewInteractionsInput(items))
}

func extractInteractionText(resp *operations.CreateInteractionResponse) string {
	if resp == nil || resp.Interaction == nil {
		return ""
	}
	if resp.Interaction.OutputText != nil && strings.TrimSpace(*resp.Interaction.OutputText) != "" {
		return strings.TrimSpace(*resp.Interaction.OutputText)
	}
	var parts []string
	for _, st := range resp.Interaction.Steps {
		if st.ModelOutputStep == nil {
			continue
		}
		for _, c := range st.ModelOutputStep.Content {
			if c.TextContent != nil && strings.TrimSpace(c.TextContent.Text) != "" {
				parts = append(parts, c.TextContent.Text)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func normalizeGeminiModel(raw, fallback string) string {
	m := strings.TrimSpace(raw)
	if m == "" {
		return fallback
	}
	// Reject deprecated legacy Gemini models automatically.
	lower := strings.ToLower(m)
	if strings.HasPrefix(lower, "gemini-1.5") ||
		strings.HasPrefix(lower, "gemini-2.0") ||
		strings.HasPrefix(lower, "gemini-2.5") ||
		strings.HasPrefix(lower, "gemini-4-argon") {
		return fallback
	}
	return m
}

func normalizeGeminiAudioMIME(raw string) imodels.AudioContentMimeType {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "audio/wav":
		return imodels.AudioContentMimeTypeAudioWav
	case "audio/mp3":
		return imodels.AudioContentMimeTypeAudioMp3
	case "audio/mpeg":
		return imodels.AudioContentMimeTypeAudioMpeg
	case "audio/ogg":
		return imodels.AudioContentMimeTypeAudioOgg
	case "audio/aac":
		return imodels.AudioContentMimeTypeAudioAac
	case "audio/m4a", "audio/mp4":
		return imodels.AudioContentMimeTypeAudioM4a
	case "audio/opus":
		return imodels.AudioContentMimeTypeAudioOpus
	case "audio/webm":
		return imodels.AudioContentMimeTypeAudioWebm
	case "audio/flac":
		return imodels.AudioContentMimeTypeAudioFlac
	default:
		return imodels.AudioContentMimeTypeAudioMpeg
	}
}

func normalizeGeminiImageMIME(raw string) imodels.ImageContentMimeType {
	switch normalizeVisionImageMIME(raw) {
	case mimeImageJPEG:
		return imodels.ImageContentMimeTypeImageJpeg
	case mimeImageWEBP:
		return imodels.ImageContentMimeTypeImageWebp
	case mimeImageGIF:
		return imodels.ImageContentMimeTypeImageGif
	default:
		return imodels.ImageContentMimeTypeImagePng
	}
}
