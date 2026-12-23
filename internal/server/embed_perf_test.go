package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"vazy/internal/ai"
)

func TestSPAHandlerETagAndNotModified(t *testing.T) {
	t.Parallel()

	indexBody := []byte(`<!doctype html><html><head><title>Vazy</title></head><body>ok</body></html>`)
	fsys := fstest.MapFS{
		"index.html":    {Data: indexBody},
		"index.html.br": {Data: []byte("brotli-bytes")},
	}
	headers := NewHeaderPolicy([]string{"http://127.0.0.1:8080"}, indexBody, false)
	spa, err := NewSPAHandler(fsys, headers)
	if err != nil {
		t.Fatalf("NewSPAHandler: %v", err)
	}

	req1 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/inbox", nil)
	req1.Header.Set("Accept-Encoding", "gzip, br")
	rec1 := httptest.NewRecorder()
	spa.ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", rec1.Code)
	}
	if rec1.Header().Get("Content-Encoding") != "br" {
		t.Fatalf("Content-Encoding = %q, want br", rec1.Header().Get("Content-Encoding"))
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected non-empty ETag header")
	}

	req2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/inbox", nil)
	req2.Header.Set("Accept-Encoding", "gzip, br")
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	spa.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("304 body length = %d, want 0", rec2.Body.Len())
	}

	// Direct requests to precompressed sidecar files must always return 404.
	reqSidecar := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/index.html.br", nil)
	recSidecar := httptest.NewRecorder()
	spa.ServeHTTP(recSidecar, reqSidecar)
	if recSidecar.Code != http.StatusNotFound {
		t.Fatalf("direct .br status = %d, want 404", recSidecar.Code)
	}
}

func BenchmarkWSHubBroadcastZeroClients(b *testing.B) {
	hub := NewWSHub(nil)
	ev := ai.RealtimeEvent{
		Type:      "zalo.message",
		AccountID: "acct-1",
		Payload:   map[string]any{"msg_id": "123", "text": "hello"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		hub.Broadcast(ev)
	}
}

func BenchmarkSPAHandlerCached304(b *testing.B) {
	indexBody := []byte(`<!doctype html><html><head><title>Vazy</title></head><body>ok</body></html>`)
	fsys := fstest.MapFS{
		"index.html":    {Data: indexBody},
		"index.html.br": {Data: []byte("brotli-bytes")},
	}
	headers := NewHeaderPolicy([]string{"http://127.0.0.1:8080"}, indexBody, false)
	spa, err := NewSPAHandler(fsys, headers)
	if err != nil {
		b.Fatalf("NewSPAHandler: %v", err)
	}
	probeReq := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/", nil)
	probeReq.Header.Set("Accept-Encoding", "br")
	probeRec := httptest.NewRecorder()
	spa.ServeHTTP(probeRec, probeReq)
	etag := probeRec.Header().Get("ETag")

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequestWithContext(b.Context(), http.MethodGet, "/", nil)
		req.Header.Set("Accept-Encoding", "br")
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		spa.ServeHTTP(rec, req)
	}
}
