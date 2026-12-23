package ai

import (
	"bytes"
	"testing"

	"vazy/internal/storage"
)

func TestRegistryActiveProviderCacheAndInvalidation(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, err := storage.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	vault, err := storage.NewVault(db, bytes.Repeat([]byte{0x7a}, 32))
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}
	reg, err := NewRegistry(ctx, db, vault, "")
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	// Enable Ollama as default (requires no API key, works fully offline).
	if _, err := reg.UpdateProvider(ctx, providerOllama, ProviderUpdateInput{
		BaseURL:        new("http://127.0.0.1:11434"),
		TriageModel:    "llama3.2:3b",
		ReasonerModel:  "qwen2.5:7b",
		EmbeddingModel: new("nomic-embed-text"),
		IsDefault:      true,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("UpdateProvider ollama: %v", err)
	}

	p1, err := reg.ActiveProvider(ctx)
	if err != nil {
		t.Fatalf("ActiveProvider 1: %v", err)
	}
	p2, err := reg.ActiveProvider(ctx)
	if err != nil {
		t.Fatalf("ActiveProvider 2: %v", err)
	}
	if p1 != p2 {
		t.Fatal("expected cached ActiveProvider instance to be reused across calls")
	}

	// Updating provider must invalidate cache and construct a fresh instance.
	if _, err := reg.UpdateProvider(ctx, providerOllama, ProviderUpdateInput{
		BaseURL:        new("http://127.0.0.1:11434"),
		TriageModel:    "llama3.2:1b",
		ReasonerModel:  "qwen2.5:14b",
		EmbeddingModel: new("nomic-embed-text"),
		IsDefault:      true,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("UpdateProvider ollama 2: %v", err)
	}

	p3, err := reg.ActiveProvider(ctx)
	if err != nil {
		t.Fatalf("ActiveProvider 3: %v", err)
	}
	if p3 == p1 {
		t.Fatal("expected UpdateProvider to invalidate cached ActiveProvider instance")
	}
}
