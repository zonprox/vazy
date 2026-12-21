package server

import (
	"embed"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

//go:embed all:webdist
var embeddedWebDist embed.FS

// EmbeddedWebDist returns the sub-filesystem rooted at webdist/.
func EmbeddedWebDist() (fs.FS, error) {
	return fs.Sub(embeddedWebDist, "webdist")
}

// SPAHandler serves pre-compressed (.br / .gz) static assets and falls back to index.html
// for extensionless client-side SPA routes while enforcing strict CSP & cache headers.
type SPAHandler struct {
	fsys    fs.FS
	headers *HeaderPolicy
}

// NewSPAHandler constructs an SPAHandler backed by fsys (defaulting to EmbeddedWebDist if nil).
func NewSPAHandler(fsys fs.FS, headers *HeaderPolicy) (*SPAHandler, error) {
	if fsys == nil {
		sub, err := EmbeddedWebDist()
		if err != nil {
			return nil, err
		}
		fsys = sub
	}
	return &SPAHandler{
		fsys:    fsys,
		headers: headers,
	}, nil
}

func (h *SPAHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.headers.ApplySecurityHeaders(w, false)
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	reqPath := path.Clean("/" + r.URL.Path)
	relPath := strings.TrimPrefix(reqPath, "/")
	if relPath == "" {
		relPath = "index.html"
	}

	// Prevent serving directory listings, dotfiles, or Cloudflare edge config files.
	if isForbiddenStaticPath(relPath) {
		h.headers.ApplySecurityHeaders(w, false)
		http.NotFound(w, r)
		return
	}

	if info, err := fs.Stat(h.fsys, relPath); err == nil && !info.IsDir() {
		h.serveFile(w, r, relPath)
		return
	}

	// Missing file with an extension -> 404 (do not mask missing JS/CSS chunks with index.html).
	if path.Ext(relPath) != "" {
		h.headers.ApplySecurityHeaders(w, false)
		http.NotFound(w, r)
		return
	}

	// Extensionless SPA route -> index.html fallback with no-cache.
	h.serveFile(w, r, "index.html")
}

func (h *SPAHandler) serveFile(w http.ResponseWriter, r *http.Request, relPath string) {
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
		h.headers.ApplySecurityHeaders(w, false)
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(f)
	if err != nil {
		h.headers.ApplySecurityHeaders(w, false)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	h.headers.ApplySecurityHeaders(w, true)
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
	for part := range strings.SplitSeq(headerVal, ",") {
		fields := strings.Split(part, ";")
		enc := strings.TrimSpace(fields[0])
		if !strings.EqualFold(enc, target) {
			continue
		}
		q := 1.0
		for _, param := range fields[1:] {
			kv := strings.SplitN(strings.TrimSpace(param), "=", 2)
			if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64); err == nil {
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
