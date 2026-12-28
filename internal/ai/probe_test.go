package ai

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"vazy/internal/storage"
)

func newProbeTestRegistry(t *testing.T, cli *http.Client) *Registry {
	t.Helper()
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 41)
	}
	vault, err := storage.NewVault(db, masterKey)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	reg, err := NewRegistry(t.Context(), db, vault, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if cli != nil {
		reg.SetProbeHTTPClient(cli)
	}
	return reg
}

func TestFetchProviderModelsAndTestConnectionOpenAICompatible(t *testing.T) {
	t.Parallel()

	testToken := "bearer-test-fixture-9999"
	var sawMaxTokensFallback atomic.Bool
	var completionCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid key ` + testToken + `"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5.5","owned_by":"openai"},{"id":"text-embedding-3-small","owned_by":"openai"},{"id":"gpt-5.5","owned_by":"openai"}]}`))
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			completionCalls.Add(1)
			if strings.Contains(string(body), `"max_completion_tokens"`) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: max_completion_tokens"}}`))
				return
			}
			if strings.Contains(string(body), `"max_tokens"`) {
				sawMaxTokensFallback.Store(true)
			}
			raw, _ := json.Marshal(map[string]any{
				"id":      "cmpl-1",
				"object":  "chat.completion",
				"created": 1700000000,
				"model":   "gpt-5.5",
				"choices": []map[string]any{{
					"index":         0,
					"finish_reason": "stop",
					"message":       map[string]any{"role": "assistant", "content": "OK"},
				}},
			})
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	reg := newProbeTestRegistry(t, srv.Client())

	// 1. Fetch models with trailing /chat/completions stripped & /v1/models fallback tested.
	modelsRes, err := reg.FetchProviderModels(t.Context(), ProviderProbeInput{
		ProviderType: providerOpenAICompatible,
		BaseURL:      srv.URL + "/chat/completions",
		APIKey:       testToken,
	})
	if err != nil {
		t.Fatalf("FetchProviderModels: %v", err)
	}
	if !modelsRes.OK || len(modelsRes.Models) != 2 {
		t.Fatalf("expected 2 deduplicated models, got %+v", modelsRes)
	}
	if modelsRes.Models[0].ID != "gpt-5.5" || modelsRes.Models[0].Kind != modelKindChat {
		t.Fatalf("unexpected model[0]: %+v", modelsRes.Models[0])
	}
	if modelsRes.Models[1].ID != "text-embedding-3-small" || modelsRes.Models[1].Kind != modelKindEmbedding {
		t.Fatalf("unexpected model[1]: %+v", modelsRes.Models[1])
	}

	// 2. Test connection verifies actual chat completion AND triggers max_completion_tokens -> max_tokens fallback.
	testRes, err := reg.TestProviderConnection(t.Context(), ProviderProbeInput{
		ProviderType:  providerOpenAICompatible,
		BaseURL:       srv.URL + "/v1",
		APIKey:        testToken,
		ReasonerModel: "gpt-5.5",
	})
	if err != nil {
		t.Fatalf("TestProviderConnection: %v", err)
	}
	if !testRes.OK || testRes.ReplyPreview != "OK" || testRes.ModelsCount != 2 {
		t.Fatalf("unexpected TestProviderConnection result: %+v", testRes)
	}
	if !sawMaxTokensFallback.Load() || completionCalls.Load() != 2 {
		t.Fatalf("expected max_tokens fallback retry (calls=%d, fallback=%v)", completionCalls.Load(), sawMaxTokensFallback.Load())
	}

	// 3. Invalid key surfaces OK=false and NEVER leaks the caller's token.
	wrongToken := "wrong-bearer-fixture-value"
	badRes, err := reg.TestProviderConnection(t.Context(), ProviderProbeInput{
		ProviderType:  providerOpenAICompatible,
		BaseURL:       srv.URL + "/v1",
		APIKey:        wrongToken,
		ReasonerModel: "gpt-5.5",
	})
	if err != nil {
		t.Fatalf("TestProviderConnection(bad key): %v", err)
	}
	if badRes.OK {
		t.Fatalf("expected OK=false for wrong API key, got %+v", badRes)
	}
	if strings.Contains(badRes.Message, wrongToken) {
		t.Fatalf("API key leaked in error message: %q", badRes.Message)
	}

	// 4. Stored Vault API key is reused when probing an existing saved provider without resending api_key.
	created, err := reg.CreateOpenAICompatibleProvider(t.Context(), ProviderCreateInput{
		DisplayName:   "Test Gateway",
		BaseURL:       srv.URL + "/v1",
		TriageModel:   "gpt-5.5",
		ReasonerModel: "gpt-5.5",
		APIKey:        testToken,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("CreateOpenAICompatibleProvider: %v", err)
	}
	savedRes, err := reg.FetchProviderModels(t.Context(), ProviderProbeInput{
		ProviderID: created.ID,
	})
	if err != nil || !savedRes.OK || len(savedRes.Models) != 2 {
		t.Fatalf("FetchProviderModels(saved provider) failed: res=%+v err=%v", savedRes, err)
	}

	// 5. Cloud metadata IP SSRF is strictly rejected.
	if _, err := reg.FetchProviderModels(t.Context(), ProviderProbeInput{
		ProviderType: providerOpenAICompatible,
		BaseURL:      "http://169.254.169.254/latest",
	}); !errors.Is(err, ErrInvalidProvider) {
		t.Fatalf("expected ErrInvalidProvider for link-local metadata URL, got %v", err)
	}
}

func TestFetchProviderModelsOllama(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen3:14b"},{"name":"nomic-embed-text:latest"}]}`))
	}))
	defer srv.Close()

	reg := newProbeTestRegistry(t, srv.Client())
	res, err := reg.FetchProviderModels(t.Context(), ProviderProbeInput{
		ProviderType: providerOllama,
		BaseURL:      srv.URL,
	})
	if err != nil {
		t.Fatalf("FetchProviderModels(ollama): %v", err)
	}
	if !res.OK || len(res.Models) != 2 {
		t.Fatalf("expected 2 ollama models, got %+v", res)
	}
	if res.Models[0].ID != "nomic-embed-text:latest" || res.Models[0].Kind != modelKindEmbedding {
		t.Fatalf("unexpected ollama model[0]: %+v", res.Models[0])
	}
}
