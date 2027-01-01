package server

import (
	"bytes"
	"container/list"
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"vazy/internal/docpreview"
	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
	"vazy/internal/storage"
	"vazy/internal/storage/mediavault"
	"vazy/internal/zalo"
)

const (
	mediaProxySalt            = "vazy-media-proxy-v1"
	mediaProxyInfo            = "media-proxy-hmac"
	mediaProxyDefaultTTL      = 2 * time.Hour
	mediaProxyExpBucket       = 1 * time.Hour
	mediaProxyAvatarTTL       = 24 * time.Hour
	mediaProxyAvatarExpBucket = 12 * time.Hour
	mediaProxyMaxBytes        = 25 << 20 // 25 MiB default
	mediaProxyRangeBytes      = 50 << 20 // 50 MiB range streaming
	mediaCacheMaxEntries      = 1024
	mediaCacheMaxObjectBytes  = 2 << 20  // 2 MiB default ceiling per cached object
	mediaCacheMaxTotalBytes   = 48 << 20 // 48 MiB default total in-memory media cache ceiling
	mediaCacheTTL             = 15 * time.Minute
	stickerSpriteProbeTime    = 4 * time.Second
	mimeOctetStream           = "application/octet-stream"
	blobStatusStored          = "stored"
	blobStatusExpired         = "expired"
	mediaGoneCacheTTL         = 5 * time.Minute
	mediaGoneMaxEntries       = 1024
)

type goneMediaEntry struct {
	statusCode int
	expiresAt  time.Time
}

type cachedMediaObject struct {
	key       string
	data      []byte
	mime      string
	expiresAt time.Time
	elem      *list.Element
}

type mediaProxyCache struct {
	mu             sync.RWMutex
	enabled        bool
	maxBytes       int64
	maxObjectBytes int64
	ttl            time.Duration
	entries        map[string]*cachedMediaObject
	gone           map[string]goneMediaEntry
	order          *list.List // front = newest, back = oldest (FIFO O(1) eviction)
	totalBytes     int64
	hits           atomic.Uint64
	misses         atomic.Uint64
	sf             singleflight.Group
}

func newMediaProxyCache() *mediaProxyCache {
	return &mediaProxyCache{
		enabled:        true,
		maxBytes:       mediaCacheMaxTotalBytes,
		maxObjectBytes: mediaCacheMaxObjectBytes,
		ttl:            mediaCacheTTL,
		entries:        make(map[string]*cachedMediaObject),
		gone:           make(map[string]goneMediaEntry),
		order:          list.New(),
	}
}

// Configure updates the cache enabled flag, byte ceilings, and TTL, immediately
// evicting oldest entries on shrink or clearing all entries when disabled.
func (c *mediaProxyCache) Configure(enabled bool, maxBytes, maxObjectBytes int64, ttl time.Duration) {
	if c == nil {
		return
	}
	if maxBytes <= 0 {
		maxBytes = mediaCacheMaxTotalBytes
	}
	if maxObjectBytes <= 0 {
		maxObjectBytes = mediaCacheMaxObjectBytes
	}
	if ttl <= 0 {
		ttl = mediaCacheTTL
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.enabled = enabled
	c.maxBytes = maxBytes
	c.maxObjectBytes = maxObjectBytes
	c.ttl = ttl

	if !enabled {
		clear(c.entries)
		clear(c.gone)
		c.order.Init()
		c.totalBytes = 0
		return
	}

	c.purgeExpiredLocked(time.Now())
	c.evictLocked(0)
}

// Stats returns live RAM cache telemetry for storage.CacheRegistry.
func (c *mediaProxyCache) Stats() storage.CacheStats {
	if c == nil {
		return storage.CacheStats{Name: "media_proxy_ram"}
	}
	c.mu.RLock()
	st := storage.CacheStats{
		Name:           "media_proxy_ram",
		Enabled:        c.enabled,
		Entries:        len(c.entries),
		UsedBytes:      c.totalBytes,
		MaxBytes:       c.maxBytes,
		MaxObjectBytes: c.maxObjectBytes,
		TTLSeconds:     int64(c.ttl.Seconds()),
		Hits:           c.hits.Load(),
		Misses:         c.misses.Load(),
	}
	c.mu.RUnlock()
	return st
}

// Flush clears all cached media bytes and returns the reclaimed entry count and bytes.
func (c *mediaProxyCache) Flush() (int, int64) {
	if c == nil {
		return 0, 0
	}
	c.mu.Lock()
	removed := len(c.entries)
	freed := c.totalBytes
	clear(c.entries)
	clear(c.gone)
	c.order.Init()
	c.totalBytes = 0
	c.mu.Unlock()
	return removed, freed
}

func (c *mediaProxyCache) getGone(key string, now time.Time) (int, bool) {
	if c == nil || key == "" {
		return 0, false
	}
	c.mu.RLock()
	ent, ok := c.gone[key]
	c.mu.RUnlock()
	if !ok {
		return 0, false
	}
	if !now.Before(ent.expiresAt) {
		c.mu.Lock()
		if cur, still := c.gone[key]; still && !now.Before(cur.expiresAt) {
			delete(c.gone, key)
		}
		c.mu.Unlock()
		return 0, false
	}
	return ent.statusCode, true
}

func (c *mediaProxyCache) setGone(key string, statusCode int, now time.Time) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if c.gone == nil {
		c.gone = make(map[string]goneMediaEntry)
	}
	if len(c.gone) >= mediaGoneMaxEntries {
		for k, ent := range c.gone {
			if !now.Before(ent.expiresAt) {
				delete(c.gone, k)
			}
		}
		if len(c.gone) >= mediaGoneMaxEntries {
			clear(c.gone)
		}
	}
	c.gone[key] = goneMediaEntry{
		statusCode: statusCode,
		expiresAt:  now.Add(mediaGoneCacheTTL),
	}
	c.mu.Unlock()
}

func (c *mediaProxyCache) maxObjectBytesLimit() int64 {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	enabled := c.enabled
	limit := c.maxObjectBytes
	c.mu.RUnlock()
	if !enabled {
		return 0
	}
	return limit
}

func (c *mediaProxyCache) get(key string, now time.Time) (cachedMediaObject, bool) {
	if c == nil {
		return cachedMediaObject{}, false
	}
	c.mu.RLock()
	if !c.enabled {
		c.mu.RUnlock()
		return cachedMediaObject{}, false
	}
	entry, ok := c.entries[key]
	if !ok || !now.Before(entry.expiresAt) {
		c.mu.RUnlock()
		c.misses.Add(1)
		return cachedMediaObject{}, false
	}
	res := cachedMediaObject{
		key:       entry.key,
		data:      entry.data,
		mime:      entry.mime,
		expiresAt: entry.expiresAt,
	}
	c.mu.RUnlock()
	c.hits.Add(1)
	return res, true
}

func (c *mediaProxyCache) set(key string, data []byte, mimeType string, now time.Time) {
	if c == nil || len(data) == 0 {
		return
	}
	copied := make([]byte, len(data))
	copy(copied, data)
	c.setOwned(key, copied, mimeType, now)
}

func (c *mediaProxyCache) setOwned(key string, data []byte, mimeType string, now time.Time) {
	if c == nil || len(data) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled || int64(len(data)) > c.maxObjectBytes || int64(len(data)) > c.maxBytes {
		return
	}
	if existing, ok := c.entries[key]; ok {
		c.removeEntryLocked(existing)
	}
	c.evictExpiredTailLocked(now, 8)
	c.evictLocked(int64(len(data)))
	entry := &cachedMediaObject{
		key:       key,
		data:      data,
		mime:      mimeType,
		expiresAt: now.Add(c.ttl),
	}
	entry.elem = c.order.PushFront(entry)
	c.entries[key] = entry
	c.totalBytes += int64(len(data))
}

func (c *mediaProxyCache) deleteKey(key string) {
	if c == nil || key == "" {
		return
	}
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok {
		c.removeEntryLocked(entry)
	}
	c.mu.Unlock()
}

// DeleteBlob implements storage.BlobCacheInvalidator, removing cached RAM entries for blobID
// (both primary and static sticker variants) when a blob is evicted by StorageService.
func (c *mediaProxyCache) DeleteBlob(accountID, blobID string) {
	if c == nil || strings.TrimSpace(blobID) == "" {
		return
	}
	bid := strings.TrimSpace(blobID)
	acct := strings.TrimSpace(accountID)

	c.mu.Lock()
	defer c.mu.Unlock()
	if acct != "" {
		baseKey := acct + "\x00blob\x00" + bid
		if entry, ok := c.entries[baseKey]; ok {
			c.removeEntryLocked(entry)
		}
		if entry, ok := c.entries[baseKey+"\x00static"]; ok {
			c.removeEntryLocked(entry)
		}
		return
	}
	primarySuffix := "\x00blob\x00" + bid
	staticSuffix := primarySuffix + "\x00static"
	for k, entry := range c.entries {
		if strings.HasSuffix(k, primarySuffix) || strings.HasSuffix(k, staticSuffix) {
			c.removeEntryLocked(entry)
		}
	}
}

func (c *mediaProxyCache) removeEntryLocked(entry *cachedMediaObject) {
	if entry == nil {
		return
	}
	if entry.elem != nil {
		c.order.Remove(entry.elem)
		entry.elem = nil
	}
	delete(c.entries, entry.key)
	c.totalBytes -= int64(len(entry.data))
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
}

func (c *mediaProxyCache) purgeExpiredLocked(now time.Time) {
	for el := c.order.Back(); el != nil; {
		prev := el.Prev()
		if entry, ok := el.Value.(*cachedMediaObject); ok && !now.Before(entry.expiresAt) {
			c.removeEntryLocked(entry)
		}
		el = prev
	}
}

func (c *mediaProxyCache) evictExpiredTailLocked(now time.Time, maxChecks int) {
	for range maxChecks {
		back := c.order.Back()
		if back == nil {
			return
		}
		entry, ok := back.Value.(*cachedMediaObject)
		if !ok || now.Before(entry.expiresAt) {
			return
		}
		c.removeEntryLocked(entry)
	}
}

func (c *mediaProxyCache) evictLocked(incomingBytes int64) {
	maxEntries := mediaCacheMaxEntries
	if incomingBytes > 0 {
		maxEntries--
	}
	for len(c.entries) > maxEntries || (len(c.entries) > 0 && c.totalBytes+incomingBytes > c.maxBytes) {
		back := c.order.Back()
		if back == nil {
			break
		}
		entry, ok := back.Value.(*cachedMediaObject)
		if !ok {
			c.order.Remove(back)
			continue
		}
		c.removeEntryLocked(entry)
	}
}

var (
	ErrMediaTokenInvalid = errors.New("invalid media proxy token")
	ErrMediaTokenExpired = errors.New("expired media proxy token")
	errBypassMediaCache  = errors.New("bypass small inline media cache")
	errJXLNotAcceptable  = errors.New("image/jxl rejected by client Accept header")
)

// MediaProxyPayload represents the HMAC-signed media proxy token claims.
type MediaProxyPayload struct {
	AID          string `json:"aid"`
	URL          string `json:"url"`
	BlobID       string `json:"bid,omitempty"`
	StaticBlobID string `json:"sbid,omitempty"`
	Exp          int64  `json:"exp"`
	DL           bool   `json:"dl"`
	FrameMs      int    `json:"fm,omitempty"`
	Avatar       bool   `json:"avatar,omitempty"`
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
	return s.SignURLWithOptions(accountID, rawURL, "", "", dl, 0)
}

// SignURLWithFrameMs mints a 15-minute same-origin media proxy URL with an optional
// per-frame animation delay hint (in ms) for Zalo sprite-sheet stickers.
func (s *MediaProxySigner) SignURLWithFrameMs(accountID, rawURL string, dl bool, frameMs int) string {
	return s.SignURLWithOptions(accountID, rawURL, "", "", dl, frameMs)
}

// SignURLWithOptions mints a same-origin media proxy URL carrying optional
// archive blob IDs for Archive-First encrypted MediaVault streaming.
func (s *MediaProxySigner) SignURLWithOptions(accountID, rawURL, blobID, staticBlobID string, dl bool, frameMs int) string {
	if s == nil {
		return ""
	}
	return s.signURLWithTTLAndBucket(accountID, rawURL, blobID, staticBlobID, dl, frameMs, s.ttl, mediaProxyExpBucket, false)
}

// SignAvatarURL mints a long-bucket (12h bucket, 24h TTL) same-origin media proxy URL
// for account, contact, and group avatars so browser caches remain stable across reloads.
func (s *MediaProxySigner) SignAvatarURL(accountID, rawURL string) string {
	return s.signURLWithTTLAndBucket(accountID, rawURL, "", "", false, 0, mediaProxyAvatarTTL, mediaProxyAvatarExpBucket, true)
}

func (s *MediaProxySigner) signURLWithTTLAndBucket(accountID, rawURL, blobID, staticBlobID string, dl bool, frameMs int, ttl, expBucket time.Duration, avatar bool) string {
	if s == nil {
		return ""
	}
	accountID = strings.TrimSpace(accountID)
	trimmed := strings.TrimSpace(rawURL)
	if accountID == "" || trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "/api/v1/zalo/accounts/") && strings.Contains(trimmed, "/media/proxy?token=") {
		if _, ok := s.UnwrapProxyPayload(trimmed, accountID, false); ok {
			return trimmed
		}
		return ""
	}
	if !isSafeProxyTargetURL(trimmed) {
		return ""
	}

	nowUnix := s.now().UTC().Unix()
	if ttl <= 0 {
		ttl = mediaProxyDefaultTTL
	}
	ttlSec := int64(ttl / time.Second)
	bucketSec := int64(expBucket / time.Second)
	expUnix := nowUnix + ttlSec
	if bucketSec > 0 && ttlSec > bucketSec {
		// Quantize expiry to bucket boundaries so repeated responses within the same window
		// emit identical cacheable proxy URLs.
		expUnix = (nowUnix/bucketSec)*bucketSec + ttlSec
	}

	frameMs = min(max(frameMs, 0), stickerAPNGMaxDelayMs)

	payload := MediaProxyPayload{
		AID:          accountID,
		URL:          trimmed,
		BlobID:       strings.TrimSpace(blobID),
		StaticBlobID: strings.TrimSpace(staticBlobID),
		Exp:          expUnix,
		DL:           dl,
		FrameMs:      frameMs,
		Avatar:       avatar,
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

func (s *Server) signAvatarURL(accountID, rawURL string) string {
	if s.mediaSigner == nil {
		return rawURL
	}
	return s.mediaSigner.SignAvatarURL(accountID, rawURL)
}

func (s *Server) signMediaURLWithBlobs(accountID, rawURL, blobID, staticBlobID string, dl bool, frameMs int) string {
	if s.mediaSigner == nil {
		return rawURL
	}
	return s.mediaSigner.SignURLWithOptions(accountID, rawURL, blobID, staticBlobID, dl, frameMs)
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

type lazyArchiveResponseWriter struct {
	w           http.ResponseWriter
	status      int
	wroteHeader bool
	prepare     func(http.Header)
}

func (l *lazyArchiveResponseWriter) Write(p []byte) (int, error) {
	if !l.wroteHeader {
		if l.prepare != nil {
			l.prepare(l.w.Header())
		}
		l.w.WriteHeader(l.status)
		l.wroteHeader = true
	}
	return l.w.Write(p)
}

func (l *lazyArchiveResponseWriter) finalizeEmpty() {
	if !l.wroteHeader {
		if l.prepare != nil {
			l.prepare(l.w.Header())
		}
		l.w.WriteHeader(l.status)
		l.wroteHeader = true
	}
}

func (s *Server) logMediaProxyDecision(
	ctx context.Context,
	cacheHit, archiveHit, acceptJXL, jxlRewritten bool,
	detectedMIME string,
	statusCode int,
	targetURL string,
) {
	if s.logger == nil || !s.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	var targetHost, targetExt string
	if u, err := url.Parse(strings.TrimSpace(targetURL)); err == nil {
		targetHost = strings.ToLower(strings.TrimSpace(u.Hostname()))
		targetExt = strings.ToLower(path.Ext(u.Path))
	}
	s.logger.Debug("media proxy decision",
		"cache_hit", cacheHit,
		"archive_hit", archiveHit,
		"accept_jxl", acceptJXL,
		"jxl_rewritten", jxlRewritten,
		"detected_mime", detectedMIME,
		"status_code", statusCode,
		"target_host", targetHost,
		"target_ext", targetExt,
	)
}

func (s *Server) tryServeFromArchive(w http.ResponseWriter, r *http.Request, accountID string, payload MediaProxyPayload, rangeHeader string, staticOnly, rejectsRawJXL, varyAccept, acceptsJXL, jxlRewritten bool) bool {
	if s.mediaVault == nil {
		return false
	}
	effectiveBlobID := strings.TrimSpace(payload.BlobID)
	if staticOnly && strings.TrimSpace(payload.StaticBlobID) != "" {
		effectiveBlobID = strings.TrimSpace(payload.StaticBlobID)
	}
	if effectiveBlobID == "" {
		return false
	}

	archiveCacheKey := accountID + "\x00blob\x00" + effectiveBlobID
	if staticOnly {
		archiveCacheKey += "\x00static"
	}
	if rangeHeader == "" && !payload.DL && s.mediaCache != nil && s.mediaCache.maxObjectBytesLimit() > 0 {
		if hit, ok := s.mediaCache.get(archiveCacheKey, time.Now()); ok {
			if rejectsRawJXL && strings.EqualFold(hit.mime, "image/jxl") {
				w.Header().Set("Vary", "Accept")
				s.logMediaProxyDecision(r.Context(), true, true, acceptsJXL, jxlRewritten, hit.mime, http.StatusNotAcceptable, payload.URL)
				writeError(w, http.StatusNotAcceptable, "unsupported_image_format", "Browser does not accept image/jxl")
				return true
			}
			s.touchBlobAccessAsync(r.Context(), effectiveBlobID)
			s.logMediaProxyDecision(r.Context(), true, true, acceptsJXL, jxlRewritten, hit.mime, http.StatusOK, payload.URL)
			writeInlineMediaResponse(w, hit.mime, hit.data, varyAccept || strings.EqualFold(hit.mime, "image/jxl"))
			return true
		}
	}

	var (
		blobAcct   string
		shaHex     string
		mimeType   string
		byteSize   int64
		storageKey string
		status     string
	)
	err := s.db.SQL().QueryRowContext(r.Context(), `
		SELECT account_id, sha256, mime_type, byte_size, storage_key, status
		FROM media_blobs
		WHERE id = ? AND (account_id = ? OR account_id = '')
		LIMIT 1
	`, effectiveBlobID, accountID).Scan(&blobAcct, &shaHex, &mimeType, &byteSize, &storageKey, &status)
	if err == nil && status == blobStatusExpired {
		s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusGone, payload.URL)
		writeError(w, http.StatusGone, "media_expired", "Media expired on upstream CDN")
		return true
	}
	if err != nil || status != blobStatusStored || strings.TrimSpace(storageKey) == "" {
		return false
	}

	if strings.TrimSpace(mimeType) == "" {
		mimeType = mimeOctetStream
	}
	if rejectsRawJXL && strings.EqualFold(mimeType, "image/jxl") {
		w.Header().Set("Vary", "Accept")
		s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusNotAcceptable, payload.URL)
		writeError(w, http.StatusNotAcceptable, "unsupported_image_format", "Browser does not accept image/jxl")
		return true
	}
	forceAttachment := payload.DL || isForceAttachmentRiskyMIME(mimeType)
	if !payload.DL && !isSafeInlineMediaMIME(mimeType) && !isForceAttachmentRiskyMIME(mimeType) {
		s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusUnsupportedMediaType, payload.URL)
		writeError(w, http.StatusUnsupportedMediaType, "disallowed_media_type", "Unsupported media content type")
		return true
	}

	start, end, hasRange, rangeErr := mediavault.ParseByteRange(rangeHeader, byteSize)
	if rangeErr != nil {
		if errors.Is(rangeErr, mediavault.ErrRangeUnsatisfiable) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", byteSize))
			s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusRequestedRangeNotSatisfiable, payload.URL)
			writeError(w, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "Requested range not satisfiable")
			return true
		}
		s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusBadRequest, payload.URL)
		writeError(w, http.StatusBadRequest, "invalid_range", "Invalid Range header")
		return true
	}

	// If ?static=1 was requested for a sticker whose StaticBlobID wasn't populated,
	// extract frame 0 from the stored APNG blob on the fly.
	if staticOnly && strings.TrimSpace(payload.StaticBlobID) == "" && !hasRange && strings.EqualFold(mimeType, mimeImagePNG) && byteSize <= mediacodec.StickerAPNGMaxZIPBytes {
		var buf bytes.Buffer
		if byteSize > 0 {
			buf.Grow(int(byteSize))
		}
		if readErr := s.mediaVault.ReadRange(r.Context(), storageKey, blobAcct, shaHex, byteSize, 0, -1, &buf); readErr != nil {
			if errors.Is(readErr, mediavault.ErrBlobNotFound) {
				s.markBlobEvicted(r.Context(), effectiveBlobID, accountID)
				return false
			}
			s.logger.Warn("mediaarchive read static fallback failed", "blob_id", effectiveBlobID, "error", readErr)
			s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeImagePNG, http.StatusBadGateway, payload.URL)
			writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived media")
			return true
		}
		outBytes := buf.Bytes()
		if mediacodec.IsAnimatedPNG(outBytes) || mediacodec.IsHorizontalSpritePNG(outBytes) {
			if extracted, exErr := mediacodec.ExtractStaticPNGFromAPNG(outBytes); exErr == nil {
				outBytes = extracted
			}
		}
		if maxObj := s.mediaCache.maxObjectBytesLimit(); maxObj > 0 && int64(len(outBytes)) <= maxObj {
			s.mediaCache.setOwned(archiveCacheKey, outBytes, mimeImagePNG, time.Now())
		}
		s.touchBlobAccessAsync(r.Context(), effectiveBlobID)
		s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeImagePNG, http.StatusOK, payload.URL)
		writeInlineMediaResponse(w, mimeImagePNG, outBytes, varyAccept)
		return true
	}

	// Serve small safe inline archived blobs through RAM cache so repeated chat scrolls
	// avoid repeated SQLite lookups + AES-GCM decryptions.
	if !hasRange && !forceAttachment && s.mediaCache != nil && byteSize > 0 && byteSize <= s.mediaCache.maxObjectBytesLimit() {
		var buf bytes.Buffer
		buf.Grow(int(byteSize))
		if readErr := s.mediaVault.ReadRange(r.Context(), storageKey, blobAcct, shaHex, byteSize, 0, -1, &buf); readErr != nil {
			if errors.Is(readErr, mediavault.ErrBlobNotFound) {
				s.markBlobEvicted(r.Context(), effectiveBlobID, accountID)
				return false
			}
			s.logger.Warn("mediaarchive read cached failed", "blob_id", effectiveBlobID, "error", readErr)
			s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusBadGateway, payload.URL)
			writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived media")
			return true
		}
		outBytes := buf.Bytes()
		s.mediaCache.setOwned(archiveCacheKey, outBytes, mimeType, time.Now())
		s.touchBlobAccessAsync(r.Context(), effectiveBlobID)
		s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusOK, payload.URL)
		writeInlineMediaResponse(w, mimeType, outBytes, varyAccept || strings.EqualFold(mimeType, "image/jxl"))
		return true
	}

	statusCode := http.StatusOK
	contentLen := byteSize
	if hasRange {
		statusCode = http.StatusPartialContent
		contentLen = end - start + 1
	}

	lw := &lazyArchiveResponseWriter{
		w:      w,
		status: statusCode,
		prepare: func(h http.Header) {
			h.Set("Content-Type", mimeType)
			h.Set("X-Content-Type-Options", "nosniff")
			if varyAccept || strings.EqualFold(mimeType, "image/jxl") {
				h.Set("Vary", "Accept")
			}
			if forceAttachment {
				h.Set("Cache-Control", "private, max-age=600, immutable")
			} else {
				h.Set("Cache-Control", "private, max-age=3600, immutable")
			}
			h.Set("Accept-Ranges", "bytes")
			h.Set("Content-Length", strconv.FormatInt(contentLen, 10))
			if hasRange {
				h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, byteSize))
			}
			if forceAttachment {
				h.Set("Content-Disposition", buildSafeAttachmentDisposition(payload.URL))
				h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
			} else {
				h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
				h.Del("Content-Disposition")
			}
		},
	}

	readErr := s.mediaVault.ReadRange(r.Context(), storageKey, blobAcct, shaHex, byteSize, start, end, lw)
	if readErr != nil {
		if !lw.wroteHeader && errors.Is(readErr, mediavault.ErrBlobNotFound) {
			s.markBlobEvicted(r.Context(), effectiveBlobID, accountID)
			return false
		}
		if !lw.wroteHeader {
			s.logger.Warn("mediaarchive read failed", "blob_id", effectiveBlobID, "error", readErr)
			s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, http.StatusBadGateway, payload.URL)
			writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived media")
		}
		return true
	}
	lw.finalizeEmpty()
	s.touchBlobAccessAsync(r.Context(), effectiveBlobID)
	s.logMediaProxyDecision(r.Context(), false, true, acceptsJXL, jxlRewritten, mimeType, statusCode, payload.URL)
	return true
}

func (s *Server) markBlobEvicted(ctx context.Context, blobID, accountID string) {
	if s.mediaCache != nil && accountID != "" && blobID != "" {
		baseKey := accountID + "\x00blob\x00" + blobID
		s.mediaCache.deleteKey(baseKey)
		s.mediaCache.deleteKey(baseKey + "\x00static")
	}
	if s.db == nil || blobID == "" {
		return
	}
	wCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, _ = s.db.SQL().ExecContext(wCtx, `
		UPDATE media_blobs
		SET status = 'evicted', storage_backend = 'none'
		WHERE id = ?
	`, blobID)
	s.db.MarkDirty()
}

const (
	blobTouchThrottleSeconds = 300 // at most once every 5 min per blob
	blobTouchFlushInterval   = 60 * time.Second
	blobTouchMaxPending      = 2048
)

func (s *Server) touchBlobAccessAsync(_ context.Context, blobID string) {
	if s.db == nil || blobID == "" {
		return
	}
	now := time.Now().UTC().Unix()
	s.blobTouchMu.Lock()
	if s.blobTouchPending == nil {
		s.blobTouchPending = make(map[string]int64)
	}
	if s.blobTouchLast == nil {
		s.blobTouchLast = make(map[string]int64)
	}
	if last, ok := s.blobTouchLast[blobID]; ok && now-last < blobTouchThrottleSeconds {
		s.blobTouchMu.Unlock()
		return
	}
	if len(s.blobTouchPending) < blobTouchMaxPending {
		s.blobTouchPending[blobID] = now
		s.blobTouchLast[blobID] = now
	}
	if len(s.blobTouchLast) > blobTouchMaxPending*2 {
		cutoff := now - blobTouchThrottleSeconds
		for id, ts := range s.blobTouchLast {
			if ts < cutoff {
				delete(s.blobTouchLast, id)
			}
		}
	}
	s.blobTouchMu.Unlock()
}

func (s *Server) flushPendingBlobTouches(ctx context.Context) {
	ticker := time.NewTicker(blobTouchFlushInterval)
	defer ticker.Stop()

	flush := func(parentCtx context.Context) {
		if s.db == nil {
			return
		}
		s.blobTouchMu.Lock()
		if len(s.blobTouchPending) == 0 {
			s.blobTouchMu.Unlock()
			return
		}
		batch := s.blobTouchPending
		s.blobTouchPending = make(map[string]int64)
		s.blobTouchMu.Unlock()

		wCtx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), 5*time.Second)
		defer cancel()
		tx, err := s.db.SQL().BeginTx(wCtx, nil)
		if err != nil {
			return
		}
		stmt, err := tx.PrepareContext(wCtx, `UPDATE media_blobs SET last_accessed_at = ? WHERE id = ?`)
		if err != nil {
			_ = tx.Rollback()
			return
		}
		defer func() { _ = stmt.Close() }()
		for id, ts := range batch {
			_, _ = stmt.ExecContext(wCtx, ts, id)
		}
		_ = tx.Commit()
	}

	for {
		select {
		case <-ctx.Done():
			flush(ctx)
			return
		case <-ticker.C:
			flush(ctx)
		}
	}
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

	explicitAccept := strings.TrimSpace(r.Header.Get("Accept"))
	lowerAccept := strings.ToLower(explicitAccept)
	acceptsJXL := strings.Contains(lowerAccept, "image/jxl")
	rejectsRawJXL := !payload.DL && explicitAccept != "" &&
		!strings.EqualFold(explicitAccept, "*/*") &&
		!strings.EqualFold(explicitAccept, "image/*") &&
		!acceptsJXL
	preferJXLCompat := !payload.DL && !acceptsJXL
	fetchURL, hasJXLCompat := mediacodec.ResolveZaloJXLCompatURL(payload.URL, preferJXLCompat)
	_, isZaloJXL := mediacodec.ResolveZaloJXLCompatURL(payload.URL, true)
	varyAccept := !payload.DL && (hasJXLCompat || isZaloJXL)

	// Archive-First: stream decrypted bytes from MediaVault without touching Zalo CDN.
	if s.tryServeFromArchive(w, r, accountID, payload, rangeHeader, staticOnly, rejectsRawJXL, varyAccept, acceptsJXL, hasJXLCompat) {
		return
	}

	goneKey := accountID + "\x00gone\x00" + payload.URL
	if s.mediaCache != nil {
		if goneStatus, isGone := s.mediaCache.getGone(goneKey, time.Now()); isGone {
			if varyAccept {
				w.Header().Set("Vary", "Accept")
			}
			s.logMediaProxyDecision(r.Context(), true, false, acceptsJXL, hasJXLCompat, "", goneStatus, fetchURL)
			writeError(w, goneStatus, "media_expired", "Media expired on upstream CDN")
			return
		}
	}

	isZaloSticker := !payload.DL && rangeHeader == "" && isZaloStickerAssetURL(fetchURL)
	cacheable := !payload.DL && rangeHeader == "" && s.mediaCache != nil && s.mediaCache.maxObjectBytesLimit() > 0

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
			if rejectsRawJXL && strings.EqualFold(hit.mime, "image/jxl") {
				w.Header().Set("Vary", "Accept")
				s.logMediaProxyDecision(r.Context(), true, false, acceptsJXL, hasJXLCompat, hit.mime, http.StatusNotAcceptable, fetchURL)
				writeError(w, http.StatusNotAcceptable, "unsupported_image_format", "Browser does not accept image/jxl")
				return
			}
			s.logMediaProxyDecision(r.Context(), true, false, acceptsJXL, hasJXLCompat, hit.mime, http.StatusOK, fetchURL)
			writeInlineMediaResponse(w, hit.mime, hit.data, varyAccept || strings.EqualFold(hit.mime, "image/jxl"))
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
			s.logMediaProxyDecision(r.Context(), false, false, acceptsJXL, hasJXLCompat, cached.mime, http.StatusOK, fetchURL)
			writeInlineMediaResponse(w, cached.mime, cached.data, varyAccept)
			return
		}
		if stErr != nil && !errors.Is(stErr, errBypassMediaCache) {
			s.logMediaProxyPayloadFetchDecision(r.Context(), acceptsJXL, hasJXLCompat, fetchURL, stErr)
			s.writeMediaProxyPayloadFetchError(w, accountID, targetHost, payload.URL, stErr)
			return
		}
	}

	// Deduplicate concurrent cold fetches for identical account-scoped avatars/stickers/thumbnails.
	// Only small safe inline images (<= maxObjectBytes) are buffered and shared via singleflight;
	// larger media, risky MIMEs (SVG/PDF), non-image extensions, and range requests bypass and stream independently per request.
	if cacheable && !isZaloSticker && !isUnlikelySmallInlineImageURL(fetchURL) {
		cached, canceled, sfErr := s.fetchAndCacheSmallImage(r.Context(), cacheKey, fetchURL, rejectsRawJXL)
		if canceled {
			return
		}
		if sfErr == nil && cached != nil {
			s.logMediaProxyDecision(r.Context(), false, false, acceptsJXL, hasJXLCompat, cached.mime, http.StatusOK, fetchURL)
			writeInlineMediaResponse(w, cached.mime, cached.data, varyAccept || strings.EqualFold(cached.mime, "image/jxl"))
			return
		}
		if sfErr != nil && hasJXLCompat && !rejectsRawJXL && !errors.Is(sfErr, errBypassMediaCache) {
			// Sibling .jpg unavailable on Zalo CDN; fall back to the original .jxl asset.
			fetchURL = payload.URL
			hasJXLCompat = false
			cacheKey = accountID + "\x00" + fetchURL
			if hit, ok := s.mediaCache.get(cacheKey, time.Now()); ok {
				s.logMediaProxyDecision(r.Context(), true, false, acceptsJXL, hasJXLCompat, hit.mime, http.StatusOK, fetchURL)
				writeInlineMediaResponse(w, hit.mime, hit.data, varyAccept || strings.EqualFold(hit.mime, "image/jxl"))
				return
			}
			cached, canceled, sfErr = s.fetchAndCacheSmallImage(r.Context(), cacheKey, fetchURL, rejectsRawJXL)
			if canceled {
				return
			}
			if sfErr == nil && cached != nil {
				s.logMediaProxyDecision(r.Context(), false, false, acceptsJXL, hasJXLCompat, cached.mime, http.StatusOK, fetchURL)
				writeInlineMediaResponse(w, cached.mime, cached.data, varyAccept || strings.EqualFold(cached.mime, "image/jxl"))
				return
			}
		}
		if sfErr != nil && !errors.Is(sfErr, errBypassMediaCache) {
			if varyAccept || errors.Is(sfErr, errJXLNotAcceptable) {
				w.Header().Set("Vary", "Accept")
			}
			if errors.Is(sfErr, errJXLNotAcceptable) {
				s.logMediaProxyDecision(r.Context(), false, false, acceptsJXL, hasJXLCompat, "image/jxl", http.StatusNotAcceptable, fetchURL)
				writeError(w, http.StatusNotAcceptable, "unsupported_image_format", "Browser does not accept image/jxl")
				return
			}
			goneTarget := payload.URL
			if hasJXLCompat {
				goneTarget = fetchURL
			}
			s.logMediaProxyPayloadFetchDecision(r.Context(), acceptsJXL, hasJXLCompat, goneTarget, sfErr)
			s.writeMediaProxyPayloadFetchError(w, accountID, targetHost, goneTarget, sfErr)
			return
		}
	}

	maxBytes := int64(mediaProxyMaxBytes)
	if rangeHeader != "" {
		maxBytes = mediaProxyRangeBytes
	}

	streamRes, err := s.fetcher.FetchStream(r.Context(), fetchURL, maxBytes, rangeHeader)
	if err != nil && hasJXLCompat && !rejectsRawJXL {
		fetchURL = payload.URL
		hasJXLCompat = false
		streamRes, err = s.fetcher.FetchStream(r.Context(), fetchURL, maxBytes, rangeHeader)
	}
	if err != nil {
		if varyAccept {
			w.Header().Set("Vary", "Accept")
		}
		goneTarget := payload.URL
		if hasJXLCompat {
			goneTarget = fetchURL
		}
		s.logMediaProxyPayloadFetchDecision(r.Context(), acceptsJXL, hasJXLCompat, goneTarget, err)
		s.writeMediaProxyPayloadFetchError(w, accountID, targetHost, goneTarget, err)
		return
	}
	defer func() { _ = streamRes.Body.Close() }()
	s.writeMediaProxyStream(r.Context(), w, accountID, targetHost, fetchURL, payload, streamRes, rejectsRawJXL, varyAccept, acceptsJXL, hasJXLCompat)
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
			if staticOnly {
				if extracted, exErr := mediacodec.ExtractStaticPNGFromAPNG(bodyBytes); exErr == nil {
					outData = extracted
				}
			}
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

	if maxObj := s.mediaCache.maxObjectBytesLimit(); maxObj > 0 && len(outData) > 0 && int64(len(outData)) <= maxObj {
		s.mediaCache.setOwned(cacheKey, outData, outMIME, time.Now())
	}
	return &cachedMediaObject{data: outData, mime: outMIME}, nil
}

func (s *Server) fetchAndCacheSmallImage(ctx context.Context, cacheKey, targetURL string, rejectsRawJXL bool) (*cachedMediaObject, bool, error) {
	baseCtx := context.WithoutCancel(ctx)
	sfKey := cacheKey
	if rejectsRawJXL {
		sfKey += "\x00nojxl"
	}
	ch := s.mediaCache.sf.DoChan(sfKey, func() (any, error) {
		return s.loadSmallImageForCache(baseCtx, cacheKey, targetURL, rejectsRawJXL)
	})
	select {
	case <-ctx.Done():
		return nil, true, nil
	case res := <-ch:
		cached, _ := res.Val.(*cachedMediaObject)
		return cached, false, res.Err
	}
}

func (s *Server) loadSmallImageForCache(baseCtx context.Context, cacheKey, targetURL string, rejectsRawJXL bool) (*cachedMediaObject, error) {
	if hit, ok := s.mediaCache.get(cacheKey, time.Now()); ok {
		if rejectsRawJXL && strings.EqualFold(hit.mime, "image/jxl") {
			return nil, errJXLNotAcceptable
		}
		return &hit, nil
	}
	maxObj := s.mediaCache.maxObjectBytesLimit()
	if maxObj <= 0 {
		return nil, errBypassMediaCache
	}
	fetchCtx, cancel := context.WithTimeout(baseCtx, 15*time.Second)
	defer cancel()

	streamRes, fetchErr := s.fetcher.FetchStream(fetchCtx, targetURL, mediaProxyMaxBytes, "")
	if fetchErr != nil {
		return nil, fetchErr
	}
	defer func() { _ = streamRes.Body.Close() }()

	detectedMIME := streamRes.DetectedMIME
	if rejectsRawJXL && strings.EqualFold(detectedMIME, "image/jxl") {
		return nil, errJXLNotAcceptable
	}
	isCandidateImage := streamRes.StatusCode == http.StatusOK &&
		strings.HasPrefix(strings.ToLower(detectedMIME), "image/") &&
		isSafeInlineMediaMIME(detectedMIME) &&
		!isForceAttachmentRiskyMIME(detectedMIME) &&
		streamRes.ContentLength <= maxObj
	if !isCandidateImage {
		return nil, errBypassMediaCache
	}
	bodyBytes, readErr := io.ReadAll(io.LimitReader(streamRes.Body, maxObj+1))
	if readErr != nil {
		return nil, readErr
	}
	if int64(len(bodyBytes)) > maxObj {
		return nil, errBypassMediaCache
	}
	if len(bodyBytes) > 0 {
		s.mediaCache.setOwned(cacheKey, bodyBytes, detectedMIME, time.Now())
	}
	return &cachedMediaObject{data: bodyBytes, mime: detectedMIME}, nil
}

func writeInlineMediaResponse(w http.ResponseWriter, detectedMIME string, body []byte, varyAccept bool) {
	h := w.Header()
	h.Set("Content-Type", detectedMIME)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=3600, immutable")
	if varyAccept || strings.EqualFold(detectedMIME, "image/jxl") {
		h.Set("Vary", "Accept")
	}
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Del("Content-Disposition")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func ifNoneMatchMatches(headerVal, etag string) bool {
	if etag == "" || strings.TrimSpace(headerVal) == "" {
		return false
	}
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "W/")
		return strings.TrimSpace(s)
	}
	want := norm(etag)
	for part := range strings.SplitSeq(headerVal, ",") {
		cand := norm(part)
		if cand == "*" || cand == want {
			return true
		}
	}
	return false
}

func (s *Server) handleMediaBlob(w http.ResponseWriter, r *http.Request) {
	if s.mediaVault == nil {
		writeError(w, http.StatusServiceUnavailable, "media_vault_unavailable", "Media archive vault unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	blobID := strings.TrimSpace(r.PathValue("blob_id"))
	if blobID == "" {
		writeError(w, http.StatusBadRequest, "invalid_blob_id", "blob_id is required")
		return
	}

	var (
		blobAcct   string
		shaHex     string
		originURL  string
		mimeType   string
		byteSize   int64
		storageKey string
	)
	err := s.db.SQL().QueryRowContext(r.Context(), `
		SELECT account_id, sha256, origin_url, mime_type, byte_size, storage_key
		FROM media_blobs
		WHERE id = ? AND (account_id = ? OR account_id = '') AND status = 'stored'
		LIMIT 1
	`, blobID, accountID).Scan(&blobAcct, &shaHex, &originURL, &mimeType, &byteSize, &storageKey)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && strings.TrimSpace(storageKey) == "") {
		writeError(w, http.StatusNotFound, "blob_not_found", "Archived media blob not found")
		return
	}
	if err != nil {
		s.writeInternalError(w, "blob_lookup_failed", "Failed to load media blob", err)
		return
	}

	if strings.TrimSpace(mimeType) == "" {
		mimeType = mimeOctetStream
	}
	dl := strings.TrimSpace(r.URL.Query().Get("dl")) == "1"
	forceAttachment := dl || isForceAttachmentRiskyMIME(mimeType)
	if !dl && !isSafeInlineMediaMIME(mimeType) && !isForceAttachmentRiskyMIME(mimeType) {
		writeError(w, http.StatusUnsupportedMediaType, "disallowed_media_type", "Unsupported media content type")
		return
	}

	staticOnly := strings.TrimSpace(r.URL.Query().Get("static")) == "1"
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))

	var etag string
	if strings.TrimSpace(shaHex) != "" {
		if staticOnly {
			etag = `"` + strings.TrimSpace(shaHex) + `-static"`
		} else {
			etag = `"` + strings.TrimSpace(shaHex) + `"`
		}
	}
	if etag != "" && rangeHeader == "" && ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
		h := w.Header()
		h.Set("ETag", etag)
		h.Set("Cache-Control", "private, max-age=86400, immutable")
		h.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if staticOnly && rangeHeader == "" && strings.EqualFold(mimeType, mimeImagePNG) && byteSize <= mediacodec.StickerAPNGMaxZIPBytes {
		blobCacheKey := accountID + "\x00blob\x00" + blobID + "\x00static"
		var outBytes []byte
		if s.mediaCache != nil {
			if hit, ok := s.mediaCache.get(blobCacheKey, time.Now()); ok {
				outBytes = hit.data
			}
		}
		if len(outBytes) == 0 {
			var buf bytes.Buffer
			if byteSize > 0 {
				buf.Grow(int(byteSize))
			}
			if readErr := s.mediaVault.ReadRange(r.Context(), storageKey, blobAcct, shaHex, byteSize, 0, -1, &buf); readErr != nil {
				if errors.Is(readErr, mediavault.ErrBlobNotFound) {
					s.markBlobEvicted(r.Context(), blobID, accountID)
					writeError(w, http.StatusNotFound, "blob_not_found", "Archived media blob not found")
					return
				}
				s.logger.Warn("media blob static read failed", "blob_id", blobID, "error", readErr)
				writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived media")
				return
			}
			outBytes = buf.Bytes()
			if mediacodec.IsAnimatedPNG(outBytes) || mediacodec.IsHorizontalSpritePNG(outBytes) {
				if extracted, exErr := mediacodec.ExtractStaticPNGFromAPNG(outBytes); exErr == nil {
					outBytes = extracted
				}
			}
			if maxObj := s.mediaCache.maxObjectBytesLimit(); maxObj > 0 && int64(len(outBytes)) <= maxObj {
				s.mediaCache.setOwned(blobCacheKey, outBytes, mimeImagePNG, time.Now())
			}
		}
		s.touchBlobAccessAsync(r.Context(), blobID)
		h := w.Header()
		h.Set("Content-Type", mimeImagePNG)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, max-age=86400, immutable")
		if etag != "" {
			h.Set("ETag", etag)
		}
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Length", strconv.Itoa(len(outBytes)))
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Del("Content-Disposition")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(outBytes)
		return
	}

	if !forceAttachment && rangeHeader == "" && s.mediaCache != nil && byteSize > 0 && byteSize <= s.mediaCache.maxObjectBytesLimit() {
		blobCacheKey := accountID + "\x00blob\x00" + blobID
		var outBytes []byte
		if hit, ok := s.mediaCache.get(blobCacheKey, time.Now()); ok {
			outBytes = hit.data
		} else {
			var buf bytes.Buffer
			buf.Grow(int(byteSize))
			if readErr := s.mediaVault.ReadRange(r.Context(), storageKey, blobAcct, shaHex, byteSize, 0, -1, &buf); readErr != nil {
				if errors.Is(readErr, mediavault.ErrBlobNotFound) {
					s.markBlobEvicted(r.Context(), blobID, accountID)
					writeError(w, http.StatusNotFound, "blob_not_found", "Archived media blob not found")
					return
				}
				s.logger.Warn("media blob cached read failed", "blob_id", blobID, "error", readErr)
				writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived media")
				return
			}
			outBytes = buf.Bytes()
			s.mediaCache.setOwned(blobCacheKey, outBytes, mimeType, time.Now())
		}
		s.touchBlobAccessAsync(r.Context(), blobID)
		h := w.Header()
		h.Set("Content-Type", mimeType)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, max-age=86400, immutable")
		if etag != "" {
			h.Set("ETag", etag)
		}
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Length", strconv.Itoa(len(outBytes)))
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Del("Content-Disposition")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(outBytes)
		return
	}

	start, end, hasRange, rangeErr := mediavault.ParseByteRange(rangeHeader, byteSize)
	if rangeErr != nil {
		if errors.Is(rangeErr, mediavault.ErrRangeUnsatisfiable) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", byteSize))
			writeError(w, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "Requested range not satisfiable")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_range", "Invalid Range header")
		return
	}

	statusCode := http.StatusOK
	contentLen := byteSize
	if hasRange {
		statusCode = http.StatusPartialContent
		contentLen = end - start + 1
	}

	lw := &lazyArchiveResponseWriter{
		w:      w,
		status: statusCode,
		prepare: func(h http.Header) {
			h.Set("Content-Type", mimeType)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Cache-Control", "private, max-age=86400, immutable")
			if etag != "" {
				h.Set("ETag", etag)
			}
			h.Set("Accept-Ranges", "bytes")
			h.Set("Content-Length", strconv.FormatInt(contentLen, 10))
			if hasRange {
				h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, byteSize))
			}
			if forceAttachment {
				h.Set("Content-Disposition", buildSafeAttachmentDisposition(originURL))
				h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
			} else {
				h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
				h.Del("Content-Disposition")
			}
		},
	}

	readErr := s.mediaVault.ReadRange(r.Context(), storageKey, blobAcct, shaHex, byteSize, start, end, lw)
	if readErr != nil {
		if !lw.wroteHeader && errors.Is(readErr, mediavault.ErrBlobNotFound) {
			s.markBlobEvicted(r.Context(), blobID, accountID)
			writeError(w, http.StatusNotFound, "blob_not_found", "Archived media blob not found")
			return
		}
		if !lw.wroteHeader {
			s.logger.Warn("media blob read failed", "blob_id", blobID, "error", readErr)
			writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived media")
		}
		return
	}
	lw.finalizeEmpty()
	s.touchBlobAccessAsync(r.Context(), blobID)
}

func (s *Server) readArchivedBlobBytes(ctx context.Context, accountID, blobID string, maxBytes int64) ([]byte, string, string, error) {
	if s.mediaVault == nil || strings.TrimSpace(blobID) == "" {
		return nil, "", "", mediavault.ErrBlobNotFound
	}
	var (
		blobAcct   string
		shaHex     string
		originURL  string
		mimeType   string
		byteSize   int64
		storageKey string
	)
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT account_id, sha256, origin_url, mime_type, byte_size, storage_key
		FROM media_blobs
		WHERE id = ? AND (account_id = ? OR account_id = '') AND status = 'stored'
		LIMIT 1
	`, blobID, accountID).Scan(&blobAcct, &shaHex, &originURL, &mimeType, &byteSize, &storageKey)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && strings.TrimSpace(storageKey) == "") {
		return nil, "", "", mediavault.ErrBlobNotFound
	}
	if err != nil {
		return nil, "", "", err
	}
	if byteSize > maxBytes {
		return nil, "", "", docpreview.ErrDocumentTooLarge
	}
	var buf bytes.Buffer
	if readErr := s.mediaVault.ReadRange(ctx, storageKey, blobAcct, shaHex, byteSize, 0, -1, &buf); readErr != nil {
		if errors.Is(readErr, mediavault.ErrBlobNotFound) {
			s.markBlobEvicted(ctx, blobID, accountID)
		}
		return nil, "", "", readErr
	}
	s.touchBlobAccessAsync(ctx, blobID)
	return buf.Bytes(), mimeType, originURL, nil
}

func extractAccountBlobIDFromURL(rawURL, accountID string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	prefixes := []string{
		"/api/v1/zalo/accounts/" + url.PathEscape(strings.TrimSpace(accountID)) + "/media/blob/",
		"/api/v1/zalo/accounts/" + strings.TrimSpace(accountID) + "/media/blob/",
	}
	for _, prefix := range prefixes {
		if rest, ok := strings.CutPrefix(u.Path, prefix); ok {
			if rest != "" && !strings.Contains(rest, "/") {
				if unesc, err := url.PathUnescape(rest); err == nil && unesc != "" {
					return unesc, true
				}
				return rest, true
			}
		}
	}
	return "", false
}

func (s *Server) handleMediaPreview(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	if s.previewSem != nil {
		select {
		case s.previewSem <- struct{}{}:
			defer func() { <-s.previewSem }()
		case <-r.Context().Done():
			return
		}
	}

	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	fileName := sanitizePreviewQueryFilename(r.URL.Query().Get("filename"))
	mimeHint := sanitizePreviewQueryMIME(r.URL.Query().Get("mime"))

	var (
		data         []byte
		detectedMIME string
		originURL    string
	)

	// Path A: Direct archived blob URL belonging to this exact account.
	if blobID, ok := extractAccountBlobIDFromURL(rawURL, accountID); ok {
		b, m, orig, err := s.readArchivedBlobBytes(r.Context(), accountID, blobID, docpreview.MaxInputBytes)
		if err != nil {
			if errors.Is(err, docpreview.ErrDocumentTooLarge) {
				writeError(w, http.StatusRequestEntityTooLarge, "document_too_large", "Document exceeds preview size limit")
				return
			}
			if errors.Is(err, mediavault.ErrBlobNotFound) {
				writeError(w, http.StatusNotFound, "blob_not_found", "Archived document not found")
				return
			}
			writeError(w, http.StatusBadGateway, "media_archive_read_failed", "Failed to read archived document")
			return
		}
		data = b
		detectedMIME = m
		originURL = orig
	} else {
		// Path B: HMAC-signed media proxy URL or token belonging to this exact account.
		if s.mediaSigner == nil || s.fetcher == nil {
			writeError(w, http.StatusServiceUnavailable, "media_proxy_unavailable", "Media preview unavailable")
			return
		}
		if token == "" && rawURL != "" {
			u, parseErr := url.Parse(rawURL)
			if parseErr == nil {
				expectedEsc := "/api/v1/zalo/accounts/" + url.PathEscape(accountID) + "/media/proxy"
				expectedRaw := "/api/v1/zalo/accounts/" + accountID + "/media/proxy"
				if u.Path == expectedEsc || u.Path == expectedRaw {
					token = strings.TrimSpace(u.Query().Get("token"))
				}
			}
		}
		if token == "" {
			writeError(w, http.StatusForbidden, "invalid_media_token", "Signed media proxy token is required for preview")
			return
		}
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
		originURL = payload.URL

		// Archive-first if the token references an archived blob.
		if payload.BlobID != "" && s.mediaVault != nil {
			if b, m, _, arcErr := s.readArchivedBlobBytes(r.Context(), accountID, payload.BlobID, docpreview.MaxInputBytes); arcErr == nil && len(b) > 0 {
				data = b
				detectedMIME = m
			} else if errors.Is(arcErr, docpreview.ErrDocumentTooLarge) {
				writeError(w, http.StatusRequestEntityTooLarge, "document_too_large", "Document exceeds preview size limit")
				return
			}
		}

		// Fallback to SSRF-hardened bounded fetch from Zalo CDN with a strict 20s deadline.
		if len(data) == 0 {
			fetchCtx, fetchCancel := context.WithTimeout(r.Context(), 20*time.Second)
			fetched, m, fetchErr := s.fetchBoundedBytes(fetchCtx, payload.URL, docpreview.MaxInputBytes)
			fetchCancel()
			if fetchErr != nil {
				targetHost := ""
				if parsed, parseErr := url.Parse(payload.URL); parseErr == nil {
					targetHost = parsed.Hostname()
				}
				s.writeMediaProxyFetchError(w, accountID, targetHost, fetchErr)
				return
			}
			data = fetched
			detectedMIME = m
		}
	}

	if fileName == "" && originURL != "" {
		if parsed, err := url.Parse(originURL); err == nil {
			base := path.Base(parsed.Path)
			if base != "" && base != "." && base != "/" {
				if unesc, uErr := url.PathUnescape(base); uErr == nil && unesc != "" {
					fileName = unesc
				} else {
					fileName = base
				}
			}
		}
	}
	effectiveMIME := mimeHint
	if effectiveMIME == "" {
		effectiveMIME = detectedMIME
	}

	preview, err := docpreview.Extract(fileName, effectiveMIME, data)
	if err != nil {
		if errors.Is(err, docpreview.ErrDocumentTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "document_too_large", "Document exceeds preview size limit")
			return
		}
		if errors.Is(err, docpreview.ErrUnsupportedFormat) {
			writeError(w, http.StatusUnsupportedMediaType, "unsupported_document_format", "Document format is not supported for inline preview")
			return
		}
		s.logger.Warn("media preview extraction failed",
			"account_id", accountID,
			"file_name", fileName,
			"mime", effectiveMIME,
			"byte_size", len(data),
			"error", err,
		)
		writeError(w, http.StatusUnprocessableEntity, "document_preview_failed", fmt.Sprintf("Failed to parse document for preview: %v", err))
		return
	}

	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, preview)
}

func sanitizePreviewQueryFilename(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	clean = path.Base(clean)
	if clean == "." || clean == "/" {
		return ""
	}
	var b strings.Builder
	for _, r := range clean {
		if r >= 0x20 && r != 0x7f && r != '<' && r != '>' {
			b.WriteRune(r)
			if b.Len() >= 255 {
				break
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func sanitizePreviewQueryMIME(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(clean)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(mediaType))
}

func (s *Server) writeMediaProxyFetchError(w http.ResponseWriter, accountID, targetHost string, err error) {
	s.writeMediaProxyPayloadFetchError(w, accountID, targetHost, "", err)
}

func (s *Server) logMediaProxyPayloadFetchDecision(ctx context.Context, acceptJXL, jxlRewritten bool, targetURL string, err error) {
	if s.logger == nil || !s.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	statusCode := http.StatusBadGateway
	var httpErr *netguard.HTTPStatusError
	switch {
	case errors.Is(err, netguard.ErrDisallowedURL), errors.Is(err, netguard.ErrDisallowedIP), errors.Is(err, netguard.ErrTooManyRedirects):
		statusCode = http.StatusForbidden
	case errors.Is(err, netguard.ErrInvalidRange):
		statusCode = http.StatusBadRequest
	case errors.Is(err, netguard.ErrRangeNotSatisfiable):
		statusCode = http.StatusRequestedRangeNotSatisfiable
	case errors.Is(err, netguard.ErrTooLarge):
		statusCode = http.StatusRequestEntityTooLarge
	case errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusGone):
		statusCode = httpErr.StatusCode
	}
	s.logMediaProxyDecision(ctx, false, false, acceptJXL, jxlRewritten, "", statusCode, targetURL)
}

func (s *Server) writeMediaProxyPayloadFetchError(w http.ResponseWriter, accountID, targetHost, targetURL string, err error) {
	var httpErr *netguard.HTTPStatusError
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
	case errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusNotFound || httpErr.StatusCode == http.StatusGone):
		if s.mediaCache != nil && accountID != "" && targetURL != "" {
			s.mediaCache.setGone(accountID+"\x00gone\x00"+targetURL, httpErr.StatusCode, time.Now())
		}
		s.logger.Info("media proxy upstream asset expired", "account_id", accountID, "host", targetHost, "status", httpErr.StatusCode)
		writeError(w, httpErr.StatusCode, "media_expired", "Media expired on upstream CDN")
	default:
		s.logger.Warn("media proxy upstream fetch failed", "account_id", accountID, "host", targetHost, "error", err)
		writeError(w, http.StatusBadGateway, "media_fetch_failed", "Failed to fetch upstream media")
	}
}

func (s *Server) writeMediaProxyStream(ctx context.Context, w http.ResponseWriter, accountID, targetHost, fetchURL string, payload MediaProxyPayload, streamRes *netguard.StreamResult, rejectsRawJXL, varyAccept, acceptsJXL, jxlRewritten bool) {
	detectedMIME := streamRes.DetectedMIME
	if varyAccept || strings.EqualFold(detectedMIME, "image/jxl") {
		w.Header().Set("Vary", "Accept")
	}
	if rejectsRawJXL && strings.EqualFold(detectedMIME, "image/jxl") {
		s.logMediaProxyDecision(ctx, false, false, acceptsJXL, jxlRewritten, detectedMIME, http.StatusNotAcceptable, fetchURL)
		writeError(w, http.StatusNotAcceptable, "unsupported_image_format", "Browser does not accept image/jxl")
		return
	}
	forceAttachment := payload.DL || isForceAttachmentRiskyMIME(detectedMIME)
	if !payload.DL && !isSafeInlineMediaMIME(detectedMIME) && !isForceAttachmentRiskyMIME(detectedMIME) {
		s.logger.Warn("media proxy rejected unsupported MIME", "account_id", accountID, "host", targetHost, "mime", detectedMIME)
		s.logMediaProxyDecision(ctx, false, false, acceptsJXL, jxlRewritten, detectedMIME, http.StatusUnsupportedMediaType, fetchURL)
		writeError(w, http.StatusUnsupportedMediaType, "disallowed_media_type", "Unsupported media content type")
		return
	}

	s.logMediaProxyDecision(ctx, false, false, acceptsJXL, jxlRewritten, detectedMIME, streamRes.StatusCode, fetchURL)

	h := w.Header()
	h.Set("Content-Type", detectedMIME)
	h.Set("X-Content-Type-Options", "nosniff")
	if forceAttachment {
		h.Set("Cache-Control", "private, max-age=600, immutable")
	} else {
		h.Set("Cache-Control", "private, max-age=3600, immutable")
	}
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
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
	} else {
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Del("Content-Disposition")
	}

	w.WriteHeader(streamRes.StatusCode)
	_, _ = io.Copy(w, streamRes.Body)
}

type messageBlobLookup map[int]attachmentBlobRef // attachment_index -> refs

type attachmentBlobRef struct {
	PrimaryBlobID     string
	PrimaryStatus     string
	ThumbBlobID       string
	ThumbStatus       string
	StaticStickerBlob string
}

func (s *Server) batchLoadMessageBlobs(ctx context.Context, accountID string, messageIDs []string) map[string]messageBlobLookup {
	out := make(map[string]messageBlobLookup)
	if s.db == nil || len(messageIDs) == 0 {
		return out
	}
	const chunkSize = 200
	for chunk := range slices.Chunk(messageIDs, chunkSize) {
		s.loadMessageBlobChunk(ctx, accountID, chunk, out)
	}
	return out
}

func (s *Server) loadMessageBlobChunk(ctx context.Context, accountID string, chunk []string, out map[string]messageBlobLookup) {
	idsJSON, err := json.Marshal(chunk)
	if err != nil {
		return
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT mm.message_id, mm.attachment_index, mm.role, b.id, b.status
		FROM message_media mm
		JOIN media_blobs b ON b.id = mm.blob_id
		WHERE mm.account_id = ?
		  AND mm.message_id IN (SELECT value FROM json_each(?))
	`, accountID, string(idsJSON))
	if err != nil {
		return
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			msgID, role, blobID, status string
			attIdx                      int
		)
		if rows.Scan(&msgID, &attIdx, &role, &blobID, &status) != nil {
			continue
		}
		byIdx := out[msgID]
		if byIdx == nil {
			byIdx = make(messageBlobLookup)
			out[msgID] = byIdx
		}
		ref := byIdx[attIdx]
		switch role {
		case "primary":
			ref.PrimaryBlobID = blobID
			ref.PrimaryStatus = status
		case "thumb":
			ref.ThumbBlobID = blobID
			ref.ThumbStatus = status
		case "static_sticker":
			if status == blobStatusStored {
				ref.StaticStickerBlob = blobID
			}
		}
		byIdx[attIdx] = ref
	}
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
	type resolvedBlobPair struct {
		primaryBid string
		staticBid  string
		dl         bool
	}
	resolvedByURL := make(map[string]resolvedBlobPair)

	if msgID := strings.TrimSpace(req.MsgID); msgID != "" {
		var resolvedID, attsJSON, rawMetaJSON, msgType, contentText string
		if err := s.db.SQL().QueryRowContext(r.Context(), `
			SELECT id, attachments_json, raw_meta_json, msg_type, content_text
			FROM messages
			WHERE account_id = ? AND (id = ? OR zalo_msg_id = ?)
			LIMIT 1
		`, accountID, msgID, msgID).Scan(&resolvedID, &attsJSON, &rawMetaJSON, &msgType, &contentText); err == nil {
			blobLookup := s.batchLoadMessageBlobs(r.Context(), accountID, []string{resolvedID})[resolvedID]
			recordResolved := func(targetURL, primaryBid, staticBid string, dl bool) {
				if !isSafeProxyTargetURL(targetURL) {
					return
				}
				resolvedByURL[targetURL] = resolvedBlobPair{
					primaryBid: primaryBid,
					staticBid:  staticBid,
					dl:         dl,
				}
				if _, exists := resigned[targetURL]; !exists {
					resigned[targetURL] = s.mediaSigner.SignURLWithOptions(accountID, targetURL, primaryBid, staticBid, dl, 0)
				}
			}

			var atts []map[string]any
			if attsJSON != "" && attsJSON != "[]" {
				_ = json.Unmarshal([]byte(attsJSON), &atts)
			} else if rawMetaJSON != "" && rawMetaJSON != "[]" {
				_ = json.Unmarshal([]byte(rawMetaJSON), &atts)
			}
			for i, att := range atts {
				kind, _ := att["kind"].(string)
				if kind == "" {
					kind, _ = att["type"].(string)
				}
				ref := blobLookup[i]
				primaryBid := ""
				staticBid := ""
				thumbBid := ""
				if ref.PrimaryStatus == blobStatusStored {
					primaryBid = ref.PrimaryBlobID
					staticBid = ref.StaticStickerBlob
				}
				if ref.ThumbStatus == blobStatusStored {
					thumbBid = ref.ThumbBlobID
				}
				attURL, _ := att[keyURL].(string)
				if attURL != "" {
					recordResolved(attURL, primaryBid, staticBid, kind == keyFile)
				}
				if u, ok := att[keyThumbURL].(string); ok {
					tStatic := ""
					if kind == kindSticker && (u == "" || u == attURL || staticBid != "") {
						thumbBid = primaryBid
						tStatic = staticBid
					}
					recordResolved(u, thumbBid, tStatic, false)
				}
			}
			if len(atts) == 0 && (strings.HasPrefix(strings.TrimSpace(contentText), "{") || strings.HasPrefix(strings.TrimSpace(contentText), "\"{")) {
				_, parsedAtts := zalo.ParseWireContent(msgType, []byte(contentText))
				for i, pa := range parsedAtts {
					ref := blobLookup[i]
					primaryBid := ""
					staticBid := ""
					thumbBid := ""
					if ref.PrimaryStatus == blobStatusStored {
						primaryBid = ref.PrimaryBlobID
						staticBid = ref.StaticStickerBlob
					}
					if ref.ThumbStatus == blobStatusStored {
						thumbBid = ref.ThumbBlobID
					}
					recordResolved(pa.URL, primaryBid, staticBid, pa.Type == keyFile)
					tStatic := ""
					if pa.Type == kindSticker && (pa.ThumbURL == "" || pa.ThumbURL == pa.URL || staticBid != "") {
						thumbBid = primaryBid
						tStatic = staticBid
					}
					recordResolved(pa.ThumbURL, thumbBid, tStatic, false)
				}
			}
		}
	}

	for _, raw := range req.URLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		// (a) Existing server-signed media proxy URL whose HMAC verifies for accountID (expired allowed).
		if p, ok := s.mediaSigner.UnwrapProxyPayload(trimmed, accountID, false); ok {
			bid := p.BlobID
			sbid := p.StaticBlobID
			if resolved, hasResolved := resolvedByURL[p.URL]; hasResolved {
				if resolved.primaryBid != "" {
					bid = resolved.primaryBid
				}
				if resolved.staticBid != "" {
					sbid = resolved.staticBid
				}
			}
			if p.Avatar || (!p.DL && bid == "" && sbid == "" && p.FrameMs == 0 && s.isKnownAvatarURL(r.Context(), accountID, p.URL)) {
				if next := s.mediaSigner.SignAvatarURL(accountID, p.URL); next != "" {
					resigned[raw] = next
				}
				continue
			}
			if next := s.mediaSigner.SignURLWithOptions(accountID, p.URL, bid, sbid, p.DL, p.FrameMs); next != "" {
				resigned[raw] = next
			}
			continue
		}
		// (b) Raw HTTPS URL verified to belong to a persisted SQLite record for accountID.
		if isSafeProxyTargetURL(trimmed) {
			if resolved, ok := resolvedByURL[trimmed]; ok {
				if next := s.mediaSigner.SignURLWithOptions(accountID, trimmed, resolved.primaryBid, resolved.staticBid, resolved.dl, 0); next != "" {
					resigned[raw] = next
				}
				continue
			}
			if s.isKnownAvatarURL(r.Context(), accountID, trimmed) {
				if next := s.mediaSigner.SignAvatarURL(accountID, trimmed); next != "" {
					resigned[raw] = next
				}
				continue
			}
			if s.isKnownAccountMediaURL(r.Context(), accountID, trimmed) {
				if next := s.mediaSigner.SignURL(accountID, trimmed, false); next != "" {
					resigned[raw] = next
				}
				continue
			}
		}
		writeError(w, http.StatusForbidden, "unverified_media_url", "URL is not an authorized media asset for this account")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"urls": resigned})
}

func (s *Server) isKnownAvatarURL(ctx context.Context, accountID, targetURL string) bool {
	if s.db == nil || accountID == "" || targetURL == "" {
		return false
	}

	avatarChecks := []struct {
		query string
		args  []any
	}{
		{
			query: `SELECT 1 FROM zalo_accounts WHERE id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_contacts WHERE account_id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_groups WHERE account_id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_group_members WHERE account_id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_group_invites WHERE account_id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_conversations WHERE account_id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_friend_requests WHERE account_id = ? AND avatar_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
	}

	for _, chk := range avatarChecks {
		var found int
		if err := s.db.SQL().QueryRowContext(ctx, chk.query, chk.args...).Scan(&found); err == nil && found == 1 {
			return true
		}
	}
	return false
}

func (s *Server) isKnownAccountMediaURL(ctx context.Context, accountID, targetURL string) bool {
	if s.db == nil || accountID == "" || targetURL == "" {
		return false
	}
	if s.isKnownAvatarURL(ctx, accountID, targetURL) {
		return true
	}

	exactChecks := []struct {
		query string
		args  []any
	}{
		{
			query: `SELECT 1 FROM media_blobs WHERE (account_id = ? OR account_id = '') AND origin_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
		{
			query: `SELECT 1 FROM zalo_contacts WHERE account_id = ? AND cover_url = ? LIMIT 1`,
			args:  []any{accountID, targetURL},
		},
	}

	for _, chk := range exactChecks {
		var found int
		if err := s.db.SQL().QueryRowContext(ctx, chk.query, chk.args...).Scan(&found); err == nil && found == 1 {
			return true
		}
	}

	// Verify exact attachment/media URL match inside messages for this account (never raw text substring match).
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT attachments_json, raw_meta_json, msg_type, content_text
		FROM messages
		WHERE account_id = ?
		  AND (instr(attachments_json, ?) > 0 OR instr(raw_meta_json, ?) > 0 OR instr(content_text, ?) > 0)
		LIMIT 20
	`, accountID, targetURL, targetURL, targetURL)
	if err != nil {
		return false
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var attsJSON, rawMetaJSON, msgType, contentText string
		if rows.Scan(&attsJSON, &rawMetaJSON, &msgType, &contentText) != nil {
			continue
		}
		var atts []map[string]any
		if attsJSON != "" && attsJSON != "[]" {
			_ = json.Unmarshal([]byte(attsJSON), &atts)
		} else if rawMetaJSON != "" && rawMetaJSON != "[]" {
			_ = json.Unmarshal([]byte(rawMetaJSON), &atts)
		}
		for _, att := range atts {
			if u, ok := att[keyURL].(string); ok && strings.TrimSpace(u) == targetURL {
				return true
			}
			if u, ok := att[keyThumbURL].(string); ok && strings.TrimSpace(u) == targetURL {
				return true
			}
		}
		if len(atts) == 0 && (strings.HasPrefix(strings.TrimSpace(contentText), "{") || strings.HasPrefix(strings.TrimSpace(contentText), "\"{")) {
			_, parsedAtts := zalo.ParseWireContent(msgType, []byte(contentText))
			for _, pa := range parsedAtts {
				if strings.TrimSpace(pa.URL) == targetURL || strings.TrimSpace(pa.ThumbURL) == targetURL {
					return true
				}
			}
		}
	}
	return false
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

func isUnlikelySmallInlineImageURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".mp4", ".mov", ".webm", ".mkv", ".avi", ".m4v",
		".pdf", ".zip", ".rar", ".7z", ".tar", ".gz",
		".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
		".mp3", ".m4a", ".aac", ".wav", ".ogg", ".flac",
		".apk", ".exe", ".dmg", ".iso":
		return true
	default:
		return false
	}
}

func isSafeInlineMediaMIME(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case mimeImageJPEG, mimeImagePNG, mimeImageWebP, mimeImageGIF, "image/avif", "image/jxl", "image/heic",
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
