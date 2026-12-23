package server

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"vazy/internal/netguard"
	"vazy/internal/zalo"
)

const (
	mediaProxySalt           = "vazy-media-proxy-v1"
	mediaProxyInfo           = "media-proxy-hmac"
	mediaProxyDefaultTTL     = 15 * time.Minute
	mediaProxyExpBucket      = 5 * time.Minute
	mediaProxyMaxBytes       = 25 << 20 // 25 MiB default
	mediaProxyRangeBytes     = 50 << 20 // 50 MiB range streaming
	mediaCacheMaxEntries     = 1024
	mediaCacheMaxObjectBytes = 2 << 20  // 2 MiB ceiling per cached avatar/animated sticker/thumbnail
	mediaCacheMaxTotalBytes  = 48 << 20 // 48 MiB total in-memory media cache ceiling
	mediaCacheTTL            = 15 * time.Minute
	stickerSpriteProbeTime   = 4 * time.Second
)

type cachedMediaObject struct {
	data      []byte
	mime      string
	expiresAt time.Time
}

type mediaProxyCache struct {
	mu         sync.RWMutex
	entries    map[string]cachedMediaObject
	totalBytes int64
	sf         singleflight.Group
}

func newMediaProxyCache() *mediaProxyCache {
	return &mediaProxyCache{
		entries: make(map[string]cachedMediaObject),
	}
}

func (c *mediaProxyCache) get(key string, now time.Time) (cachedMediaObject, bool) {
	if c == nil {
		return cachedMediaObject{}, false
	}
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || !now.Before(entry.expiresAt) {
		return cachedMediaObject{}, false
	}
	return entry, true
}

func (c *mediaProxyCache) set(key string, data []byte, mimeType string, now time.Time) {
	if c == nil || len(data) == 0 || len(data) > mediaCacheMaxObjectBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.entries[key]; ok {
		c.totalBytes -= int64(len(existing.data))
		delete(c.entries, key)
	}
	if len(c.entries) >= mediaCacheMaxEntries || c.totalBytes+int64(len(data)) > mediaCacheMaxTotalBytes {
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				c.totalBytes -= int64(len(v.data))
				delete(c.entries, k)
			}
		}
		for len(c.entries) >= mediaCacheMaxEntries || (len(c.entries) > 0 && c.totalBytes+int64(len(data)) > mediaCacheMaxTotalBytes) {
			// Evict oldest expiring entry to stay strictly bounded in both count and bytes.
			var oldestKey string
			var oldestExp time.Time
			for k, v := range c.entries {
				if oldestKey == "" || v.expiresAt.Before(oldestExp) {
					oldestKey = k
					oldestExp = v.expiresAt
				}
			}
			if oldestKey == "" {
				break
			}
			c.totalBytes -= int64(len(c.entries[oldestKey].data))
			delete(c.entries, oldestKey)
		}
	}
	copied := make([]byte, len(data))
	copy(copied, data)
	c.entries[key] = cachedMediaObject{
		data:      copied,
		mime:      mimeType,
		expiresAt: now.Add(mediaCacheTTL),
	}
	c.totalBytes += int64(len(copied))
}

var (
	ErrMediaTokenInvalid = errors.New("invalid media proxy token")
	ErrMediaTokenExpired = errors.New("expired media proxy token")
	errBypassMediaCache  = errors.New("bypass small inline media cache")
)

// MediaProxyPayload represents the HMAC-signed media proxy token claims.
type MediaProxyPayload struct {
	AID     string `json:"aid"`
	URL     string `json:"url"`
	Exp     int64  `json:"exp"`
	DL      bool   `json:"dl"`
	FrameMs int    `json:"fm,omitempty"`
}

// MediaProxySigner mints and verifies HKDF-SHA256 HMAC-SHA256 media proxy tokens
// bound to a single account_id and HTTPS target URL.
type MediaProxySigner struct {
	hmacKey []byte
	ttl     time.Duration
	now     func() time.Time
}

// NewMediaProxySigner constructs a MediaProxySigner from masterKey.
func NewMediaProxySigner(masterKey []byte) (*MediaProxySigner, error) {
	if len(masterKey) < 32 {
		return nil, errors.New("masterKey must be at least 32 bytes for MediaProxySigner")
	}
	derived, err := hkdf.Key(sha256.New, masterKey, []byte(mediaProxySalt), mediaProxyInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("derive media proxy HMAC key: %w", err)
	}
	return &MediaProxySigner{
		hmacKey: derived,
		ttl:     mediaProxyDefaultTTL,
		now:     time.Now,
	}, nil
}

// SetNowFunc overrides the wall clock for deterministic expiry tests.
func (s *MediaProxySigner) SetNowFunc(fn func() time.Time) {
	if fn == nil {
		fn = time.Now
	}
	s.now = fn
}

// SignURL mints a 15-minute same-origin media proxy URL for accountID and rawURL.
// Non-HTTPS or malformed URLs return an empty string so raw external URLs never leak to UI.
func (s *MediaProxySigner) SignURL(accountID, rawURL string, dl bool) string {
	return s.SignURLWithFrameMs(accountID, rawURL, dl, 0)
}

// SignURLWithFrameMs mints a 15-minute same-origin media proxy URL with an optional
// per-frame animation delay hint (in ms) for Zalo sprite-sheet stickers.
func (s *MediaProxySigner) SignURLWithFrameMs(accountID, rawURL string, dl bool, frameMs int) string {
	if s == nil {
		return ""
	}
	accountID = strings.TrimSpace(accountID)
	trimmed := strings.TrimSpace(rawURL)
	if accountID == "" || trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/api/v1/zalo/accounts/") && strings.Contains(trimmed, "/media/proxy?token=") {
		return trimmed
	}
	if !isSafeProxyTargetURL(trimmed) {
		return ""
	}

	nowUnix := s.now().UTC().Unix()
	ttlSec := int64(s.ttl / time.Second)
	bucketSec := int64(mediaProxyExpBucket / time.Second)
	expUnix := nowUnix + ttlSec
	if bucketSec > 0 && ttlSec > bucketSec {
		// Quantize expiry to 5-minute buckets so repeated responses within the same window
		// emit identical cacheable proxy URLs (always retaining 10-15m validity).
		expUnix = (nowUnix/bucketSec)*bucketSec + ttlSec
	}

	if frameMs < 0 {
		frameMs = 0
	} else if frameMs > stickerAPNGMaxDelayMs {
		frameMs = stickerAPNGMaxDelayMs
	}

	payload := MediaProxyPayload{
		AID:     accountID,
		URL:     trimmed,
		Exp:     expUnix,
		DL:      dl,
		FrameMs: frameMs,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	sig := s.computeMAC(payloadB64)
	token := payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig)
	return "/api/v1/zalo/accounts/" + url.PathEscape(accountID) + "/media/proxy?token=" + token
}

// VerifyToken validates token HMAC, expiry, account binding, and target URL hygiene.
func (s *MediaProxySigner) VerifyToken(token, expectedAccountID string) (MediaProxyPayload, error) {
	return s.verifyToken(token, expectedAccountID, true)
}

func (s *MediaProxySigner) verifyToken(token, expectedAccountID string, checkExpiry bool) (MediaProxyPayload, error) {
	if s == nil {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	expectedAccountID = strings.TrimSpace(expectedAccountID)
	if expectedAccountID == "" {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	payloadB64, sigB64, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok || payloadB64 == "" || sigB64 == "" {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	expectedSig := s.computeMAC(payloadB64)
	if !hmac.Equal(gotSig, expectedSig) {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}

	rawPayload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	var p MediaProxyPayload
	if err := json.Unmarshal(rawPayload, &p); err != nil {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	if p.AID == "" || p.AID != expectedAccountID {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	if !isSafeProxyTargetURL(p.URL) {
		return MediaProxyPayload{}, ErrMediaTokenInvalid
	}
	if checkExpiry && p.Exp <= s.now().UTC().Unix() {
		return MediaProxyPayload{}, ErrMediaTokenExpired
	}
	return p, nil
}

// UnwrapProxyPayload extracts the signed payload from a media proxy URL belonging to
// expectedAccountID (optionally allowing expired tokens for resigning).
func (s *MediaProxySigner) UnwrapProxyPayload(rawURL, expectedAccountID string, checkExpiry bool) (MediaProxyPayload, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return MediaProxyPayload{}, false
	}
	expectedPrefix := "/api/v1/zalo/accounts/" + url.PathEscape(strings.TrimSpace(expectedAccountID)) + "/media/proxy"
	if u.Path != expectedPrefix && u.Path != "/api/v1/zalo/accounts/"+strings.TrimSpace(expectedAccountID)+"/media/proxy" {
		return MediaProxyPayload{}, false
	}
	tok := u.Query().Get("token")
	if tok == "" {
		return MediaProxyPayload{}, false
	}
	payload, err := s.verifyToken(tok, expectedAccountID, checkExpiry)
	if err != nil {
		return MediaProxyPayload{}, false
	}
	return payload, true
}

// UnwrapProxyURL extracts the underlying HTTPS URL from a signed media proxy URL
// belonging to expectedAccountID (optionally allowing expired tokens for resigning).
func (s *MediaProxySigner) UnwrapProxyURL(rawURL, expectedAccountID string, checkExpiry bool) (targetURL string, dl bool, ok bool) {
	payload, ok := s.UnwrapProxyPayload(rawURL, expectedAccountID, checkExpiry)
	if !ok {
		return "", false, false
	}
	return payload.URL, payload.DL, true
}

func (s *MediaProxySigner) computeMAC(payloadB64 string) []byte {
	mac := hmac.New(sha256.New, s.hmacKey)
	_, _ = mac.Write([]byte(payloadB64))
	return mac.Sum(nil)
}

func (s *Server) signMediaURL(accountID, rawURL string, dl bool) string {
	if s.mediaSigner == nil {
		return rawURL
	}
	return s.mediaSigner.SignURL(accountID, rawURL, dl)
}

func (s *Server) signStickerMediaURL(accountID, rawURL string, frameMs int) string {
	if s.mediaSigner == nil {
		return rawURL
	}
	return s.mediaSigner.SignURLWithFrameMs(accountID, rawURL, false, frameMs)
}

func (s *Server) unwrapMediaURL(accountID, rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || s.mediaSigner == nil {
		return trimmed
	}
	if target, _, ok := s.mediaSigner.UnwrapProxyURL(trimmed, accountID, false); ok {
		return target
	}
	return trimmed
}

func (s *Server) handleMediaProxy(w http.ResponseWriter, r *http.Request) {
	if s.mediaSigner == nil || s.fetcher == nil {
		writeError(w, http.StatusServiceUnavailable, "media_proxy_unavailable", "Media proxy unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	token := strings.TrimSpace(r.URL.Query().Get("token"))
	payload, err := s.mediaSigner.VerifyToken(token, accountID)
	if err != nil {
		code := "invalid_media_token"
		msg := "Invalid or cross-account media proxy token"
		if errors.Is(err, ErrMediaTokenExpired) {
			code = "expired_media_token"
			msg = "Media proxy token expired"
		}
		writeError(w, http.StatusForbidden, code, msg)
		return
	}

	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	staticOnly := strings.TrimSpace(r.URL.Query().Get("static")) == "1"
	preferJXLCompat := !payload.DL && !strings.Contains(strings.ToLower(r.Header.Get("Accept")), "image/jxl")
	fetchURL, hasJXLCompat := resolveZaloJXLCompatURL(payload.URL, preferJXLCompat)
	isZaloSticker := !payload.DL && rangeHeader == "" && isZaloStickerAssetURL(fetchURL)
	cacheable := !payload.DL && rangeHeader == "" && s.mediaCache != nil

	cacheKey := accountID + "\x00" + fetchURL
	if isZaloSticker {
		cacheKey = accountID + "\x00sticker\x00" + fetchURL
		if payload.FrameMs > 0 {
			cacheKey += "\x00fm=" + strconv.Itoa(payload.FrameMs)
		}
		if staticOnly {
			cacheKey += "\x00static"
		}
	}
	if cacheable {
		if hit, ok := s.mediaCache.get(cacheKey, time.Now()); ok {
			writeInlineMediaResponse(w, hit.mime, hit.data)
			return
		}
	}

	targetHost := ""
	if u, parseErr := url.Parse(fetchURL); parseErr == nil {
		targetHost = u.Hostname()
	}

	// Zalo animated stickers can arrive as horizontal PNG sprite sheets (/api/emoticon/sprite),
	// ZIP frame bundles (/api/emoticon/sticker/webpc -> PK.. 01.png..NN.png + metadata),
	// static single-frame webpc thumbnails with a sibling /sprite sheet, or animated WebP.
	// Transcode sprite sheets and ZIP bundles into spec-compliant APNG (image/png) once and cache.
	if isZaloSticker {
		cached, canceled, stErr := s.fetchAndTranscodeZaloSticker(r.Context(), cacheKey, fetchURL, payload.FrameMs, staticOnly)
		if canceled {
			return
		}
		if stErr == nil && cached != nil {
			writeInlineMediaResponse(w, cached.mime, cached.data)
			return
		}
		if stErr != nil && !errors.Is(stErr, errBypassMediaCache) {
			s.writeMediaProxyFetchError(w, accountID, targetHost, stErr)
			return
		}
	}

	// Deduplicate concurrent cold fetches for identical account-scoped avatars/stickers/thumbnails.
	// Only small safe inline images (<= 2 MiB) are buffered and shared via singleflight;
	// larger media, risky MIMEs (SVG/PDF), and range requests bypass and stream independently per request.
	if cacheable && !isZaloSticker {
		cached, canceled, sfErr := s.fetchAndCacheSmallImage(r.Context(), cacheKey, fetchURL)
		if canceled {
			return
		}
		if sfErr == nil && cached != nil {
			writeInlineMediaResponse(w, cached.mime, cached.data)
			return
		}
		if sfErr != nil && hasJXLCompat && !errors.Is(sfErr, errBypassMediaCache) {
			// Sibling .jpg unavailable on Zalo CDN; fall back to the original .jxl asset.
			fetchURL = payload.URL
			hasJXLCompat = false
			cacheKey = accountID + "\x00" + fetchURL
			if hit, ok := s.mediaCache.get(cacheKey, time.Now()); ok {
				writeInlineMediaResponse(w, hit.mime, hit.data)
				return
			}
			cached, canceled, sfErr = s.fetchAndCacheSmallImage(r.Context(), cacheKey, fetchURL)
			if canceled {
				return
			}
			if sfErr == nil && cached != nil {
				writeInlineMediaResponse(w, cached.mime, cached.data)
				return
			}
		}
		if sfErr != nil && !errors.Is(sfErr, errBypassMediaCache) {
			s.writeMediaProxyFetchError(w, accountID, targetHost, sfErr)
			return
		}
	}

	maxBytes := int64(mediaProxyMaxBytes)
	if rangeHeader != "" {
		maxBytes = mediaProxyRangeBytes
	}

	streamRes, err := s.fetcher.FetchStream(r.Context(), fetchURL, maxBytes, rangeHeader)
	if err != nil && hasJXLCompat {
		streamRes, err = s.fetcher.FetchStream(r.Context(), payload.URL, maxBytes, rangeHeader)
	}
	if err != nil {
		s.writeMediaProxyFetchError(w, accountID, targetHost, err)
		return
	}
	defer func() { _ = streamRes.Body.Close() }()
	s.writeMediaProxyStream(w, accountID, targetHost, payload, streamRes)
}

func (s *Server) fetchAndTranscodeZaloSticker(ctx context.Context, cacheKey, targetURL string, frameMs int, staticOnly bool) (*cachedMediaObject, bool, error) {
	baseCtx := context.WithoutCancel(ctx)
	if s.mediaCache == nil {
		res, err := s.loadZaloStickerForCache(baseCtx, cacheKey, targetURL, frameMs, staticOnly)
		return res, false, err
	}
	ch := s.mediaCache.sf.DoChan(cacheKey, func() (any, error) {
		return s.loadZaloStickerForCache(baseCtx, cacheKey, targetURL, frameMs, staticOnly)
	})
	select {
	case <-ctx.Done():
		return nil, true, nil
	case res := <-ch:
		cached, _ := res.Val.(*cachedMediaObject)
		return cached, false, res.Err
	}
}

func (s *Server) fetchBoundedBytes(ctx context.Context, targetURL string, maxBytes int64) ([]byte, string, error) {
	streamRes, err := s.fetcher.FetchStream(ctx, targetURL, maxBytes, "")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = streamRes.Body.Close() }()
	if streamRes.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("unexpected HTTP status %d", streamRes.StatusCode)
	}
	data, readErr := io.ReadAll(io.LimitReader(streamRes.Body, maxBytes+1))
	if readErr != nil {
		return nil, "", readErr
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("%w: exceeded %d bytes", netguard.ErrTooLarge, maxBytes)
	}
	return data, streamRes.DetectedMIME, nil
}

func (s *Server) loadZaloStickerForCache(baseCtx context.Context, cacheKey, targetURL string, frameMs int, staticOnly bool) (*cachedMediaObject, error) {
	if s.mediaCache != nil {
		if hit, ok := s.mediaCache.get(cacheKey, time.Now()); ok {
			return &hit, nil
		}
	}

	fetchCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	defer cancel()

	effectiveURL := targetURL
	bodyBytes, detectedMIME, fetchErr := s.fetchBoundedBytes(fetchCtx, targetURL, stickerAPNGMaxZIPBytes)
	if fetchErr != nil {
		if siblingWebpc, ok := zaloSiblingWebpcURL(targetURL); ok {
			if fbBytes, fbMIME, fbErr := s.fetchBoundedBytes(fetchCtx, siblingWebpc, stickerAPNGMaxZIPBytes); fbErr == nil {
				effectiveURL = siblingWebpc
				bodyBytes = fbBytes
				detectedMIME = fbMIME
				fetchErr = nil
			}
		}
		if fetchErr != nil {
			return nil, fetchErr
		}
	}
	if len(bodyBytes) == 0 {
		return nil, errBypassMediaCache
	}

	outData := bodyBytes
	outMIME := detectedMIME

	switch {
	case bytes.HasPrefix(bodyBytes, []byte("PK\x03\x04")) || strings.EqualFold(detectedMIME, "application/zip"):
		apngBytes, convErr := transcodeZaloStickerZIPToAPNG(bodyBytes, staticOnly)
		if convErr != nil {
			s.logger.Warn("failed to transcode Zalo sticker ZIP archive", "error", convErr)
			return nil, errBypassMediaCache
		}
		outData = apngBytes
		outMIME = mimeImagePNG

	case bytes.HasPrefix(bodyBytes, pngSignatureBytes) || strings.EqualFold(detectedMIME, mimeImagePNG):
		outMIME = mimeImagePNG
		switch {
		case isAnimatedPNG(bodyBytes):
			// Already animated APNG.
		case isHorizontalSpritePNG(bodyBytes):
			if convBytes, convErr := transcodeZaloSpriteToAPNG(bodyBytes, frameMs, staticOnly); convErr == nil {
				outData = convBytes
			}
		case !staticOnly:
			// Zalo's /api/emoticon/sticker/webpc returns a single static PNG for sprite-based stickers;
			// probe the sibling /api/emoticon/sprite strip and transcode when multi-frame.
			if siblingSprite, ok := zaloSiblingSpriteURL(effectiveURL); ok {
				probeCtx, probeCancel := context.WithTimeout(baseCtx, stickerSpriteProbeTime)
				spriteBytes, _, probeErr := s.fetchBoundedBytes(probeCtx, siblingSprite, stickerAPNGMaxZIPBytes)
				probeCancel()
				if probeErr == nil && isHorizontalSpritePNG(spriteBytes) {
					if convBytes, convErr := transcodeZaloSpriteToAPNG(spriteBytes, frameMs, false); convErr == nil {
						outData = convBytes
					}
				}
			}
		}

	case strings.HasPrefix(strings.ToLower(detectedMIME), "image/") && isSafeInlineMediaMIME(detectedMIME) && !isForceAttachmentRiskyMIME(detectedMIME):
		// Animated WebP, GIF, JPEG, AVIF, etc. render natively in <img>.
		_ = isAnimatedWebP(bodyBytes)

	default:
		return nil, errBypassMediaCache
	}

	if s.mediaCache != nil && len(outData) > 0 && len(outData) <= mediaCacheMaxObjectBytes {
		s.mediaCache.set(cacheKey, outData, outMIME, time.Now())
	}
	return &cachedMediaObject{data: outData, mime: outMIME}, nil
}

func (s *Server) fetchAndCacheSmallImage(ctx context.Context, cacheKey, targetURL string) (*cachedMediaObject, bool, error) {
	baseCtx := context.WithoutCancel(ctx)
	ch := s.mediaCache.sf.DoChan(cacheKey, func() (any, error) {
		return s.loadSmallImageForCache(baseCtx, cacheKey, targetURL)
	})
	select {
	case <-ctx.Done():
		return nil, true, nil
	case res := <-ch:
		cached, _ := res.Val.(*cachedMediaObject)
		return cached, false, res.Err
	}
}

func (s *Server) loadSmallImageForCache(baseCtx context.Context, cacheKey, targetURL string) (*cachedMediaObject, error) {
	if hit, ok := s.mediaCache.get(cacheKey, time.Now()); ok {
		return &hit, nil
	}
	fetchCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	defer cancel()

	streamRes, fetchErr := s.fetcher.FetchStream(fetchCtx, targetURL, mediaProxyMaxBytes, "")
	if fetchErr != nil {
		return nil, fetchErr
	}
	defer func() { _ = streamRes.Body.Close() }()

	detectedMIME := streamRes.DetectedMIME
	isCandidateImage := streamRes.StatusCode == http.StatusOK &&
		strings.HasPrefix(strings.ToLower(detectedMIME), "image/") &&
		isSafeInlineMediaMIME(detectedMIME) &&
		!isForceAttachmentRiskyMIME(detectedMIME) &&
		streamRes.ContentLength <= mediaCacheMaxObjectBytes
	if !isCandidateImage {
		return nil, errBypassMediaCache
	}
	bodyBytes, readErr := io.ReadAll(io.LimitReader(streamRes.Body, mediaCacheMaxObjectBytes+1))
	if readErr != nil {
		return nil, readErr
	}
	if len(bodyBytes) > mediaCacheMaxObjectBytes {
		return nil, errBypassMediaCache
	}
	if len(bodyBytes) > 0 {
		s.mediaCache.set(cacheKey, bodyBytes, detectedMIME, time.Now())
	}
	return &cachedMediaObject{data: bodyBytes, mime: detectedMIME}, nil
}

func writeInlineMediaResponse(w http.ResponseWriter, detectedMIME string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", detectedMIME)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=600, immutable")
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Del("Content-Disposition")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Server) writeMediaProxyFetchError(w http.ResponseWriter, accountID, targetHost string, err error) {
	switch {
	case errors.Is(err, netguard.ErrDisallowedURL), errors.Is(err, netguard.ErrDisallowedIP), errors.Is(err, netguard.ErrTooManyRedirects):
		s.logger.Warn("media proxy SSRF blocked", "account_id", accountID, "host", targetHost, "error", err)
		writeError(w, http.StatusForbidden, "media_ssrf_blocked", "Blocked unsafe media URL")
	case errors.Is(err, netguard.ErrInvalidRange):
		writeError(w, http.StatusBadRequest, "invalid_range", "Invalid Range header")
	case errors.Is(err, netguard.ErrRangeNotSatisfiable):
		writeError(w, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "Requested range not satisfiable")
	case errors.Is(err, netguard.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "media_too_large", "Media exceeds size limit")
	default:
		s.logger.Warn("media proxy upstream fetch failed", "account_id", accountID, "host", targetHost, "error", err)
		writeError(w, http.StatusBadGateway, "media_fetch_failed", "Failed to fetch upstream media")
	}
}

func (s *Server) writeMediaProxyStream(w http.ResponseWriter, accountID, targetHost string, payload MediaProxyPayload, streamRes *netguard.StreamResult) {
	detectedMIME := streamRes.DetectedMIME
	forceAttachment := payload.DL || isForceAttachmentRiskyMIME(detectedMIME)
	if !payload.DL && !isSafeInlineMediaMIME(detectedMIME) && !isForceAttachmentRiskyMIME(detectedMIME) {
		s.logger.Warn("media proxy rejected unsupported MIME", "account_id", accountID, "host", targetHost, "mime", detectedMIME)
		writeError(w, http.StatusUnsupportedMediaType, "disallowed_media_type", "Unsupported media content type")
		return
	}

	h := w.Header()
	h.Set("Content-Type", detectedMIME)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=600, immutable")
	if streamRes.AcceptRanges != "" {
		h.Set("Accept-Ranges", streamRes.AcceptRanges)
	} else {
		h.Set("Accept-Ranges", "bytes")
	}
	if streamRes.ContentRange != "" {
		h.Set("Content-Range", streamRes.ContentRange)
	}
	if streamRes.ContentLength >= 0 {
		h.Set("Content-Length", strconv.FormatInt(streamRes.ContentLength, 10))
	}
	if forceAttachment {
		h.Set("Content-Disposition", buildSafeAttachmentDisposition(payload.URL))
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'")
		h.Del("Content-Disposition")
	}

	w.WriteHeader(streamRes.StatusCode)
	_, _ = io.Copy(w, streamRes.Body)
}

func (s *Server) handleMediaResign(w http.ResponseWriter, r *http.Request) {
	if s.mediaSigner == nil {
		writeError(w, http.StatusServiceUnavailable, "media_proxy_unavailable", "Media proxy unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	var req struct {
		URLs  []string `json:"urls"`
		MsgID string   `json:"msg_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(req.URLs) > 100 {
		writeError(w, http.StatusBadRequest, "too_many_urls", "Maximum 100 URLs may be resigned per request")
		return
	}

	resigned := make(map[string]string, len(req.URLs))
	for _, raw := range req.URLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if p, ok := s.mediaSigner.UnwrapProxyPayload(trimmed, accountID, false); ok {
			if next := s.mediaSigner.SignURLWithFrameMs(accountID, p.URL, p.DL, p.FrameMs); next != "" {
				resigned[raw] = next
			}
			continue
		}
		if isSafeProxyTargetURL(trimmed) {
			if next := s.mediaSigner.SignURL(accountID, trimmed, false); next != "" {
				resigned[raw] = next
			}
		}
	}

	if msgID := strings.TrimSpace(req.MsgID); msgID != "" {
		var attsJSON, rawMetaJSON, msgType, contentText string
		if err := s.db.SQL().QueryRowContext(r.Context(), `
			SELECT attachments_json, raw_meta_json, msg_type, content_text
			FROM messages
			WHERE account_id = ? AND (id = ? OR zalo_msg_id = ?)
			LIMIT 1
		`, accountID, msgID, msgID).Scan(&attsJSON, &rawMetaJSON, &msgType, &contentText); err == nil {
			var atts []map[string]any
			if attsJSON != "" && attsJSON != "[]" {
				_ = json.Unmarshal([]byte(attsJSON), &atts)
			} else if rawMetaJSON != "" && rawMetaJSON != "[]" {
				_ = json.Unmarshal([]byte(rawMetaJSON), &atts)
			}
			for _, att := range atts {
				kind, _ := att["kind"].(string)
				if kind == "" {
					kind, _ = att["type"].(string)
				}
				for _, field := range []string{keyURL, keyThumbURL} {
					if u, ok := att[field].(string); ok && isSafeProxyTargetURL(u) {
						if _, exists := resigned[u]; !exists {
							resigned[u] = s.mediaSigner.SignURL(accountID, u, field == keyURL && kind == keyFile)
						}
					}
				}
			}
			if len(atts) == 0 && (strings.HasPrefix(strings.TrimSpace(contentText), "{") || strings.HasPrefix(strings.TrimSpace(contentText), "\"{")) {
				_, parsedAtts := zalo.ParseWireContent(msgType, []byte(contentText))
				for _, pa := range parsedAtts {
					for _, pair := range []struct {
						u  string
						dl bool
					}{{pa.URL, pa.Type == keyFile}, {pa.ThumbURL, false}} {
						if isSafeProxyTargetURL(pair.u) {
							if _, exists := resigned[pair.u]; !exists {
								resigned[pair.u] = s.mediaSigner.SignURL(accountID, pair.u, pair.dl)
							}
						}
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"urls": resigned})
}

func isSafeProxyTargetURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	if ip, err := netip.ParseAddr(strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")); err == nil {
		if netguard.IsDisallowedAddr(ip) {
			return false
		}
	}
	return true
}

func resolveZaloJXLCompatURL(rawURL string, preferJPEG bool) (string, bool) {
	if !preferJPEG {
		return rawURL, false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return rawURL, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.HasSuffix(host, ".zadn.vn") && !strings.HasSuffix(host, ".zdn.vn") {
		return rawURL, false
	}
	if !strings.HasSuffix(strings.ToLower(u.Path), ".jxl") {
		return rawURL, false
	}
	u.Path = u.Path[:len(u.Path)-4] + ".jpg"
	return u.String(), true
}

func isSafeInlineMediaMIME(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case mimeImageJPEG, mimeImagePNG, mimeImageWebP, "image/gif", "image/avif", "image/jxl", "image/heic",
		mimeVideoMP4,
		mimeAudioAAC, "audio/mp4", "audio/mpeg", "audio/ogg":
		return true
	default:
		return false
	}
}

func isForceAttachmentRiskyMIME(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "image/svg+xml", "text/html", "application/xhtml+xml",
		"application/pdf", "text/xml", "application/xml":
		return true
	default:
		return false
	}
}

func buildSafeAttachmentDisposition(rawURL string) string {
	filename := "download"
	if u, err := url.Parse(rawURL); err == nil {
		base := path.Base(u.Path)
		if base != "" && base != "." && base != "/" {
			var clean strings.Builder
			for _, r := range base {
				if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == ';' || r == '/' {
					continue
				}
				clean.WriteRune(r)
			}
			if s := strings.TrimSpace(clean.String()); s != "" {
				filename = s
			}
		}
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": filename})
}
