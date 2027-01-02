// Package stickerfetch validates untrusted external sticker/GIF URLs and safely
// resolves animated or static sticker bytes (GIF, WebP, PNG) via netguard.Fetcher
// with strict SSRF, size, hop-count, and magic-byte defenses.
package stickerfetch

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"mime"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/html"

	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
)

const (
	// MaxURLLength caps accepted sticker URL length to prevent header/parser abuse.
	MaxURLLength = 2048
	// MaxHTMLPageBytes caps HTML pages fetched to resolve GIF/sticker site metadata.
	MaxHTMLPageBytes = 1 << 20 // 1 MiB
	// maxJSONLDBytes caps individual JSON-LD script blocks parsed during HTML resolution.
	maxJSONLDBytes = 64 << 10 // 64 KiB
	// maxJSONLDBlocks caps the number of JSON-LD script blocks scanned per page.
	maxJSONLDBlocks = 5
	// maxHTMLTokens bounds streaming HTML tokenization work on untrusted pages.
	maxHTMLTokens = 10_000
	// maxCandidateURLs caps deduplicated candidate media URLs kept from a page.
	maxCandidateURLs = 12
	// maxCandidateFetchAttempts bounds remote media fetches per Resolve call.
	maxCandidateFetchAttempts = 3

	totalResolveTimeout   = 20 * time.Second
	perFetchTimeout       = 10 * time.Second
	stickerFetchUserAgent = "Mozilla/5.0 (compatible; MediaFetch/1.0)"
	pageOrMediaAccept     = "image/webp,image/gif,image/png,text/html;q=0.9,application/xhtml+xml;q=0.8"
	mediaOnlyAccept       = "image/webp,image/gif,image/png;q=0.9,*/*;q=0.1"

	mimeImageGIF  = "image/gif"
	mimeImageWebP = "image/webp"
	mimeImagePNG  = "image/png"
	mimeTextHTML  = "text/html"
	mimeTextXML   = "text/xml"
	mimeXHTML     = "application/xhtml+xml"

	extWebP = ".webp"
	extGIF  = ".gif"
)

var (
	// ErrInvalidURL indicates malformed syntax, unsupported scheme, credentials, or disallowed port.
	ErrInvalidURL = errors.New("invalid custom sticker URL")
	// ErrBlockedURL indicates the URL targets an IP literal, local/private domain, or blocked address.
	ErrBlockedURL = errors.New("blocked custom sticker URL")
	// ErrTooLarge indicates the fetched sticker media exceeded CustomStickerMaxInputBytes.
	ErrTooLarge = errors.New("custom sticker media exceeds 8 MiB limit")
	// ErrUnsupportedMedia indicates the target did not return a GIF, WebP, or PNG image.
	ErrUnsupportedMedia = errors.New("unsupported custom sticker media type")
	// ErrNoMediaFound indicates an HTML page contained no supported animated or static sticker media.
	ErrNoMediaFound = errors.New("no animated or image sticker found at link")
	// ErrUpstreamFailed indicates a network, DNS, TLS, timeout, or upstream HTTP error.
	ErrUpstreamFailed = errors.New("failed to download custom sticker from link")
)

var (
	reSevenTVID = regexp.MustCompile(`^[0-9A-Za-z]{20,32}$`)
	reBTTVID    = regexp.MustCompile(`^[0-9a-fA-F]{24}$`)
	reFFZID     = regexp.MustCompile(`^([0-9]{1,12})(?:-|$)`)
	reGiphyID   = regexp.MustCompile(`^[A-Za-z0-9]{6,32}$`)
	reImgurID   = regexp.MustCompile(`^[A-Za-z0-9]{4,16}$`)
	reGiferID   = regexp.MustCompile(`^[A-Za-z0-9]{3,16}$`)
	reLangSeg   = regexp.MustCompile(`^[a-z]{2}$`)
)

// ResolvedSticker contains verified sticker bytes and canonical source metadata.
type ResolvedSticker struct {
	Data         []byte
	DetectedMIME string
	SourceURL    string
	ResolvedURL  string
	SourceHost   string
}

var blockedHostSuffixes = []string{
	".localhost",
	".local",
	".localdomain",
	".internal",
	".home.arpa",
	".lan",
	".intranet",
	".corp",
	".arpa",
}

var blockedExactHosts = map[string]struct{}{
	"localhost":                {},
	"metadata":                 {},
	"metadata.goog":            {},
	"metadata.google.internal": {},
	"instance-data":            {},
}

var knownGIFSiteHosts = []string{
	"giphy.com",
	"tenor.com",
	"imgur.com",
	"klipy.com",
	"gifdb.com",
	"gifer.com",
	"emoji.gg",
	"sticker.ly",
	"7tv.app",
	"betterttv.com",
	"frankerfacez.com",
}

var giferReservedPaths = map[string]struct{}{
	"gifs":       {},
	"search":     {},
	"categories": {},
	"popular":    {},
	"latest":     {},
	"about":      {},
	"privacy":    {},
	"terms":      {},
	"login":      {},
	"register":   {},
	"upload":     {},
}

// ValidateURL parses and validates an untrusted external custom sticker URL.
// It requires HTTPS on standard port 443, rejects credentials, control chars,
// backslashes, raw IP literals, single-label hosts, and private/internal domains.
func ValidateURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: URL is required", ErrInvalidURL)
	}
	if len(trimmed) > MaxURLLength {
		return nil, fmt.Errorf("%w: URL exceeds %d characters", ErrInvalidURL, MaxURLLength)
	}
	for i := range len(trimmed) {
		b := trimmed[i]
		if b <= 0x20 || b == 0x7F || b == '\\' {
			return nil, fmt.Errorf("%w: URL contains invalid characters", ErrInvalidURL)
		}
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}
	if err := validateParsedURL(u); err != nil {
		return nil, err
	}

	// Canonicalize scheme, host (dropping explicit :443), and strip fragment.
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	normalized := *u
	normalized.Scheme = "https"
	normalized.Host = host
	normalized.Fragment = ""
	normalized.RawFragment = ""
	return &normalized, nil
}

func validateParsedURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: empty URL", ErrInvalidURL)
	}
	if u.Opaque != "" {
		return fmt.Errorf("%w: opaque URLs are not allowed", ErrInvalidURL)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("%w: only https URLs are allowed", ErrInvalidURL)
	}
	if u.User != nil {
		return fmt.Errorf("%w: embedded credentials are not allowed", ErrInvalidURL)
	}
	if port := u.Port(); port != "" && port != "443" {
		return fmt.Errorf("%w: non-standard port %q is not allowed", ErrInvalidURL, port)
	}

	rawHost := strings.TrimSpace(u.Hostname())
	host := strings.ToLower(strings.TrimSuffix(rawHost, "."))
	if host == "" || len(host) > 253 {
		return fmt.Errorf("%w: invalid hostname", ErrInvalidURL)
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return fmt.Errorf("%w: IP literals are not allowed", ErrBlockedURL)
	}
	if _, blocked := blockedExactHosts[host]; blocked {
		return fmt.Errorf("%w: private or local host %q is not allowed", ErrBlockedURL, host)
	}
	for _, suffix := range blockedHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return fmt.Errorf("%w: private or local host %q is not allowed", ErrBlockedURL, host)
		}
	}
	if !strings.Contains(host, ".") {
		return fmt.Errorf("%w: single-label host %q is not allowed", ErrBlockedURL, host)
	}
	if !isValidPublicDNSName(host) {
		return fmt.Errorf("%w: invalid DNS hostname %q", ErrBlockedURL, host)
	}
	return nil
}

func isValidPublicDNSName(host string) bool {
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := range len(label) {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	// Reject all-numeric TLDs (blocks legacy decimal/octal/hex IPv4 host tricks).
	tld := labels[len(labels)-1]
	allDigits := true
	for i := range len(tld) {
		if tld[i] < '0' || tld[i] > '9' {
			allDigits = false
			break
		}
	}
	return !allDigits
}

// Resolve validates rawURL and fetches verified GIF, WebP, or PNG bytes using fetcher.
// It supports direct image links, deterministic CDN mappings for major GIF/emote sites,
// and single-hop HTML metadata extraction (OpenGraph, Twitter Card, schema.org JSON-LD).
func Resolve(ctx context.Context, fetcher *netguard.Fetcher, rawURL string) (ResolvedSticker, error) {
	if fetcher == nil {
		return ResolvedSticker{}, fmt.Errorf("%w: media fetcher unavailable", ErrUpstreamFailed)
	}
	parsed, err := ValidateURL(rawURL)
	if err != nil {
		return ResolvedSticker{}, err
	}

	resolveCtx, cancel := context.WithTimeout(ctx, totalResolveTimeout)
	defer cancel()

	sourceURL := parsed.String()
	sourceHost := parsed.Hostname()

	var (
		tried       = make(map[string]struct{}, maxCandidateFetchAttempts+1)
		sawTooLarge bool
		sawBadMIME  bool
		lastErr     error
	)

	// 1. Fast-path deterministic CDN candidates for known SPA/wrapper GIF & emote platforms.
	directCandidates := directCandidatesForURL(parsed)
	if len(directCandidates) > 0 {
		resolved, blockedErr, tooLarge, badMIME, err := tryFetchCandidates(
			resolveCtx, fetcher, directCandidates, tried, sourceURL, sourceHost,
		)
		if blockedErr != nil {
			return ResolvedSticker{}, blockedErr
		}
		if err == nil {
			return resolved, nil
		}
		sawTooLarge = sawTooLarge || tooLarge
		sawBadMIME = sawBadMIME || badMIME
		lastErr = err
	}

	// 2. Fetch the target URL directly (accepts GIF/WebP/PNG up to 8 MiB, or HTML up to 1 MiB).
	tried[sourceURL] = struct{}{}
	res, fetchErr := fetcher.FetchWithMeta(resolveCtx, sourceURL, netguard.FetchOptions{
		MaxBytes: mediacodec.CustomStickerMaxInputBytes,
		MaxBytesForMIME: func(detectedMIME string) int64 {
			if isHTMLMagicMIME(detectedMIME) {
				return MaxHTMLPageBytes
			}
			return mediacodec.CustomStickerMaxInputBytes
		},
		AllowedMIMEs: []string{
			mimeImageGIF,
			mimeImageWebP,
			mimeImagePNG,
			mimeTextHTML,
			mimeTextXML,
			mimeXHTML,
		},
		Timeout:     perFetchTimeout,
		ValidateURL: validateParsedURL,
		Accept:      pageOrMediaAccept,
		UserAgent:   stickerFetchUserAgent,
	})
	if fetchErr != nil {
		mapped := mapFetchError(fetchErr)
		if errors.Is(mapped, ErrBlockedURL) || errors.Is(mapped, ErrInvalidURL) {
			return ResolvedSticker{}, mapped
		}
		if sawTooLarge || errors.Is(mapped, ErrTooLarge) {
			return ResolvedSticker{}, ErrTooLarge
		}
		if errors.Is(mapped, ErrUnsupportedMedia) {
			return ResolvedSticker{}, mapped
		}
		if lastErr != nil && sawBadMIME {
			return ResolvedSticker{}, ErrUnsupportedMedia
		}
		return ResolvedSticker{}, mapped
	}

	if isStickerImageMIME(res.DetectedMIME) {
		return ResolvedSticker{
			Data:         res.Data,
			DetectedMIME: res.DetectedMIME,
			SourceURL:    sourceURL,
			ResolvedURL:  res.FinalURL,
			SourceHost:   sourceHost,
		}, nil
	}

	// Only treat XML magic bytes as an HTML document if Content-Type confirms HTML/XHTML.
	if res.DetectedMIME == mimeTextXML && !isHTMLContentTypeHeader(res.ContentType) {
		return ResolvedSticker{}, fmt.Errorf("%w: got %q", ErrUnsupportedMedia, res.DetectedMIME)
	}

	// 3. Single-hop HTML metadata extraction (strictly non-recursive; candidates must be image bytes).
	finalParsed, err := ValidateURL(res.FinalURL)
	if err != nil {
		finalParsed = parsed
	}

	candidates := make([]string, 0, maxCandidateURLs)
	seenCand := make(map[string]struct{}, maxCandidateURLs)
	appendCandidate := func(u string) {
		if len(candidates) >= maxCandidateURLs {
			return
		}
		if _, ok := seenCand[u]; ok {
			return
		}
		seenCand[u] = struct{}{}
		candidates = append(candidates, u)
	}

	// Re-run deterministic platform candidates against the post-redirect URL (e.g. gph.is -> giphy.com).
	for _, u := range directCandidatesForURL(finalParsed) {
		appendCandidate(u)
	}
	for _, u := range extractHTMLCandidates(res.Data, finalParsed) {
		appendCandidate(u)
	}

	if len(candidates) == 0 {
		if sawTooLarge {
			return ResolvedSticker{}, ErrTooLarge
		}
		return ResolvedSticker{}, ErrNoMediaFound
	}

	resolved, blockedErr, candTooLarge, candBadMIME, candErr := tryFetchCandidates(
		resolveCtx, fetcher, candidates, tried, sourceURL, sourceHost,
	)
	if blockedErr != nil {
		return ResolvedSticker{}, blockedErr
	}
	if candErr == nil {
		return resolved, nil
	}
	if sawTooLarge || candTooLarge {
		return ResolvedSticker{}, ErrTooLarge
	}
	if sawBadMIME || candBadMIME {
		return ResolvedSticker{}, ErrUnsupportedMedia
	}
	return ResolvedSticker{}, fmt.Errorf("%w: %w", ErrNoMediaFound, candErr)
}

func tryFetchCandidates(
	ctx context.Context,
	fetcher *netguard.Fetcher,
	candidates []string,
	tried map[string]struct{},
	sourceURL, sourceHost string,
) (resolved ResolvedSticker, blockedErr error, sawTooLarge, sawBadMIME bool, lastErr error) {
	attempts := 0
	for _, cand := range candidates {
		if attempts >= maxCandidateFetchAttempts {
			break
		}
		if _, already := tried[cand]; already {
			continue
		}
		tried[cand] = struct{}{}
		attempts++

		res, err := fetcher.FetchWithMeta(ctx, cand, netguard.FetchOptions{
			MaxBytes:     mediacodec.CustomStickerMaxInputBytes,
			AllowedMIMEs: []string{mimeImageGIF, mimeImageWebP, mimeImagePNG},
			Timeout:      perFetchTimeout,
			ValidateURL:  validateParsedURL,
			Accept:       mediaOnlyAccept,
			UserAgent:    stickerFetchUserAgent,
		})
		if err != nil {
			mapped := mapFetchError(err)
			if errors.Is(mapped, ErrBlockedURL) {
				return ResolvedSticker{}, mapped, false, false, mapped
			}
			if errors.Is(mapped, ErrTooLarge) {
				sawTooLarge = true
			}
			if errors.Is(mapped, ErrUnsupportedMedia) {
				sawBadMIME = true
			}
			lastErr = mapped
			continue
		}
		if !isStickerImageMIME(res.DetectedMIME) {
			sawBadMIME = true
			lastErr = ErrUnsupportedMedia
			continue
		}
		return ResolvedSticker{
			Data:         res.Data,
			DetectedMIME: res.DetectedMIME,
			SourceURL:    sourceURL,
			ResolvedURL:  res.FinalURL,
			SourceHost:   sourceHost,
		}, nil, false, false, nil
	}
	if lastErr == nil {
		lastErr = ErrNoMediaFound
	}
	return ResolvedSticker{}, nil, sawTooLarge, sawBadMIME, lastErr
}

func mapFetchError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrBlockedURL), errors.Is(err, netguard.ErrDisallowedIP):
		return fmt.Errorf("%w: %w", ErrBlockedURL, err)
	case errors.Is(err, ErrInvalidURL):
		return err
	case errors.Is(err, netguard.ErrDisallowedURL), errors.Is(err, netguard.ErrTooManyRedirects):
		return fmt.Errorf("%w: %w", ErrBlockedURL, err)
	case errors.Is(err, netguard.ErrTooLarge):
		return fmt.Errorf("%w: %w", ErrTooLarge, err)
	case errors.Is(err, netguard.ErrDisallowedMIME):
		return fmt.Errorf("%w: %w", ErrUnsupportedMedia, err)
	default:
		return fmt.Errorf("%w: %w", ErrUpstreamFailed, err)
	}
}

func isStickerImageMIME(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case mimeImageGIF, mimeImageWebP, mimeImagePNG:
		return true
	default:
		return false
	}
}

func isHTMLMagicMIME(m string) bool {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case mimeTextHTML, mimeTextXML, mimeXHTML:
		return true
	default:
		return false
	}
}

func isHTMLContentTypeHeader(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(ct))
	if err != nil {
		return false
	}
	return mediaType == mimeTextHTML || mediaType == mimeXHTML
}

func isKnownGIFSite(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	for _, base := range knownGIFSiteHosts {
		if h == base || strings.HasSuffix(h, "."+base) {
			return true
		}
	}
	return false
}

// directCandidatesForURL maps known GIF/emote platform page URLs to canonical animated CDN URLs.
func directCandidatesForURL(u *url.URL) []string {
	if u == nil {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	cleanPath := strings.Trim(path.Clean("/"+u.Path), "/")
	if cleanPath == "" || cleanPath == "." {
		return nil
	}
	segs := strings.Split(cleanPath, "/")

	switch host {
	case "7tv.app", "www.7tv.app":
		if len(segs) >= 2 && segs[0] == "emotes" && reSevenTVID.MatchString(segs[1]) {
			id := segs[1]
			return []string{
				"https://cdn.7tv.app/emote/" + id + "/4x.webp",
				"https://cdn.7tv.app/emote/" + id + "/3x.webp",
				"https://cdn.7tv.app/emote/" + id + "/4x.gif",
			}
		}

	case "betterttv.com", "www.betterttv.com":
		if len(segs) >= 2 && segs[0] == "emotes" && reBTTVID.MatchString(segs[1]) {
			id := segs[1]
			return []string{
				"https://cdn.betterttv.net/emote/" + id + "/3x.webp",
				"https://cdn.betterttv.net/emote/" + id + "/3x.gif",
				"https://cdn.betterttv.net/emote/" + id + "/3x.png",
			}
		}

	case "frankerfacez.com", "www.frankerfacez.com":
		if len(segs) >= 2 && segs[0] == "emoticon" {
			if m := reFFZID.FindStringSubmatch(segs[1]); len(m) == 2 {
				id := m[1]
				return []string{
					"https://cdn.frankerfacez.com/emoticon/" + id + "/animated/4.webp",
					"https://cdn.frankerfacez.com/emoticon/" + id + "/4",
				}
			}
		}

	case "giphy.com", "www.giphy.com":
		if id := extractGiphyID(segs); id != "" {
			return []string{
				"https://media.giphy.com/media/" + id + "/giphy.webp",
				"https://media.giphy.com/media/" + id + "/giphy.gif",
			}
		}

	case "i.imgur.com":
		if len(segs) == 1 && strings.HasSuffix(strings.ToLower(segs[0]), ".gifv") {
			id := segs[0][:len(segs[0])-len(".gifv")]
			if reImgurID.MatchString(id) {
				return []string{"https://i.imgur.com/" + id + ".gif"}
			}
		}

	case "gifer.com", "www.gifer.com":
		var id string
		switch len(segs) {
		case 1:
			id = segs[0]
		case 2:
			if reLangSeg.MatchString(strings.ToLower(segs[0])) {
				id = segs[1]
			}
		}
		if id != "" && reGiferID.MatchString(id) {
			if _, reserved := giferReservedPaths[strings.ToLower(id)]; !reserved {
				return []string{"https://i.gifer.com/" + id + ".gif"}
			}
		}
	}
	return nil
}

func extractGiphyID(segs []string) string {
	if len(segs) < 2 {
		return ""
	}
	kind := strings.ToLower(segs[0])
	if kind != "gifs" && kind != "stickers" && kind != "embed" {
		return ""
	}
	slug := segs[len(segs)-1]
	candidate := slug
	if idx := strings.LastIndexByte(slug, '-'); idx >= 0 && idx+1 < len(slug) {
		candidate = slug[idx+1:]
	}
	if reGiphyID.MatchString(candidate) {
		return candidate
	}
	return ""
}

type scoredCandidate struct {
	url   string
	score int
	order int
}

// extractHTMLCandidates scans an HTML document with a bounded streaming tokenizer to extract
// validated animated/image sticker candidate URLs from OpenGraph, Twitter Card, schema.org
// microdata/JSON-LD, and (for known GIF hosts) explicit .gif/.webp <img>/<source> tags.
func extractHTMLCandidates(htmlBytes []byte, baseURL *url.URL) []string {
	tok := html.NewTokenizer(bytes.NewReader(htmlBytes))
	allowImgTags := baseURL != nil && isKnownGIFSite(baseURL.Hostname())

	bestByURL := make(map[string]scoredCandidate, maxCandidateURLs)
	order := 0
	jsonLDCount := 0
	inJSONLD := false

	addCandidate := func(raw string, tier int) {
		resolved, ok := resolveCandidateURL(raw, baseURL)
		if !ok {
			return
		}
		score, supported := scoreCandidateURL(resolved, tier)
		if !supported {
			return
		}
		if existing, exists := bestByURL[resolved]; exists {
			if score < existing.score {
				existing.score = score
				bestByURL[resolved] = existing
			}
			return
		}
		order++
		bestByURL[resolved] = scoredCandidate{url: resolved, score: score, order: order}
	}

	for range maxHTMLTokens {
		tt := tok.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			nameBytes, hasAttr := tok.TagName()
			tagName := strings.ToLower(string(nameBytes))
			inJSONLD = false

			if tagName == "script" && tt == html.StartTagToken && jsonLDCount < maxJSONLDBlocks && hasAttr {
				if strings.EqualFold(strings.TrimSpace(readTagAttr(tok, "type")), "application/ld+json") {
					inJSONLD = true
					jsonLDCount++
				}
				continue
			}

			if !hasAttr {
				continue
			}

			switch tagName {
			case "meta":
				var prop, name, itemProp, content string
				for {
					k, v, more := tok.TagAttr()
					switch strings.ToLower(string(k)) {
					case "property":
						prop = strings.ToLower(strings.TrimSpace(string(v)))
					case "name":
						name = strings.ToLower(strings.TrimSpace(string(v)))
					case "itemprop":
						itemProp = strings.ToLower(strings.TrimSpace(string(v)))
					case "content":
						content = strings.TrimSpace(string(v))
					}
					if !more {
						break
					}
				}
				if content == "" {
					continue
				}
				switch {
				case prop == "og:image:secure_url" || prop == "og:image" || itemProp == "contenturl":
					addCandidate(content, 1)
				case name == "twitter:image" || name == "twitter:image:src" || prop == "twitter:image":
					addCandidate(content, 2)
				}

			case "link":
				var rel, href string
				for {
					k, v, more := tok.TagAttr()
					switch strings.ToLower(string(k)) {
					case "rel":
						rel = strings.ToLower(strings.TrimSpace(string(v)))
					case "href":
						href = strings.TrimSpace(string(v))
					}
					if !more {
						break
					}
				}
				if rel == "image_src" && href != "" {
					addCandidate(href, 2)
				}

			case "img", "source":
				if !allowImgTags {
					continue
				}
				var src, dataSrc string
				for {
					k, v, more := tok.TagAttr()
					switch strings.ToLower(string(k)) {
					case "src":
						src = strings.TrimSpace(string(v))
					case "data-src":
						dataSrc = strings.TrimSpace(string(v))
					}
					if !more {
						break
					}
				}
				for _, raw := range []string{src, dataSrc} {
					if raw != "" && hasAnimatedExt(raw) {
						addCandidate(raw, 3)
					}
				}
			}

		case html.TextToken:
			if !inJSONLD {
				continue
			}
			inJSONLD = false
			raw := bytes.TrimSpace(tok.Text())
			if len(raw) == 0 || len(raw) > maxJSONLDBytes {
				continue
			}
			var doc any
			if err := json.Unmarshal(raw, &doc); err != nil {
				continue
			}
			collectJSONLDCandidates(doc, 0, func(u string, tier int) {
				addCandidate(u, tier)
			})

		case html.EndTagToken:
			inJSONLD = false
		default:
		}
	}

	if len(bestByURL) == 0 {
		return nil
	}
	list := make([]scoredCandidate, 0, len(bestByURL))
	for _, c := range bestByURL {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score < list[j].score
		}
		return list[i].order < list[j].order
	})
	limit := min(len(list), maxCandidateURLs)
	out := make([]string, limit)
	for i := range limit {
		out[i] = list[i].url
	}
	return out
}

func readTagAttr(tok *html.Tokenizer, target string) string {
	for {
		k, v, more := tok.TagAttr()
		if strings.EqualFold(string(k), target) {
			return string(v)
		}
		if !more {
			return ""
		}
	}
}

func collectJSONLDCandidates(node any, depth int, emit func(raw string, tier int)) {
	if depth > 6 || node == nil {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		for key, val := range v {
			lowerKey := strings.ToLower(key)
			switch lowerKey {
			case "contenturl":
				if s, ok := val.(string); ok {
					emit(s, 1)
				}
			case "image", "thumbnailurl":
				switch img := val.(type) {
				case string:
					emit(img, 2)
				default:
					collectJSONLDCandidates(img, depth+1, emit)
				}
			case "url":
				if s, ok := val.(string); ok && hasAnimatedExt(s) {
					emit(s, 2)
				}
			default:
				collectJSONLDCandidates(val, depth+1, emit)
			}
		}
	case []any:
		for i, item := range v {
			if i >= 20 {
				break
			}
			collectJSONLDCandidates(item, depth+1, emit)
		}
	}
}

func resolveCandidateURL(raw string, baseURL *url.URL) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > MaxURLLength {
		return "", false
	}
	ref, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	var resolved *url.URL
	if baseURL != nil {
		resolved = baseURL.ResolveReference(ref)
	} else {
		resolved = ref
	}
	validated, err := ValidateURL(resolved.String())
	if err != nil {
		return "", false
	}
	return validated.String(), true
}

func scoreCandidateURL(rawURL string, tier int) (score int, supported bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return 0, false
	}
	ext := strings.ToLower(path.Ext(u.Path))
	// Tier 3 (<img>/<source> tags on known GIF sites) must always rank below explicit
	// page-level metadata (Tier 1/2) so sidebar/related GIFs never override the target sticker.
	if tier >= 3 {
		switch ext {
		case extWebP:
			return 51, true
		case extGIF:
			return 52, true
		default:
			return 0, false
		}
	}
	switch ext {
	case extWebP:
		return tier*10 + 1, true
	case extGIF:
		return tier*10 + 2, true
	case ".png":
		return 30 + tier, true
	case ".mp4", ".webm", ".mov", ".avi", ".mkv", ".m4v",
		".svg", ".ico", ".jpg", ".jpeg", ".jfif", ".bmp",
		".css", ".js", ".mjs", ".json", ".html", ".htm", ".xml", ".pdf":
		return 0, false
	default:
		// Extensionless CDN URLs (e.g. query-parameterized media endpoints) rank after explicit
		// animated extensions and before static PNG fallbacks.
		return 25 + tier, true
	}
}

func hasAnimatedExt(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	ext := strings.ToLower(path.Ext(u.Path))
	return ext == extGIF || ext == extWebP
}
