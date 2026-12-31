package zalo

import (
	"net/url"
	"strings"
)

// RewriteZaloJXLURL rewrites Zalo CDN JPEG XL asset URLs (path segment /jxl/ or
// trailing .jxl extension, stripping any jxlstatus query parameter) to their
// JPEG compatibility equivalent when preferJPEG is true.
func RewriteZaloJXLURL(rawURL string, preferJPEG bool) (string, bool) {
	if !preferJPEG {
		return rawURL, false
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return rawURL, false
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return rawURL, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.HasSuffix(host, ".zadn.vn") && !strings.HasSuffix(host, ".zdn.vn") {
		return rawURL, false
	}

	changed := false
	segments := strings.Split(u.Path, "/")
	for i := 0; i < len(segments)-1; i++ {
		if strings.EqualFold(segments[i], "jxl") {
			segments[i] = "jpg"
			changed = true
		}
	}
	if len(segments) > 0 {
		lastIdx := len(segments) - 1
		if strings.HasSuffix(strings.ToLower(segments[lastIdx]), ".jxl") {
			segments[lastIdx] = segments[lastIdx][:len(segments[lastIdx])-4] + ".jpg"
			changed = true
		}
	}
	if changed {
		u.Path = strings.Join(segments, "/")
	}

	if u.RawQuery != "" {
		q := u.Query()
		queryChanged := false
		for k := range q {
			if strings.EqualFold(k, "jxlstatus") {
				q.Del(k)
				queryChanged = true
			}
		}
		if queryChanged {
			u.RawQuery = q.Encode()
			changed = true
		}
	}

	if !changed {
		return rawURL, false
	}
	return u.String(), true
}
