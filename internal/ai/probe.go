package ai

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/anthropics/anthropic-sdk-go/v2"
	aoption "github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/openai/openai-go/v4"
	ooption "github.com/openai/openai-go/v4/option"
	"google.golang.org/genai"

	"vazy/internal/netguard"
	"vazy/internal/storage"
)

const (
	maxProbeBodyBytes      = 4 << 20 // 4 MiB
	modelsFetchTimeout     = 15 * time.Second
	connectionTestTimeout  = 20 * time.Second
	providerPerIPTimeout   = 4 * time.Second
	maxDiscoveredModels    = 300
	maxSanitizedErrorRunes = 320
	modelKindChat          = "chat"
	modelKindEmbedding     = "embedding"
)

// ErrEmptyPrompt indicates an assistant chat request was submitted with an empty prompt.
var ErrEmptyPrompt = errors.New("prompt must not be empty")

// ProviderProbeInput holds unsaved or persisted provider settings used to fetch models or test connectivity.
type ProviderProbeInput struct {
	ProviderID    string `json:"provider_id,omitempty"`
	ProviderType  string `json:"provider_type,omitempty"`
	BaseURL       string `json:"base_url,omitempty"`
	APIKey        string `json:"api_key,omitempty"`
	ClearAPIKey   bool   `json:"clear_api_key,omitempty"`
	TriageModel   string `json:"triage_model,omitempty"`
	ReasonerModel string `json:"reasoner_model,omitempty"`
}

// ProviderModelInfo describes a single discovered model returned by a provider endpoint.
type ProviderModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	OwnedBy     string `json:"owned_by,omitempty"`
	Kind        string `json:"kind,omitempty"` // "chat" | "embedding"
}

// ProviderModelsResult reports available models discovered from an AI provider endpoint.
type ProviderModelsResult struct {
	OK           bool                `json:"ok"`
	ProviderType string              `json:"provider_type"`
	Endpoint     string              `json:"endpoint"`
	Models       []ProviderModelInfo `json:"models"`
	LatencyMs    int64               `json:"latency_ms"`
	Error        string              `json:"error,omitempty"`
}

// ProviderTestResult reports live connectivity and model verification for an AI provider.
type ProviderTestResult struct {
	OK           bool   `json:"ok"`
	ProviderType string `json:"provider_type"`
	Endpoint     string `json:"endpoint"`
	Model        string `json:"model,omitempty"`
	ModelsCount  int    `json:"models_count"`
	LatencyMs    int64  `json:"latency_ms"`
	ReplyPreview string `json:"reply_preview,omitempty"`
	Message      string `json:"message"`
}

type resolvedProbeTarget struct {
	providerID    string
	providerType  string
	displayName   string
	baseURL       string
	apiKey        string
	triageModel   string
	reasonerModel string
	embedModel    string
}

// extractProviderErrorDetail extracts the human-readable upstream error message from SDK error wrappers
// (e.g. openai-go/v4 and anthropic-sdk-go/v2 omit JSON error messages from Error() by default).
func extractProviderErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	if apiErr, ok := errors.AsType[*openai.Error](err); ok && apiErr != nil {
		detail := strings.TrimSpace(apiErr.Message)
		if detail == "" {
			detail = extractJSONErrorMessage(apiErr.RawJSON())
		}
		if detail != "" {
			return fmt.Sprintf("HTTP %d: %s", apiErr.StatusCode, detail)
		}
		if raw := strings.TrimSpace(apiErr.RawJSON()); raw != "" {
			return fmt.Sprintf("HTTP %d: %s", apiErr.StatusCode, raw)
		}
	}
	if apiErr, ok := errors.AsType[*anthropic.Error](err); ok && apiErr != nil {
		if detail := extractJSONErrorMessage(apiErr.RawJSON()); detail != "" {
			return fmt.Sprintf("HTTP %d: %s", apiErr.StatusCode, detail)
		}
		if raw := strings.TrimSpace(apiErr.RawJSON()); raw != "" {
			return fmt.Sprintf("HTTP %d: %s", apiErr.StatusCode, raw)
		}
	}
	return err.Error()
}

func extractJSONErrorMessage(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal([]byte(trimmed), &env) != nil {
		return ""
	}
	for _, candidate := range []string{env.Error.Message, env.Message, env.Detail} {
		if s := strings.TrimSpace(candidate); s != "" {
			return s
		}
	}
	return ""
}

var (
	providerErrURLCredRe    = regexp.MustCompile(`(https?|socks5h?)://[^/\s:@]+:[^/\s@]+@`)
	providerErrBearerRe     = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`)
	providerErrAPIKeyRe     = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{16,}|AIza[A-Za-z0-9_-]{20,})\b`)
	providerErrQueryKeyRe   = regexp.MustCompile(`(?i)([?&](?:key|api_key|token|secret)=)[^&\s"'<>]+`)
	maxProviderResponseSize = int64(8 << 20) // 8 MiB hard cap on AI provider HTTP responses
)

// SanitizeProviderError redacts any secret substring and common credential patterns,
// strips control characters, and bounds message length.
func SanitizeProviderError(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := extractProviderErrorDetail(err)
	if trimmedSecret := strings.TrimSpace(secret); len(trimmedSecret) >= 4 {
		msg = strings.ReplaceAll(msg, trimmedSecret, "[REDACTED]")
	}
	msg = providerErrURLCredRe.ReplaceAllString(msg, "$1://[REDACTED]@")
	msg = providerErrBearerRe.ReplaceAllString(msg, "Bearer [REDACTED]")
	msg = providerErrAPIKeyRe.ReplaceAllString(msg, "[REDACTED]")
	msg = providerErrQueryKeyRe.ReplaceAllString(msg, "${1}[REDACTED]")
	var b strings.Builder
	b.Grow(min(len(msg), maxSanitizedErrorRunes))
	lastSpace := false
	for _, r := range msg {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = unicode.IsSpace(r)
	}
	clean := strings.TrimSpace(b.String())
	runes := []rune(clean)
	if len(runes) > maxSanitizedErrorRunes {
		clean = strings.TrimSpace(string(runes[:maxSanitizedErrorRunes-3])) + "..."
	}
	return clean
}

// FetchProviderModels queries the provider's model listing endpoint using entered or stored credentials.
func (r *Registry) FetchProviderModels(ctx context.Context, in ProviderProbeInput) (ProviderModelsResult, error) {
	target, err := r.resolveProbeTarget(ctx, in)
	if err != nil {
		return ProviderModelsResult{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, modelsFetchTimeout)
	defer cancel()

	start := time.Now()
	models, endpoint, fetchErr := r.listModelsForTarget(probeCtx, target)
	latency := time.Since(start).Milliseconds()

	if fetchErr != nil {
		return ProviderModelsResult{
			OK:           false,
			ProviderType: target.providerType,
			Endpoint:     endpoint,
			Models:       []ProviderModelInfo{},
			LatencyMs:    latency,
			Error:        SanitizeProviderError(fetchErr, target.apiKey),
		}, nil
	}
	if models == nil {
		models = []ProviderModelInfo{}
	}
	return ProviderModelsResult{
		OK:           true,
		ProviderType: target.providerType,
		Endpoint:     endpoint,
		Models:       models,
		LatencyMs:    latency,
	}, nil
}

// TestProviderConnection verifies endpoint reachability, credentials, and model responsiveness.
func (r *Registry) TestProviderConnection(ctx context.Context, in ProviderProbeInput) (ProviderTestResult, error) {
	target, err := r.resolveProbeTarget(ctx, in)
	if err != nil {
		return ProviderTestResult{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, connectionTestTimeout)
	defer cancel()

	start := time.Now()
	endpoint := displayEndpointForTarget(target)

	// If no model was entered yet, verify credentials and connectivity via model discovery.
	if target.reasonerModel == "" {
		models, resolvedEndpoint, listErr := r.listModelsForTarget(probeCtx, target)
		latency := time.Since(start).Milliseconds()
		if listErr != nil {
			return ProviderTestResult{
				OK:           false,
				ProviderType: target.providerType,
				Endpoint:     resolvedEndpoint,
				LatencyMs:    latency,
				Message:      SanitizeProviderError(listErr, target.apiKey),
			}, nil
		}
		return ProviderTestResult{
			OK:           true,
			ProviderType: target.providerType,
			Endpoint:     resolvedEndpoint,
			ModelsCount:  len(models),
			LatencyMs:    latency,
			Message:      "Connection verified",
		}, nil
	}

	provider, err := r.buildProviderFromTarget(probeCtx, target, connectionTestTimeout)
	if err != nil {
		return ProviderTestResult{
			OK:           false,
			ProviderType: target.providerType,
			Endpoint:     endpoint,
			Model:        target.reasonerModel,
			LatencyMs:    time.Since(start).Milliseconds(),
			Message:      SanitizeProviderError(err, target.apiKey),
		}, nil
	}

	resp, reasonErr := provider.Reason(probeCtx, ReasonRequest{
		SystemInstruction: "Reply briefly with OK.",
		Messages:          []ChatMessage{{Role: roleUser, Content: "ping"}},
		MaxOutputTokens:   16,
	})
	latency := time.Since(start).Milliseconds()
	if reasonErr != nil {
		return ProviderTestResult{
			OK:           false,
			ProviderType: target.providerType,
			Endpoint:     endpoint,
			Model:        target.reasonerModel,
			LatencyMs:    latency,
			Message:      SanitizeProviderError(reasonErr, target.apiKey),
		}, nil
	}

	preview := SanitizeProviderError(errors.New(resp.Text), target.apiKey)
	if previewRunes := []rune(preview); len(previewRunes) > 80 {
		preview = strings.TrimSpace(string(previewRunes[:77])) + "..."
	}

	modelsCount := 0
	listCtx, listCancel := context.WithTimeout(ctx, 5*time.Second)
	defer listCancel()
	if models, _, lErr := r.listModelsForTarget(listCtx, target); lErr == nil {
		modelsCount = len(models)
	}

	return ProviderTestResult{
		OK:           true,
		ProviderType: target.providerType,
		Endpoint:     endpoint,
		Model:        target.reasonerModel,
		ModelsCount:  modelsCount,
		LatencyMs:    latency,
		ReplyPreview: preview,
		Message:      "Connection verified",
	}, nil
}

func (r *Registry) resolveProbeTarget(ctx context.Context, in ProviderProbeInput) (resolvedProbeTarget, error) {
	var target resolvedProbeTarget
	providerID := strings.TrimSpace(in.ProviderID)

	if providerID != "" {
		cfg, err := r.getProvider(ctx, providerID)
		if err != nil {
			return resolvedProbeTarget{}, err
		}
		target.providerID = cfg.ID
		target.providerType = cfg.ProviderType
		if target.providerType == "" {
			target.providerType = cfg.ID
		}
		target.displayName = cfg.DisplayName
		target.baseURL = cfg.BaseURL
		target.triageModel = cfg.TriageModel
		target.reasonerModel = cfg.ReasonerModel
		target.embedModel = cfg.EmbeddingModel

		origBaseURL := cfg.BaseURL
		if strings.TrimSpace(in.BaseURL) != "" {
			target.baseURL = strings.TrimSpace(in.BaseURL)
		}
		if strings.TrimSpace(in.TriageModel) != "" {
			target.triageModel = strings.TrimSpace(in.TriageModel)
		}
		if strings.TrimSpace(in.ReasonerModel) != "" {
			target.reasonerModel = strings.TrimSpace(in.ReasonerModel)
		}
		if strings.TrimSpace(in.APIKey) != "" {
			target.apiKey = strings.TrimSpace(in.APIKey)
		} else if !in.ClearAPIKey {
			// Refuse to forward a vaulted write-only API key to a different origin than the saved base_url.
			if !sameProviderOrigin(target.providerType, origBaseURL, target.baseURL) {
				return resolvedProbeTarget{}, fmt.Errorf("%w: re-enter api_key or set clear_api_key when changing base_url origin", ErrInvalidProvider)
			}
			if keyBytes, kErr := r.vault.Open(ctx, storage.PurposeAIAPIKey, cfg.ID); kErr == nil {
				target.apiKey = strings.TrimSpace(string(keyBytes))
			}
		}
	} else {
		pType := strings.TrimSpace(in.ProviderType)
		if pType == "" {
			pType = providerOpenAICompatible
		}
		switch pType {
		case providerGemini, providerOpenAI, providerAnthropic, providerOllama, providerOpenAICompatible:
		default:
			return resolvedProbeTarget{}, fmt.Errorf("%w: unsupported provider_type %q", ErrInvalidProvider, pType)
		}
		target.providerID = pType
		target.providerType = pType
		target.baseURL = strings.TrimSpace(in.BaseURL)
		target.apiKey = strings.TrimSpace(in.APIKey)
		target.triageModel = strings.TrimSpace(in.TriageModel)
		target.reasonerModel = strings.TrimSpace(in.ReasonerModel)
	}

	if target.providerType == providerOpenAICompatible {
		target.baseURL = normalizeOpenAICompatBaseURL(target.baseURL)
		if target.baseURL == "" {
			return resolvedProbeTarget{}, fmt.Errorf("%w: endpoint URL is required", ErrInvalidProvider)
		}
	} else {
		target.baseURL = strings.TrimRight(target.baseURL, "/")
	}

	if target.baseURL == "" && r.aiGatewayURL != "" && target.providerType == providerGemini {
		target.baseURL = strings.TrimRight(r.aiGatewayURL, "/")
	}

	if err := validateProviderBaseURL(target.providerType, target.baseURL); err != nil {
		return resolvedProbeTarget{}, fmt.Errorf("%w: %w", ErrInvalidProvider, err)
	}

	switch target.providerType {
	case providerGemini, providerOpenAI, providerAnthropic:
		if target.apiKey == "" {
			return resolvedProbeTarget{}, fmt.Errorf("%w: API key is required for %s", ErrInvalidProvider, target.providerType)
		}
	}

	return target, nil
}

func (r *Registry) buildProviderFromTarget(ctx context.Context, t resolvedProbeTarget, timeout time.Duration) (Provider, error) {
	httpClient := r.providerHTTPClient(t.providerType, timeout)
	switch t.providerType {
	case providerGemini:
		return NewGeminiProvider(ctx, GeminiConfig{
			APIKey:         t.apiKey,
			BaseURL:        t.baseURL,
			TriageModel:    t.triageModel,
			ReasonerModel:  t.reasonerModel,
			EmbeddingModel: t.embedModel,
			HTTPClient:     httpClient,
		})
	case providerOpenAI:
		return NewOpenAIProvider(OpenAIConfig{
			APIKey:         t.apiKey,
			BaseURL:        t.baseURL,
			TriageModel:    t.triageModel,
			ReasonerModel:  t.reasonerModel,
			EmbeddingModel: t.embedModel,
			HTTPClient:     httpClient,
		}), nil
	case providerAnthropic:
		return NewAnthropicProvider(AnthropicConfig{
			APIKey:        t.apiKey,
			BaseURL:       t.baseURL,
			TriageModel:   t.triageModel,
			ReasonerModel: t.reasonerModel,
			HTTPClient:    httpClient,
		}), nil
	case providerOllama:
		return NewOllamaProvider(OllamaConfig{
			BaseURL:        t.baseURL,
			TriageModel:    t.triageModel,
			ReasonerModel:  t.reasonerModel,
			EmbeddingModel: t.embedModel,
			HTTPClient:     httpClient,
		}), nil
	case providerOpenAICompatible:
		return NewOpenAICompatibleProvider(OpenAICompatibleConfig{
			ID:             t.providerID,
			APIKey:         t.apiKey,
			BaseURL:        t.baseURL,
			TriageModel:    t.triageModel,
			ReasonerModel:  t.reasonerModel,
			EmbeddingModel: t.embedModel,
			HTTPClient:     httpClient,
		}), nil
	default:
		return nil, ErrProviderNotFound
	}
}

func (r *Registry) listModelsForTarget(ctx context.Context, t resolvedProbeTarget) ([]ProviderModelInfo, string, error) {
	httpClient, releaseClient := r.acquireProviderHTTPClient(t.providerType, modelsFetchTimeout)
	defer releaseClient()
	endpoint := displayEndpointForTarget(t)

	switch t.providerType {
	case providerGemini:
		models, err := listGeminiModels(ctx, t, httpClient)
		return models, endpoint, err
	case providerOpenAI:
		models, err := listOpenAIModels(ctx, t, httpClient)
		return models, endpoint, err
	case providerAnthropic:
		models, err := listAnthropicModels(ctx, t, httpClient)
		return models, endpoint, err
	case providerOllama:
		return listOllamaModels(ctx, t, httpClient)
	case providerOpenAICompatible:
		return listOpenAICompatModels(ctx, t, httpClient)
	default:
		return nil, endpoint, ErrProviderNotFound
	}
}

func listGeminiModels(ctx context.Context, t resolvedProbeTarget, httpClient *http.Client) ([]ProviderModelInfo, error) {
	timeout := modelsFetchTimeout
	httpOpts := genai.HTTPOptions{
		APIVersion: "v1beta",
		Timeout:    &timeout,
	}
	if t.baseURL != "" {
		httpOpts.BaseURL = t.baseURL
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:      t.apiKey,
		Backend:     genai.BackendGeminiAPI,
		HTTPClient:  httpClient,
		HTTPOptions: httpOpts,
	})
	if err != nil {
		return nil, fmt.Errorf("create gemini client: %w", err)
	}

	var all []ProviderModelInfo
	var filtered []ProviderModelInfo
	page, err := client.Models.List(ctx, &genai.ListModelsConfig{PageSize: 100})
	if err != nil {
		return nil, fmt.Errorf("list gemini models: %w", err)
	}
	for range 3 {
		for _, m := range page.Items {
			if m == nil {
				continue
			}
			id := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if id == "" {
				continue
			}
			info := ProviderModelInfo{
				ID:          id,
				DisplayName: strings.TrimSpace(m.DisplayName),
				OwnedBy:     "google",
				Kind:        classifyModelKind(id),
			}
			all = append(all, info)
			if !isDeprecatedGeminiModelID(id) {
				filtered = append(filtered, info)
			}
			if len(all) >= maxDiscoveredModels {
				break
			}
		}
		if len(all) >= maxDiscoveredModels || page.NextPageToken == "" {
			break
		}
		nextPage, nextErr := page.Next(ctx)
		if nextErr != nil {
			break
		}
		page = nextPage
	}
	if len(filtered) > 0 {
		return dedupeAndSortModels(filtered), nil
	}
	return dedupeAndSortModels(all), nil
}

func listOpenAIModels(ctx context.Context, t resolvedProbeTarget, httpClient *http.Client) ([]ProviderModelInfo, error) {
	opts := []ooption.RequestOption{
		ooption.WithAPIKey(t.apiKey),
		ooption.WithHTTPClient(httpClient),
	}
	if t.baseURL != "" {
		opts = append(opts, ooption.WithBaseURL(t.baseURL))
		if isLoopbackHTTPURL(t.baseURL) {
			opts = append(opts, ooption.WithUnsafeAllowHTTP())
		}
	}
	client := openai.NewClient(opts...)
	page, err := client.Models.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list openai models: %w", err)
	}
	out := make([]ProviderModelInfo, 0, len(page.Data))
	for _, m := range page.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		out = append(out, ProviderModelInfo{
			ID:      id,
			OwnedBy: strings.TrimSpace(m.OwnedBy),
			Kind:    classifyModelKind(id),
		})
		if len(out) >= maxDiscoveredModels {
			break
		}
	}
	return dedupeAndSortModels(out), nil
}

func listAnthropicModels(ctx context.Context, t resolvedProbeTarget, httpClient *http.Client) ([]ProviderModelInfo, error) {
	opts := []aoption.RequestOption{
		aoption.WithAPIKey(t.apiKey),
		aoption.WithHTTPClient(httpClient),
	}
	if t.baseURL != "" {
		opts = append(opts, aoption.WithBaseURL(t.baseURL))
	}
	client := anthropic.NewClient(opts...)
	page, err := client.Models.List(ctx, anthropic.ModelListParams{
		Limit: anthropic.Int(100),
	})
	if err != nil {
		return nil, fmt.Errorf("list anthropic models: %w", err)
	}
	out := make([]ProviderModelInfo, 0, len(page.Data))
	for _, m := range page.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		out = append(out, ProviderModelInfo{
			ID:          id,
			DisplayName: strings.TrimSpace(m.DisplayName),
			OwnedBy:     "anthropic",
			Kind:        modelKindChat,
		})
		if len(out) >= maxDiscoveredModels {
			break
		}
	}
	return dedupeAndSortModels(out), nil
}

func listOllamaModels(ctx context.Context, t resolvedProbeTarget, httpClient *http.Client) ([]ProviderModelInfo, string, error) {
	base := t.baseURL
	if base == "" {
		base = defaultOllamaBaseURL
	}
	tagsURL := base + "/api/tags"
	body, status, err := fetchJSONEndpoint(ctx, httpClient, tagsURL, t.apiKey)
	if err == nil && status >= 200 && status < 300 {
		var parsed struct {
			Models []struct {
				Name  string `json:"name"`
				Model string `json:"model"`
			} `json:"models"`
		}
		if uErr := json.Unmarshal(body, &parsed); uErr == nil {
			out := make([]ProviderModelInfo, 0, len(parsed.Models))
			for _, m := range parsed.Models {
				id := strings.TrimSpace(m.Name)
				if id == "" {
					id = strings.TrimSpace(m.Model)
				}
				if id == "" {
					continue
				}
				out = append(out, ProviderModelInfo{
					ID:      id,
					OwnedBy: "ollama",
					Kind:    classifyModelKind(id),
				})
			}
			return dedupeAndSortModels(out), tagsURL, nil
		}
	}
	// Fallback to OpenAI-compatible /v1/models if Ollama is fronted by a proxy.
	v1URL := base + "/v1/models"
	v1Body, v1Status, v1Err := fetchJSONEndpoint(ctx, httpClient, v1URL, t.apiKey)
	if v1Err == nil && v1Status >= 200 && v1Status < 300 {
		models, pErr := parseFlexibleModelsJSON(v1Body)
		if pErr == nil {
			return dedupeAndSortModels(models), v1URL, nil
		}
	}
	if err != nil {
		return nil, tagsURL, fmt.Errorf("fetch ollama models: %w", err)
	}
	return nil, tagsURL, fmt.Errorf("ollama /api/tags HTTP %d: %s", status, strings.TrimSpace(string(body)))
}

func listOpenAICompatModels(ctx context.Context, t resolvedProbeTarget, httpClient *http.Client) ([]ProviderModelInfo, string, error) {
	base := normalizeOpenAICompatBaseURL(t.baseURL)
	candidates := []string{base + "/models"}
	if u, err := url.Parse(base); err == nil {
		cleanPath := strings.TrimRight(u.Path, "/")
		if !strings.HasSuffix(cleanPath, "/v1") && !strings.HasSuffix(cleanPath, "/v1beta") {
			candidates = append(candidates, base+"/v1/models")
		}
	}

	var lastErr error
	lastURL := candidates[0]
	for idx, candidate := range candidates {
		lastURL = candidate
		body, status, err := fetchJSONEndpoint(ctx, httpClient, candidate, t.apiKey)
		if err != nil {
			lastErr = fmt.Errorf("request %s: %w", candidate, err)
			break
		}
		if status >= 200 && status < 300 {
			models, pErr := parseFlexibleModelsJSON(body)
			if pErr != nil {
				lastErr = fmt.Errorf("parse models from %s: %w", candidate, pErr)
				continue
			}
			return dedupeAndSortModels(models), candidate, nil
		}
		lastErr = fmt.Errorf("HTTP %d from %s: %s", status, candidate, strings.TrimSpace(string(body)))
		if status != http.StatusNotFound || idx+1 >= len(candidates) {
			break
		}
	}
	return nil, lastURL, lastErr
}

func fetchJSONEndpoint(ctx context.Context, httpClient *http.Client, targetURL, apiKey string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProbeBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func parseFlexibleModelsJSON(raw []byte) ([]ProviderModelInfo, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty models response")
	}

	type wireModel struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		OwnedBy     string `json:"owned_by"`
	}

	var items []wireModel
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, err
		}
	} else {
		var envelope struct {
			Data   jsontext.Value `json:"data"`
			Models jsontext.Value `json:"models"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil {
			return nil, err
		}
		rawList := envelope.Data
		if len(bytes.TrimSpace(rawList)) == 0 || bytes.Equal(bytes.TrimSpace(rawList), []byte("null")) {
			rawList = envelope.Models
		}
		if len(bytes.TrimSpace(rawList)) == 0 || bytes.Equal(bytes.TrimSpace(rawList), []byte("null")) {
			return []ProviderModelInfo{}, nil
		}
		if err := json.Unmarshal(rawList, &items); err != nil {
			return nil, err
		}
	}

	out := make([]ProviderModelInfo, 0, len(items))
	for _, it := range items {
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = strings.TrimPrefix(strings.TrimSpace(it.Name), "models/")
		}
		if id == "" {
			continue
		}
		display := strings.TrimSpace(it.DisplayName)
		if display == "" && it.Name != "" && it.Name != id {
			display = strings.TrimSpace(it.Name)
		}
		out = append(out, ProviderModelInfo{
			ID:          id,
			DisplayName: display,
			OwnedBy:     strings.TrimSpace(it.OwnedBy),
			Kind:        classifyModelKind(id),
		})
		if len(out) >= maxDiscoveredModels {
			break
		}
	}
	return out, nil
}

func dedupeAndSortModels(in []ProviderModelInfo) []ProviderModelInfo {
	seen := make(map[string]struct{}, len(in))
	out := make([]ProviderModelInfo, 0, len(in))
	for _, m := range in {
		if m.ID == "" {
			continue
		}
		if _, exists := seen[m.ID]; exists {
			continue
		}
		seen[m.ID] = struct{}{}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b ProviderModelInfo) int {
		return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
	})
	return out
}

func classifyModelKind(id string) string {
	low := strings.ToLower(id)
	if strings.Contains(low, "embed") || strings.Contains(low, "bge-") || strings.Contains(low, "rerank") {
		return modelKindEmbedding
	}
	return modelKindChat
}

func isDeprecatedGeminiModelID(id string) bool {
	low := strings.ToLower(strings.TrimSpace(id))
	return strings.HasPrefix(low, "gemini-1.0") ||
		strings.HasPrefix(low, "gemini-1.5") ||
		strings.HasPrefix(low, "gemini-2.0") ||
		strings.HasPrefix(low, "gemini-2.5") ||
		strings.HasPrefix(low, "gemini-4-argon")
}

func displayEndpointForTarget(t resolvedProbeTarget) string {
	if t.baseURL != "" {
		return t.baseURL
	}
	switch t.providerType {
	case providerGemini:
		return "https://generativelanguage.googleapis.com"
	case providerOpenAI:
		return "https://api.openai.com/v1"
	case providerAnthropic:
		return "https://api.anthropic.com"
	case providerOllama:
		return defaultOllamaBaseURL
	default:
		return t.baseURL
	}
}

func (r *Registry) providerHTTPClient(providerType string, timeout time.Duration) *http.Client {
	client, _ := r.acquireProviderHTTPClient(providerType, timeout)
	return client
}

func (r *Registry) acquireProviderHTTPClient(providerType string, timeout time.Duration) (*http.Client, func()) {
	r.mu.RLock()
	custom := r.probeHTTPClient
	r.mu.RUnlock()
	if custom != nil {
		return custom, func() {}
	}
	allowLocal := providerType == providerOllama || providerType == providerOpenAICompatible
	client := newHardenedProviderHTTPClient(allowLocal, timeout)
	return client, client.CloseIdleConnections
}

func newHardenedProviderHTTPClient(allowLocal bool, timeout time.Duration) *http.Client {
	resolver := net.DefaultResolver
	transport := &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid endpoint address: %w", err)
			}
			var addrs []netip.Addr
			if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
				addrs = []netip.Addr{ip}
			} else {
				addrs, err = resolver.LookupNetIP(ctx, "ip", host)
				if err != nil {
					return nil, fmt.Errorf("dns lookup failed: %w", err)
				}
			}
			if len(addrs) == 0 {
				return nil, errors.New("dns lookup returned no addresses")
			}

			ipv4 := make([]netip.Addr, 0, len(addrs))
			ipv6 := make([]netip.Addr, 0, len(addrs))
			for _, raw := range addrs {
				ip := raw.Unmap()
				if isForbiddenMetadataOrLinkLocal(ip) {
					return nil, fmt.Errorf("%w: blocked metadata or link-local IP %s", netguard.ErrDisallowedIP, ip)
				}
				if !allowLocal && netguard.IsDisallowedAddr(ip) {
					return nil, fmt.Errorf("%w: blocked private IP %s", netguard.ErrDisallowedIP, ip)
				}
				if ip.Is4() {
					ipv4 = append(ipv4, ip)
				} else {
					ipv6 = append(ipv6, ip)
				}
			}
			ordered := make([]netip.Addr, 0, len(ipv4)+len(ipv6))
			ordered = append(ordered, ipv4...)
			ordered = append(ordered, ipv6...)
			dialer := &net.Dialer{Timeout: providerPerIPTimeout, KeepAlive: 30 * time.Second}
			var lastErr error
			for i, ip := range ordered {
				dialCtx := ctx
				var cancel context.CancelFunc
				if i < len(ordered)-1 {
					dialCtx, cancel = context.WithTimeout(ctx, providerPerIPTimeout)
				}
				conn, dialErr := dialer.DialContext(dialCtx, network, net.JoinHostPort(ip.String(), port))
				if cancel != nil {
					cancel()
				}
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: &maxBodyRoundTripper{base: transport, maxBytes: maxProviderResponseSize},
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type maxBodyRoundTripper struct {
	base     http.RoundTripper
	maxBytes int64
}

func (rt *maxBodyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.base.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return resp, err
	}
	if resp.ContentLength > rt.maxBytes {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("provider response exceeds %d bytes", rt.maxBytes)
	}
	resp.Body = &boundedBodyReadCloser{
		rc:        resp.Body,
		remaining: rt.maxBytes,
		limit:     rt.maxBytes,
	}
	return resp, nil
}

type boundedBodyReadCloser struct {
	rc        io.ReadCloser
	remaining int64
	limit     int64
}

func (b *boundedBodyReadCloser) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		var probe [1]byte
		n, err := b.rc.Read(probe[:])
		if n > 0 {
			return 0, fmt.Errorf("provider response exceeds %d bytes", b.limit)
		}
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.rc.Read(p)
	b.remaining -= int64(n)
	return n, err
}

func (b *boundedBodyReadCloser) Close() error {
	return b.rc.Close()
}

func sameProviderOrigin(providerType, oldURL, newURL string) bool {
	norm := func(raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			switch providerType {
			case providerGemini:
				return "https://generativelanguage.googleapis.com"
			case providerOpenAI:
				return "https://api.openai.com"
			case providerAnthropic:
				return "https://api.anthropic.com"
			case providerOllama:
				return "http://127.0.0.1:11434"
			default:
				return ""
			}
		}
		u, err := url.Parse(trimmed)
		if err != nil {
			return trimmed
		}
		return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	}
	return norm(oldURL) == norm(newURL)
}

func isForbiddenMetadataOrLinkLocal(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	s := ip.String()
	return s == "fd00:ec2::254" || s == "100.100.100.200"
}
