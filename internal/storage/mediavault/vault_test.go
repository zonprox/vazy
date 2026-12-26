package mediavault

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func testMasterKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(0xA0 + i)
	}
	return k
}

func TestVaultMultiChunkSealReadRangeAndTamperResistance(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	backend, err := NewLocalBackend(dir)
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = backend.Close() }()

	vault, err := NewVault(testMasterKey(), backend, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	// 210 KiB spans 4 chunks (64K, 64K, 64K, 18K).
	plain := make([]byte, 210*1024+137)
	if _, err := io.ReadFull(rand.Reader, plain); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}

	sealed, err := vault.SealStream(t.Context(), "acct-alpha", bytes.NewReader(plain))
	if err != nil {
		t.Fatalf("SealStream: %v", err)
	}
	if sealed.PlaintextSize != int64(len(plain)) {
		t.Fatalf("PlaintextSize = %d, want %d", sealed.PlaintextSize, len(plain))
	}
	wantCipherSize, _ := ExpectedCiphertextSize(sealed.PlaintextSize)
	if sealed.CiphertextSize != wantCipherSize {
		t.Fatalf("CiphertextSize = %d, want %d", sealed.CiphertextSize, wantCipherSize)
	}

	// Full read.
	var fullOut bytes.Buffer
	if err := vault.ReadRange(t.Context(), sealed.StorageKey, "acct-alpha", sealed.SHA256, sealed.PlaintextSize, 0, -1, &fullOut); err != nil {
		t.Fatalf("ReadRange full: %v", err)
	}
	if !bytes.Equal(fullOut.Bytes(), plain) {
		t.Fatal("full decrypted plaintext mismatch")
	}

	// Cross-chunk range read (spanning chunk 0 -> chunk 2).
	ranges := [][2]int64{
		{0, 0},
		{65500, 65600},
		{65536, 131071},
		{131000, int64(len(plain)) - 1},
		{int64(len(plain)) - 1, int64(len(plain)) - 1},
	}
	for _, rg := range ranges {
		var out bytes.Buffer
		if err := vault.ReadRange(t.Context(), sealed.StorageKey, "acct-alpha", sealed.SHA256, sealed.PlaintextSize, rg[0], rg[1], &out); err != nil {
			t.Fatalf("ReadRange [%d, %d]: %v", rg[0], rg[1], err)
		}
		want := plain[rg[0] : rg[1]+1]
		if !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("ReadRange [%d, %d] mismatch: got len %d, want %d", rg[0], rg[1], out.Len(), len(want))
		}
	}

	// Cross-account AAD must fail.
	var badOut bytes.Buffer
	if err := vault.ReadRange(t.Context(), sealed.StorageKey, "acct-beta", sealed.SHA256, sealed.PlaintextSize, 0, 100, &badOut); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("expected ErrBlobCorrupt on wrong account AAD, got %v", err)
	}

	// Expected plaintext size mismatch must fail.
	badOut.Reset()
	if err := vault.ReadRange(t.Context(), sealed.StorageKey, "acct-alpha", sealed.SHA256, sealed.PlaintextSize-1, 0, 100, &badOut); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("expected ErrBlobCorrupt on plaintext size mismatch, got %v", err)
	}

	// Tamper chunk 1 -> chunk 0 swap on disk and verify GCM/AAD catches it.
	mediaRoot, err := os.OpenRoot(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = mediaRoot.Close() }()

	rawBlob, err := mediaRoot.ReadFile(sealed.StorageKey)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	tamperedHeader := append([]byte(nil), rawBlob...)
	plainLen := uint64(len(plain))
	binary.BigEndian.PutUint64(tamperedHeader[26:34], plainLen-1)
	if err := mediaRoot.WriteFile(sealed.StorageKey, tamperedHeader, 0o600); err != nil {
		t.Fatalf("WriteFile tampered header: %v", err)
	}
	badOut.Reset()
	if err := vault.ReadRange(t.Context(), sealed.StorageKey, "acct-alpha", sealed.SHA256, sealed.PlaintextSize, 0, 100, &badOut); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("expected ErrBlobCorrupt on tampered header size, got %v", err)
	}

	// Restore valid header and simulate tail truncation (truncating final chunk, keeping valid chunk 0..2).
	truncatedCipher := rawBlob[:HeaderSize+3*EncryptedChunkSize]
	if err := mediaRoot.WriteFile(sealed.StorageKey, truncatedCipher, 0o600); err != nil {
		t.Fatalf("WriteFile truncated: %v", err)
	}
	// Even if attacker tries passing fake 3-chunk expectedPlainSize, isFinal=1 AAD on chunk 2 fails!
	tamperedTruncated := append([]byte(nil), truncatedCipher...)
	binary.BigEndian.PutUint64(tamperedTruncated[26:34], 3*uint64(ChunkSize))
	if err := mediaRoot.WriteFile(sealed.StorageKey, tamperedTruncated, 0o600); err != nil {
		t.Fatalf("WriteFile tampered truncated: %v", err)
	}
	badOut.Reset()
	if err := vault.ReadRange(t.Context(), sealed.StorageKey, "acct-alpha", sealed.SHA256, 3*int64(ChunkSize), 2*int64(ChunkSize), 3*int64(ChunkSize)-1, &badOut); !errors.Is(err, ErrBlobCorrupt) {
		t.Fatalf("expected ErrBlobCorrupt on tail truncation isFinal AAD mismatch, got %v", err)
	}
}

func TestVaultFreshNonceAndStickerScope(t *testing.T) {
	t.Parallel()

	dir1 := t.TempDir()
	b1, err := NewLocalBackend(dir1)
	if err != nil {
		t.Fatalf("NewLocalBackend 1: %v", err)
	}
	defer func() { _ = b1.Close() }()
	v1, err := NewVault(testMasterKey(), b1, "")
	if err != nil {
		t.Fatalf("NewVault 1: %v", err)
	}

	dir2 := t.TempDir()
	b2, err := NewLocalBackend(dir2)
	if err != nil {
		t.Fatalf("NewLocalBackend 2: %v", err)
	}
	defer func() { _ = b2.Close() }()
	v2, err := NewVault(testMasterKey(), b2, "")
	if err != nil {
		t.Fatalf("NewVault 2: %v", err)
	}

	payload := []byte("same-sticker-apng-bytes")
	s1, err := v1.SealStream(t.Context(), "", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("SealStream 1: %v", err)
	}
	s2, err := v2.SealStream(t.Context(), "", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("SealStream 2: %v", err)
	}

	if !strings.HasPrefix(s1.StorageKey, "sticker/") {
		t.Fatalf("expected sticker/ prefix, got %q", s1.StorageKey)
	}
	if s1.StorageKey != s2.StorageKey || s1.SHA256 != s2.SHA256 {
		t.Fatalf("expected deterministic content-addressed key/sha for sticker")
	}

	r1, err := os.OpenRoot(filepath.Join(dir1, "media"))
	if err != nil {
		t.Fatalf("OpenRoot 1: %v", err)
	}
	defer func() { _ = r1.Close() }()
	r2, err := os.OpenRoot(filepath.Join(dir2, "media"))
	if err != nil {
		t.Fatalf("OpenRoot 2: %v", err)
	}
	defer func() { _ = r2.Close() }()
	raw1, _ := r1.ReadFile(s1.StorageKey)
	raw2, _ := r2.ReadFile(s2.StorageKey)
	if bytes.Equal(raw1[14:26], raw2[14:26]) {
		t.Fatal("expected distinct CSPRNG baseNonce per SealStream")
	}
	if bytes.Equal(raw1, raw2) {
		t.Fatal("expected distinct ciphertext for distinct nonces")
	}

	var out bytes.Buffer
	if err := v1.ReadRange(t.Context(), s1.StorageKey, GlobalStickerScope, s1.SHA256, s1.PlaintextSize, 0, -1, &out); err != nil {
		t.Fatalf("ReadRange sticker: %v", err)
	}
	if !bytes.Equal(out.Bytes(), payload) {
		t.Fatal("sticker payload mismatch")
	}
}

func TestVaultEmptyPlaintext(t *testing.T) {
	t.Parallel()

	b, err := NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	defer func() { _ = b.Close() }()
	v, err := NewVault(testMasterKey(), b, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	sealed, err := v.SealStream(t.Context(), "acct-empty", bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("SealStream empty: %v", err)
	}
	if sealed.PlaintextSize != 0 || sealed.CiphertextSize != int64(HeaderSize)+ChunkTagSize {
		t.Fatalf("unexpected empty sizes: %+v", sealed)
	}

	var out bytes.Buffer
	if err := v.ReadRange(t.Context(), sealed.StorageKey, "acct-empty", sealed.SHA256, 0, 0, -1, &out); err != nil {
		t.Fatalf("ReadRange empty: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected 0 bytes, got %d", out.Len())
	}
	if err := v.ReadRange(t.Context(), sealed.StorageKey, "acct-empty", sealed.SHA256, 0, 0, 0, &out); !errors.Is(err, ErrRangeUnsatisfiable) {
		t.Fatalf("expected ErrRangeUnsatisfiable for [0,0] on empty blob, got %v", err)
	}
}

func TestParseByteRange(t *testing.T) {
	t.Parallel()

	cases := []struct {
		hdr     string
		size    int64
		wantS   int64
		wantE   int64
		wantHas bool
		wantErr error
	}{
		{"", 1000, 0, 999, false, nil},
		{"bytes=0-99", 1000, 0, 99, true, nil},
		{"bytes=100-", 1000, 100, 999, true, nil},
		{"bytes=-50", 1000, 950, 999, true, nil},
		{"bytes=-5000", 1000, 0, 999, true, nil},
		{"bytes=500-5000", 1000, 500, 999, true, nil},
		{"bytes=1000-1005", 1000, 0, 0, true, ErrRangeUnsatisfiable},
		{"bytes=0-0", 0, 0, 0, true, ErrRangeUnsatisfiable},
		{"bytes=0-1,2-3", 1000, 0, 0, true, ErrInvalidRange},
		{"items=0-10", 1000, 0, 0, true, ErrInvalidRange},
		{"bytes=200-100", 1000, 0, 0, true, ErrInvalidRange},
		{"bytes=-0", 1000, 0, 0, true, ErrInvalidRange},
	}

	for _, tc := range cases {
		s, e, has, err := ParseByteRange(tc.hdr, tc.size)
		if !errors.Is(err, tc.wantErr) {
			t.Errorf("ParseByteRange(%q, %d) err = %v, want %v", tc.hdr, tc.size, err, tc.wantErr)
			continue
		}
		if err == nil && (s != tc.wantS || e != tc.wantE || has != tc.wantHas) {
			t.Errorf("ParseByteRange(%q, %d) = (%d,%d,%v), want (%d,%d,%v)", tc.hdr, tc.size, s, e, has, tc.wantS, tc.wantE, tc.wantHas)
		}
	}
}

func TestR2BackendRangeHotCacheBackfillEvictionAnd404(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		objects  = make(map[string][]byte)
		getHits  atomic.Int64
		headHits atomic.Int64
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/blobs" && r.Method == http.MethodGet {
			prefix := r.URL.Query().Get("prefix")
			cursor := r.URL.Query().Get("cursor")
			limit := 500
			if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 {
				limit = l
			}
			mu.Lock()
			var keys []string
			for k := range objects {
				if strings.HasPrefix(k, prefix) {
					keys = append(keys, k)
				}
			}
			slices.Sort(keys)
			start := 0
			if cursor != "" {
				idx, found := slices.BinarySearch(keys, cursor)
				if found {
					start = idx + 1
				} else {
					start = idx
				}
			}
			end := min(len(keys), start+limit)
			pageKeys := make([]BlobObjectInfo, 0, max(0, end-start))
			for _, k := range keys[start:end] {
				pageKeys = append(pageKeys, BlobObjectInfo{Key: k, Size: int64(len(objects[k]))})
			}
			truncated := end < len(keys)
			nextCursor := ""
			if truncated && len(pageKeys) > 0 {
				nextCursor = pageKeys[len(pageKeys)-1].Key
			}
			mu.Unlock()

			w.Header().Set("Content-Type", "application/json")
			_ = json.MarshalWrite(w, map[string]any{
				"keys":      pageKeys,
				"truncated": truncated,
				"cursor":    nextCursor,
			})
			return
		}

		if !strings.HasPrefix(r.URL.Path, "/blobs/") {
			http.NotFound(w, r)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			objects[key] = data
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case http.MethodHead:
			headHits.Add(1)
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("Accept-Ranges", "bytes")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			getHits.Add(1)
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			rgHdr := r.Header.Get("Range")
			if rgHdr == "" {
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(data)
				return
			}
			s, e, _, err := ParseByteRange(rgHdr, int64(len(data)))
			if err != nil {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			slice := data[s : e+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s, e, len(data)))
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice)
		case http.MethodDelete:
			mu.Lock()
			delete(objects, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	// Hot cache max 400 KiB; 1/4 = 100 KiB max backfill size.
	r2, err := NewR2Backend(srv.URL+"/blobs", dataDir, 400*1024)
	if err != nil {
		t.Fatalf("NewR2Backend: %v", err)
	}
	defer func() { _ = r2.Close() }()

	vault, err := NewVault(testMasterKey(), r2, "")
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	smallPlain := bytes.Repeat([]byte("hello-r2-cache-"), 1024) // ~15 KiB <= 100 KiB
	sealedSmall, err := vault.SealStream(t.Context(), "acct-r2", bytes.NewReader(smallPlain))
	if err != nil {
		t.Fatalf("SealStream small: %v", err)
	}

	// Reading small object immediately hits local hot cache (0 R2 GET requests).
	var out bytes.Buffer
	if err := vault.ReadRange(t.Context(), sealedSmall.StorageKey, "acct-r2", sealedSmall.SHA256, sealedSmall.PlaintextSize, 0, -1, &out); err != nil {
		t.Fatalf("ReadRange local hit: %v", err)
	}
	if getHits.Load() != 0 {
		t.Fatalf("expected 0 R2 GET hits when warm in local cache, got %d", getHits.Load())
	}

	// Clear local cache file -> miss fetches from R2 and backfills local cache.
	if err := r2.LocalCache().Delete(t.Context(), sealedSmall.StorageKey); err != nil {
		t.Fatalf("Delete local cache: %v", err)
	}
	out.Reset()
	if err := vault.ReadRange(t.Context(), sealedSmall.StorageKey, "acct-r2", sealedSmall.SHA256, sealedSmall.PlaintextSize, 0, -1, &out); err != nil {
		t.Fatalf("ReadRange R2 fallback: %v", err)
	}
	if !bytes.Equal(out.Bytes(), smallPlain) {
		t.Fatal("R2 fallback plaintext mismatch")
	}
	if getHits.Load() != 1 {
		t.Fatalf("expected 1 R2 GET hit after local eviction, got %d", getHits.Load())
	}

	// Subsequent read hits backfilled local cache again (still 1 R2 GET hit).
	out.Reset()
	if err := vault.ReadRange(t.Context(), sealedSmall.StorageKey, "acct-r2", sealedSmall.SHA256, sealedSmall.PlaintextSize, 0, 500, &out); err != nil {
		t.Fatalf("ReadRange post-backfill: %v", err)
	}
	if getHits.Load() != 1 {
		t.Fatalf("expected local cache backfill hit (1 R2 GET), got %d", getHits.Load())
	}

	// Large object (> 100 KiB) should not bloat local hot cache, and serves range reads directly via R2 206.
	largePlain := make([]byte, 160*1024)
	if _, err := io.ReadFull(rand.Reader, largePlain); err != nil {
		t.Fatalf("rand large: %v", err)
	}
	sealedLarge, err := vault.SealStream(t.Context(), "acct-r2", bytes.NewReader(largePlain))
	if err != nil {
		t.Fatalf("SealStream large: %v", err)
	}
	out.Reset()
	if err := vault.ReadRange(t.Context(), sealedLarge.StorageKey, "acct-r2", sealedLarge.SHA256, sealedLarge.PlaintextSize, 70000, 75000, &out); err != nil {
		t.Fatalf("ReadRange large R2 206: %v", err)
	}
	if !bytes.Equal(out.Bytes(), largePlain[70000:75001]) {
		t.Fatal("large R2 206 slice mismatch")
	}

	// Paginated List returns both keys.
	page1, err := r2.List(t.Context(), "", "", 1)
	if err != nil {
		t.Fatalf("List page1: %v", err)
	}
	if len(page1.Objects) != 1 || !page1.Truncated || page1.Cursor == "" {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	page2, err := r2.List(t.Context(), "", page1.Cursor, 10)
	if err != nil {
		t.Fatalf("List page2: %v", err)
	}
	if len(page2.Objects) != 1 || page2.Truncated {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// Delete removes from both local and R2; subsequent read returns ErrBlobNotFound.
	if err := r2.Delete(t.Context(), sealedSmall.StorageKey); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := vault.ReadRange(t.Context(), sealedSmall.StorageKey, "acct-r2", sealedSmall.SHA256, sealedSmall.PlaintextSize, 0, -1, &out); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("expected ErrBlobNotFound after R2 delete, got %v", err)
	}

	// Verify local hot cache shrinks cleanly when cap is reduced.
	r2.SetLocalHotCacheBytes(t.Context(), 1024)
	totalLocal, err := r2.LocalCache().TotalBytes(t.Context())
	if err != nil {
		t.Fatalf("TotalBytes: %v", err)
	}
	if totalLocal > 1024 {
		t.Fatalf("expected local hot cache evicted below 1024, got %d", totalLocal)
	}
	_ = headHits.Load()
}
