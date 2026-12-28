package server

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const maxPreloadedStaticBytes = 32 << 20 // 32 MiB ceiling for in-memory asset cache

//go:embed all:webdist
var embeddedWebDist embed.FS

// EmbeddedWebDist returns the sub-filesystem rooted at webdist/.
func EmbeddedWebDist() (fs.FS, error) {
	return fs.Sub(embeddedWebDist, "webdist")
}

type cachedStaticVariant struct {
	data          []byte
	contentLength string
	etag          string
}

type cachedStaticAsset struct {
	contentType  string
	cacheControl string
	raw          *cachedStaticVariant
	br           *cachedStaticVariant
	gz           *cachedStaticVariant
}

// SPAHandler serves pre-compressed (.br / .gz) static assets with precomputed strong ETags
// and falls back to index.html for extensionless client-side SPA routes while enforcing strict CSP headers.
type SPAHandler struct {
	fsys    fs.FS
	headers *HeaderPolicy
	cache   map[string]*cachedStaticAsset
	isHTTPS func(*http.Request) bool
}

// SetHTTPSDetector configures how SPAHandler determines whether a request arrived over HTTPS
// (used to emit wss:// vs ws:// in dynamic connect-src when VAZY_ALLOWED_ORIGINS is unset).
func (h *SPAHandler) SetHTTPSDetector(fn func(*http.Request) bool) {
	h.isHTTPS = fn
}

func (h *SPAHandler) isHTTPSRequest(r *http.Request) bool {
	if h.isHTTPS != nil {
		return h.isHTTPS(r)
	}
	return r != nil && r.TLS != nil
}

// NewSPAHandler constructs an SPAHandler backed by fsys (defaulting to EmbeddedWebDist if nil).
// Assets within maxPreloadedStaticBytes are pre-indexed once at startup for zero-allocation serving and instant 304 responses.
func NewSPAHandler(fsys fs.FS, headers *HeaderPolicy) (*SPAHandler, error) {
	if fsys == nil {
		sub, err := EmbeddedWebDist()
		if err != nil {
			return nil, err
		}
		fsys = sub
	}
	h := &SPAHandler{
		fsys:    fsys,
		headers: headers,
		cache:   preloadStaticAssets(fsys),
	}
	return h, nil
}

func preloadStaticAssets(fsys fs.FS) map[string]*cachedStaticAsset {
	assets := make(map[string]*cachedStaticAsset)
	var totalBytes int64
	overflow := false

	walkErr := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || overflow {
			return nil
		}
		clean := strings.TrimPrefix(path.Clean("/"+p), "/")
		if clean == "" || isForbiddenStaticPath(clean) {
			return nil
		}
		basePath := clean
		kind := "raw"
		if trimmed, ok := strings.CutSuffix(clean, ".br"); ok {
			basePath = trimmed
			kind = "br"
		} else if trimmed, ok := strings.CutSuffix(clean, ".gz"); ok {
			basePath = trimmed
			kind = "gz"
		}
		if basePath == "" || isForbiddenStaticPath(basePath) {
			return nil
		}

		data, readErr := fs.ReadFile(fsys, clean)
		if readErr != nil {
			return readErr
		}
		totalBytes += int64(len(data))
		if totalBytes > maxPreloadedStaticBytes {
			overflow = true
			return fs.SkipAll
		}

		entry := assets[basePath]
		if entry == nil {
			cacheControl := "no-cache"
			if strings.HasPrefix(basePath, "assets/") {
				cacheControl = "public, max-age=31536000, immutable"
			}
			entry = &cachedStaticAsset{
				contentType:  detectStaticMIME(basePath),
				cacheControl: cacheControl,
			}
			assets[basePath] = entry
		}

		sum := sha256.Sum256(data)
		variant := &cachedStaticVariant{
			data:          data,
			contentLength: strconv.Itoa(len(data)),
			etag:          `"` + hex.EncodeToString(sum[:8]) + "-" + kind + `"`,
		}
		switch kind {
		case "br":
			entry.br = variant
		case "gz":
			entry.gz = variant
		default:
			entry.raw = variant
		}
		return nil
	})

	if overflow || walkErr != nil {
		return nil
	}
	return assets
}

func (h *SPAHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	isHTTPS := h.isHTTPSRequest(r)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		w.Header().Set("Allow", "GET, HEAD")
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	reqPath := path.Clean("/" + r.URL.Path)
	relPath := strings.TrimPrefix(reqPath, "/")
	if relPath == "" {
		relPath = "index.html"
	}

	// Prevent serving directory listings, dotfiles, precompressed sidecar files directly, or Cloudflare edge config files.
	if isForbiddenStaticPath(relPath) || isPrecompressedVariantPath(relPath) {
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}

	if h.cache != nil {
		if asset, ok := h.cache[relPath]; ok && asset.hasAnyVariant() {
			h.serveCachedAsset(w, r, asset)
			return
		}
		if path.Ext(relPath) != "" {
			h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		if indexAsset, ok := h.cache["index.html"]; ok && indexAsset.hasAnyVariant() {
			h.serveCachedAsset(w, r, indexAsset)
			return
		}
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}

	if info, err := fs.Stat(h.fsys, relPath); err == nil && !info.IsDir() {
		h.serveFile(w, r, relPath)
		return
	}

	// Missing file with an extension -> 404 (do not mask missing JS/CSS chunks with index.html).
	if path.Ext(relPath) != "" {
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}

	// Extensionless SPA route -> index.html fallback with no-cache.
	h.serveFile(w, r, "index.html")
}

func (a *cachedStaticAsset) hasAnyVariant() bool {
	return a.raw != nil || a.br != nil || a.gz != nil
}

func (h *SPAHandler) serveCachedAsset(w http.ResponseWriter, r *http.Request, asset *cachedStaticAsset) {
	isHTTPS := h.isHTTPSRequest(r)
	ae := r.Header.Get("Accept-Encoding")
	var variant *cachedStaticVariant
	encoding := ""

	switch {
	case asset.br != nil && acceptsEncoding(ae, "br"):
		variant = asset.br
		encoding = "br"
	case asset.gz != nil && acceptsEncoding(ae, "gzip"):
		variant = asset.gz
		encoding = "gzip"
	case asset.raw != nil:
		variant = asset.raw
	default:
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		http.NotFound(w, r)
		return
	}

	h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, true)
	hdr := w.Header()
	hdr.Set("Content-Type", asset.contentType)
	if encoding != "" {
		hdr.Set("Content-Encoding", encoding)
	}
	hdr.Set("Cache-Control", asset.cacheControl)
	hdr.Set("ETag", variant.etag)

	if etagMatches(r.Header.Get("If-None-Match"), variant.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	hdr.Set("Content-Length", variant.contentLength)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(variant.data)
	}
}

func (h *SPAHandler) serveFile(w http.ResponseWriter, r *http.Request, relPath string) {
	isHTTPS := h.isHTTPSRequest(r)
	// Determine MIME type strictly from the UNCOMPRESSED filename BEFORE .br/.gz selection.
	contentType := detectStaticMIME(relPath)

	chosenPath := relPath
	encoding := ""
	ae := r.Header.Get("Accept-Encoding")
	if acceptsEncoding(ae, "br") {
		if info, err := fs.Stat(h.fsys, relPath+".br"); err == nil && !info.IsDir() {
			chosenPath = relPath + ".br"
			encoding = "br"
		}
	}
	if encoding == "" && acceptsEncoding(ae, "gzip") {
		if info, err := fs.Stat(h.fsys, relPath+".gz"); err == nil && !info.IsDir() {
			chosenPath = relPath + ".gz"
			encoding = "gzip"
		}
	}

	f, err := h.fsys.Open(chosenPath)
	if err != nil {
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(f)
	if err != nil {
		h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, false)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	h.headers.ApplySecurityHeadersForRequest(w, r, isHTTPS, true)
	w.Header().Set("Content-Type", contentType)
	if encoding != "" {
		w.Header().Set("Content-Encoding", encoding)
	}
	if strings.HasPrefix(relPath, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	for candidate := range strings.SplitSeq(ifNoneMatch, ",") {
		tag := strings.TrimSpace(candidate)
		if tag == "*" || tag == etag || strings.TrimPrefix(tag, "W/") == etag {
			return true
		}
	}
	return false
}

func detectStaticMIME(relPath string) string {
	ext := strings.ToLower(path.Ext(relPath))
	switch ext {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	default:
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt
		}
		return "application/octet-stream"
	}
}

func isPrecompressedVariantPath(relPath string) bool {
	lower := strings.ToLower(relPath)
	return strings.HasSuffix(lower, ".br") || strings.HasSuffix(lower, ".gz")
}

func isForbiddenStaticPath(relPath string) bool {
	if strings.Contains(relPath, "..") {
		return true
	}
	for seg := range strings.SplitSeq(relPath, "/") {
		if strings.HasPrefix(seg, ".") || seg == "_headers" || seg == "_redirects" {
			return true
		}
	}
	return false
}

func acceptsEncoding(headerVal, target string) bool {
	if headerVal == "" {
		return false
	}
	for part := range strings.SplitSeq(headerVal, ",") {
		enc, rest, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(enc), target) {
			continue
		}
		if !hasParams {
			return true
		}
		q := 1.0
		for param := range strings.SplitSeq(rest, ";") {
			k, v, ok := strings.Cut(param, "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = parsed
				}
			}
		}
		if q > 0 {
			return true
		}
	}
	return false
}
