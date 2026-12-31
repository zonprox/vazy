package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

const (
	maxStickerManifestBytes  = 2 << 20 // 2 MiB
	zaloStickerWebpBaseURL   = "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=%d&size=130"
	zaloStickerSpriteBaseURL = "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=%d&size=130"
)

// StickerWebpURL builds the canonical Zalo CDN webpc URL for a sticker ID.
func StickerWebpURL(id int) string {
	if id <= 0 {
		return ""
	}
	return fmt.Sprintf(zaloStickerWebpBaseURL, id)
}

// StickerSpriteURL builds the canonical Zalo CDN horizontal sprite-sheet URL for a sticker ID.
func StickerSpriteURL(id int) string {
	if id <= 0 {
		return ""
	}
	return fmt.Sprintf(zaloStickerSpriteBaseURL, id)
}

// StickerCategory describes a Zalo sticker pack category.
type StickerCategory struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	IconURL    string `json:"icon_url,omitempty"`
	TotalCount int    `json:"total_count,omitempty"`
	Status     int    `json:"status,omitempty"`
}

// StickerItem describes an individual Zalo sticker.
type StickerItem struct {
	ID          int    `json:"id"`
	CateID      int    `json:"cate_id"`
	Type        int    `json:"type"`
	Text        string `json:"text,omitempty"`
	URI         string `json:"uri,omitempty"`
	StickerURL  string `json:"sticker_url"`
	WebpURL     string `json:"webp_url,omitempty"`
	SpriteURL   string `json:"sprite_url,omitempty"`
	ThumbURL    string `json:"thumb_url,omitempty"`
	TotalFrames int    `json:"total_frames,omitempty"`
	Duration    int    `json:"duration,omitempty"`
}

// GiphyCategory describes a Giphy category.
type GiphyCategory struct {
	Name       string `json:"name"`
	NameEncode string `json:"name_encoded"`
	ThumbURL   string `json:"thumb_url,omitempty"`
}

// GiphyGif describes a Giphy GIF entry.
type GiphyGif struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	PreviewURL string `json:"preview_url"`
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
}

// SendGIFInput captures parameters for SendGIF.
type SendGIFInput struct {
	URL        string
	PreviewURL string
	Width      int
	Height     int
	Title      string
	TTL        int64
}

// GetStickerCategories fetches sticker category IDs/summaries (cached by TTL).
func (c *Client) GetStickerCategories(ctx context.Context) ([]StickerCategory, error) {
	const cacheKey = "sticker:categories"
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]StickerCategory); ok {
			return v, nil
		}
	}

	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/category/list/v2", nil)
	if err != nil {
		return nil, err
	}
	out, err := c.parseStickerCategoriesResponse(ctx, data)
	if err != nil {
		return nil, err
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

type stickerCategoryWire struct {
	ID         int    `json:"id"`
	CateID     int    `json:"cateId"`
	CateIDSn   int    `json:"cate_id"`
	Name       string `json:"name"`
	IconURL    string `json:"iconUrl"`
	IconURLSn  string `json:"icon_url"`
	ThumbURL   string `json:"thumbUrl"`
	ThumbImg   string `json:"thumbImg"`
	TotalCount int    `json:"total"`
	TotalImage int    `json:"totalImage"`
	Status     int    `json:"status"`
}

func (c *Client) parseStickerCategoriesResponse(ctx context.Context, data []byte) ([]StickerCategory, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []StickerCategory{}, nil
	}
	if trimmed[0] == '[' {
		var arr []stickerCategoryWire
		if err := json.Unmarshal(trimmed, &arr); err == nil {
			return mapStickerCategories(arr), nil
		}
	}
	var res struct {
		DataURL    string                `json:"dataUrl"`
		ExCateIDs  []int                 `json:"exCateIds"`
		Data       jsontext.Value        `json:"data"`
		Categories []stickerCategoryWire `json:"sugg_cates"`
		List       []stickerCategoryWire `json:"list"`
		Cates      []stickerCategoryWire `json:"cates"`
	}
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return nil, err
	}
	if len(res.List) > 0 {
		return mapStickerCategories(res.List), nil
	}
	if len(res.Categories) > 0 {
		return mapStickerCategories(res.Categories), nil
	}
	if len(res.Cates) > 0 {
		return mapStickerCategories(res.Cates), nil
	}

	if cats := parseStickerCategoryPayload(res.Data); len(cats) > 0 {
		return cats, nil
	}

	// Zalo v2 returns { dataUrl: "https://...json", cs: "...", exCateIds: [...], data: [...] }.
	if manifestURL := strings.TrimSpace(res.DataURL); manifestURL != "" {
		if manifestCats := c.fetchStickerCategoriesManifest(ctx, manifestURL); len(manifestCats) > 0 {
			return manifestCats, nil
		}
	}

	// Fall back to resolving category IDs when only numeric IDs are returned.
	ids := extractStickerCategoryIDs(res.Data)
	if len(ids) == 0 {
		ids = res.ExCateIDs
	}
	if len(ids) == 0 {
		return []StickerCategory{}, nil
	}
	maxResolve := min(len(ids), 16)
	out := make([]StickerCategory, 0, maxResolve)
	for _, cid := range ids[:maxResolve] {
		if cid <= 0 {
			continue
		}
		if info, infoErr := c.GetStickerCategoryInfo(ctx, cid); infoErr == nil && info.ID > 0 {
			out = append(out, info)
		} else {
			out = append(out, StickerCategory{ID: cid, Name: fmt.Sprintf("#%d", cid)})
		}
	}
	return out, nil
}

func parseStickerCategoryPayload(raw jsontext.Value) []StickerCategory {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			trimmed = bytes.TrimSpace([]byte(s))
		}
	}
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var items []stickerCategoryWire
		if err := json.Unmarshal(trimmed, &items); err == nil {
			mapped := mapStickerCategories(items)
			if len(mapped) > 0 {
				return mapped
			}
		}
	}
	if trimmed[0] == '{' {
		var nested struct {
			List       []stickerCategoryWire `json:"list"`
			Cates      []stickerCategoryWire `json:"cates"`
			Categories []stickerCategoryWire `json:"categories"`
			SuggCates  []stickerCategoryWire `json:"sugg_cates"`
			Data       []stickerCategoryWire `json:"data"`
		}
		if err := json.Unmarshal(trimmed, &nested); err == nil {
			for _, candidate := range [][]stickerCategoryWire{nested.List, nested.Cates, nested.Categories, nested.SuggCates, nested.Data} {
				if mapped := mapStickerCategories(candidate); len(mapped) > 0 {
					return mapped
				}
			}
		}
	}
	return nil
}

func extractStickerCategoryIDs(raw jsontext.Value) []int {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var ids []int
	if err := json.Unmarshal(trimmed, &ids); err == nil && len(ids) > 0 {
		return ids
	}
	return nil
}

func (c *Client) fetchStickerCategoriesManifest(ctx context.Context, rawURL string) []StickerCategory {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.HasSuffix(host, ".zdn.vn") && !strings.HasSuffix(host, ".zadn.vn") && !strings.HasSuffix(host, ".zalo.me") {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil
	}
	if ua := c.Session().UserAgent; ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStickerManifestBytes))
	if err != nil {
		return nil
	}
	return parseStickerCategoryPayload(body)
}

func mapStickerCategories(raw []stickerCategoryWire) []StickerCategory {
	out := make([]StickerCategory, 0, len(raw))
	for _, it := range raw {
		id := it.ID
		if id == 0 {
			id = it.CateID
		}
		if id == 0 {
			id = it.CateIDSn
		}
		if id <= 0 && strings.TrimSpace(it.Name) == "" {
			continue
		}
		total := it.TotalCount
		if total == 0 {
			total = it.TotalImage
		}
		out = append(out, StickerCategory{
			ID:         id,
			Name:       strings.TrimSpace(it.Name),
			IconURL:    firstNonEmptyStr(it.IconURL, it.IconURLSn, it.ThumbURL, it.ThumbImg),
			TotalCount: total,
			Status:     it.Status,
		})
	}
	return out
}

// GetStickerCategoryInfo fetches metadata for a single sticker category.
func (c *Client) GetStickerCategoryInfo(ctx context.Context, categoryID int) (StickerCategory, error) {
	cacheKey := fmt.Sprintf("sticker:catinfo:%d", categoryID)
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.(StickerCategory); ok {
			return v, nil
		}
	}

	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/category/detail", map[string]any{
		"cid": categoryID,
	})
	if err != nil {
		return StickerCategory{}, err
	}
	var res struct {
		ID         int    `json:"id"`
		Name       string `json:"name"`
		IconURL    string `json:"iconUrl"`
		TotalCount int    `json:"total"`
		Status     int    `json:"status"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return StickerCategory{}, err
	}
	if res.ID == 0 {
		res.ID = categoryID
	}
	out := StickerCategory{
		ID:         res.ID,
		Name:       res.Name,
		IconURL:    res.IconURL,
		TotalCount: res.TotalCount,
		Status:     res.Status,
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetStickerCategoryDetail fetches all stickers in a sticker category.
func (c *Client) GetStickerCategoryDetail(ctx context.Context, categoryID int) ([]StickerItem, error) {
	cacheKey := fmt.Sprintf("sticker:catdetail:%d", categoryID)
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]StickerItem); ok {
			return v, nil
		}
	}

	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/category/sticker_detail", map[string]any{
		"cid": categoryID,
	})
	if err != nil {
		return nil, err
	}
	out := parseStickerList(data)
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetStickerSuggestedKeywords returns suggested sticker search keywords.
func (c *Client) GetStickerSuggestedKeywords(ctx context.Context) ([]string, error) {
	const cacheKey = "sticker:suggest"
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]string); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/suggest/keywords", map[string]any{
		paramLanguage: c.sessionLang(),
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Keywords []string `json:"keywords"`
		List     []string `json:"list"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		var direct []string
		if lErr := json.Unmarshal(data, &direct); lErr == nil {
			c.cacheSet(cacheKey, direct)
			return direct, nil
		}
		return nil, err
	}
	out := res.Keywords
	if len(out) == 0 {
		out = res.List
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetStickers fetches suggested stickers by keyword.
func (c *Client) GetStickers(ctx context.Context, keyword string) ([]StickerItem, error) {
	trimmed := strings.TrimSpace(keyword)
	cacheKey := "sticker:get:" + trimmed
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]StickerItem); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/suggest/stickers", map[string]any{
		paramKeyword: trimmed,
		kindGIF:      1,
		"guggy":      0,
	})
	if err != nil {
		if IsHTTPNotFound(err) {
			data, err = c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker", map[string]any{
				paramKeyword: trimmed,
			})
		}
		if err != nil {
			return nil, err
		}
	}
	out := parseStickerList(data)
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetStickersDetail fetches full metadata for specific sticker IDs,
// serving cached per-sticker metadata before issuing upstream calls.
func (c *Client) GetStickersDetail(ctx context.Context, stickerIDs []int) ([]StickerItem, error) {
	if len(stickerIDs) == 0 {
		return nil, nil
	}
	out := make([]StickerItem, 0, len(stickerIDs))
	missing := make([]int, 0, len(stickerIDs))
	seen := make(map[int]struct{}, len(stickerIDs))
	for _, sid := range stickerIDs {
		if sid <= 0 {
			continue
		}
		if _, dup := seen[sid]; dup {
			continue
		}
		seen[sid] = struct{}{}
		if cached, ok := c.cacheGet(fmt.Sprintf("sticker:item:%d", sid)); ok {
			if item, ok := cached.(StickerItem); ok {
				out = append(out, item)
				continue
			}
		}
		missing = append(missing, sid)
	}
	if len(missing) == 0 {
		return out, nil
	}

	if len(missing) == 1 {
		data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/sticker_detail", map[string]any{
			"sid": missing[0],
		})
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		items := parseStickerList(data)
		for _, it := range items {
			c.cacheSet(fmt.Sprintf("sticker:item:%d", it.ID), it)
			out = append(out, it)
		}
		return out, nil
	}

	fetchedAny := false
	for _, sid := range missing {
		data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/sticker_detail", map[string]any{
			"sid": sid,
		})
		if err != nil {
			continue
		}
		if items := parseStickerList(data); len(items) > 0 {
			fetchedAny = true
			for _, it := range items {
				c.cacheSet(fmt.Sprintf("sticker:item:%d", it.ID), it)
				out = append(out, it)
			}
		}
	}
	if !fetchedAny && len(out) == 0 {
		data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/sticker_detail", map[string]any{
			"sids": missing,
		})
		if err != nil {
			return nil, err
		}
		for _, it := range parseStickerList(data) {
			c.cacheSet(fmt.Sprintf("sticker:item:%d", it.ID), it)
			out = append(out, it)
		}
	}
	return out, nil
}

// SearchSticker searches stickers by keyword.
func (c *Client) SearchSticker(ctx context.Context, keyword string, page, count int) ([]StickerItem, error) {
	if page <= 0 {
		page = 1
	}
	if count <= 0 {
		count = 24
	}
	trimmed := strings.TrimSpace(keyword)
	cacheKey := fmt.Sprintf("sticker:search:%s:%d:%d", trimmed, page, count)
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]StickerItem); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/search", map[string]any{
		paramKeyword: trimmed,
		paramLimit:   count,
		"srcType":    0,
	})
	if err != nil {
		return nil, err
	}
	out := parseStickerList(data)
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetTenorStickerMapping fetches Tenor sticker/GIF mappings for query.
func (c *Client) GetTenorStickerMapping(ctx context.Context, query string) ([]GiphyGif, error) {
	trimmed := strings.TrimSpace(query)
	cacheKey := "sticker:tenor:" + trimmed
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]GiphyGif); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/tenor/mapping", map[string]any{
		"q": trimmed,
	})
	if err != nil {
		return nil, err
	}
	out, err := parseGiphyGifList(data)
	if err != nil {
		return nil, err
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetGiphyCategories fetches Giphy GIF categories.
func (c *Client) GetGiphyCategories(ctx context.Context) ([]GiphyCategory, error) {
	const cacheKey = "giphy:categories"
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]GiphyCategory); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/giphy/cates", map[string]any{
		paramOffset: 0,
		paramLimit:  20,
	})
	if err != nil {
		return nil, err
	}
	type giphyCatWire struct {
		Name       string `json:"name"`
		EnName     string `json:"enName"`
		NameEncode string `json:"name_encoded"`
		ThumbURL   string `json:"thumb"`
		Icon       string `json:"icon"`
	}
	var res struct {
		DataList []giphyCatWire `json:"data_list"`
		List     []giphyCatWire `json:"list"`
		Data     []giphyCatWire `json:"data"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, err
	}
	src := res.DataList
	if len(src) == 0 {
		src = res.List
	}
	if len(src) == 0 {
		src = res.Data
	}
	out := make([]GiphyCategory, len(src))
	for i, it := range src {
		out[i] = GiphyCategory{
			Name:       firstNonEmptyStr(it.Name, it.EnName),
			NameEncode: firstNonEmptyStr(it.NameEncode, it.EnName, it.Name),
			ThumbURL:   firstNonEmptyStr(it.ThumbURL, it.Icon),
		}
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetGiphyGifDictionaries fetches Giphy GIF dictionaries.
func (c *Client) GetGiphyGifDictionaries(ctx context.Context, category string) ([]GiphyGif, error) {
	trimmed := strings.TrimSpace(category)
	cacheKey := "giphy:dict:" + trimmed
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]GiphyGif); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/giphy/dicts", map[string]any{
		paramOffset: 0,
		paramLimit:  20,
		paramIMEI:   c.Session().IMEI,
	})
	if err != nil {
		return nil, err
	}
	out, err := parseGiphyGifList(data)
	if err != nil {
		return nil, err
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// GetGiphyGifTrending fetches trending Giphy GIFs.
func (c *Client) GetGiphyGifTrending(ctx context.Context, offset, limit int) ([]GiphyGif, error) {
	if limit <= 0 {
		limit = 24
	}
	cacheKey := fmt.Sprintf("giphy:trending:%d:%d", offset, limit)
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]GiphyGif); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/giphy/trending", map[string]any{
		paramOffset: offset,
		paramLimit:  limit,
		paramIMEI:   c.Session().IMEI,
	})
	if err != nil {
		return nil, err
	}
	out, err := parseGiphyGifList(data)
	if err != nil {
		return nil, err
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// SearchGiphyGif searches Giphy GIFs by keyword.
func (c *Client) SearchGiphyGif(ctx context.Context, query string, offset, limit int) ([]GiphyGif, error) {
	if limit <= 0 {
		limit = 24
	}
	trimmed := strings.TrimSpace(query)
	cacheKey := fmt.Sprintf("giphy:search:%s:%d:%d", trimmed, offset, limit)
	if cached, ok := c.cacheGet(cacheKey); ok {
		if v, ok := cached.([]GiphyGif); ok {
			return v, nil
		}
	}
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/giphy/search", map[string]any{
		paramKeyword: trimmed,
		paramOffset:  offset,
		paramLimit:   limit,
	})
	if err != nil {
		return nil, err
	}
	out, err := parseGiphyGifList(data)
	if err != nil {
		return nil, err
	}
	c.cacheSet(cacheKey, out)
	return out, nil
}

// SendGIF sends an animated GIF message via /api/message/gif (1-1) or /api/group/gif (group).
func (c *Client) SendGIF(ctx context.Context, threadID, threadType string, in SendGIFInput) (string, error) {
	threadID = strings.TrimSpace(threadID)
	gifURL := strings.TrimSpace(in.URL)
	if threadID == "" || gifURL == "" {
		return "", errors.New("thread_id and gif url must not be empty")
	}
	cliID := newClientID()
	previewURL := firstNonEmptyStr(in.PreviewURL, gifURL)
	params := map[string]any{
		"gifUrl":      gifURL,
		"smallGifUrl": previewURL,
		paramWidth:    in.Width,
		paramHeight:   in.Height,
		paramTitle:    strings.TrimSpace(in.Title),
		paramClientID: cliID,
		paramTTL:      in.TTL,
	}
	svc := svcChat
	path := "/api/message/gif"
	if threadType == threadTypeGroup {
		svc = svcGroup
		path = "/api/group/gif"
		params[paramGroupID] = threadID
		params["visibility"] = 0
	} else {
		params[paramToID] = threadID
	}
	data, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	if err != nil {
		return "", err
	}
	var res struct {
		MsgID wire.FlexibleString `json:"msgId"`
	}
	if err := json.Unmarshal(data, &res); err == nil && res.MsgID != "" {
		return string(res.MsgID), nil
	}
	return cliID, nil
}

// GetPersonalizedStickers fetches the account's personalized sticker list.
func (c *Client) GetPersonalizedStickers(ctx context.Context) ([]StickerItem, error) {
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/personalized/list", nil)
	if err != nil {
		return nil, err
	}
	return parseStickerList(data), nil
}

// UpdatePersonalizedStickers updates the account's personalized sticker IDs.
func (c *Client) UpdatePersonalizedStickers(ctx context.Context, stickerIDs []int) error {
	_, err := c.DoClassEncryptedPOST(ctx, svcSticker, "/api/message/sticker/personalized/update", antiban.ClassWrite, "", map[string]any{
		"stickerIds": stickerIDs,
		"sids":       stickerIDs,
	})
	return err
}

// GetStickerSuggestion fetches contextual sticker suggestions for keyword.
func (c *Client) GetStickerSuggestion(ctx context.Context, keyword string) ([]StickerItem, error) {
	data, err := c.DoEncryptedGET(ctx, svcSticker, "/api/message/sticker/suggestion", map[string]any{
		paramKeyword:  strings.TrimSpace(keyword),
		paramLanguage: c.sessionLang(),
	})
	if err != nil {
		return nil, err
	}
	return parseStickerList(data), nil
}

type stickerWire struct {
	ID          int    `json:"id"`
	StickerID   int    `json:"sticker_id"`
	CateID      int    `json:"cateId"`
	CateIDSn    int    `json:"cate_id"`
	Type        int    `json:"type"`
	Text        string `json:"text"`
	URI         string `json:"uri"`
	StickerURL  string `json:"stickerUrl"`
	SpriteURL   string `json:"stickerSpriteUrl"`
	WebpURL     string `json:"stickerWebpUrl"`
	ThumbURL    string `json:"thumbUrl"`
	TotalFrames int    `json:"totalFrames"`
	Duration    int    `json:"duration"`
}

func parseStickerList(data []byte) []StickerItem {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []StickerItem{}
	}
	if trimmed[0] == '[' {
		var direct []stickerWire
		if err := json.Unmarshal(trimmed, &direct); err == nil {
			return mapStickers(direct)
		}
	}
	var res struct {
		List        []stickerWire `json:"list"`
		Stickers    []stickerWire `json:"stickers"`
		SuggSticker []stickerWire `json:"sugg_sticker"`
		Data        []stickerWire `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &res); err == nil {
		for _, candidate := range [][]stickerWire{res.List, res.Stickers, res.SuggSticker, res.Data} {
			if len(candidate) > 0 {
				return mapStickers(candidate)
			}
		}
	}
	var single stickerWire
	if err := json.Unmarshal(trimmed, &single); err == nil && (single.ID > 0 || single.StickerID > 0) {
		return mapStickers([]stickerWire{single})
	}
	return []StickerItem{}
}

func mapStickers(src []stickerWire) []StickerItem {
	out := make([]StickerItem, 0, len(src))
	for _, s := range src {
		id := s.ID
		if id == 0 {
			id = s.StickerID
		}
		if id <= 0 {
			continue
		}
		cateID := s.CateID
		if cateID == 0 {
			cateID = s.CateIDSn
		}
		primaryURL := firstNonEmptyStr(s.WebpURL, s.StickerURL, s.URI, s.ThumbURL, s.SpriteURL)
		if primaryURL == "" {
			primaryURL = fmt.Sprintf(zaloStickerWebpBaseURL, id)
		}
		out = append(out, StickerItem{
			ID:          id,
			CateID:      cateID,
			Type:        s.Type,
			Text:        s.Text,
			URI:         s.URI,
			StickerURL:  primaryURL,
			WebpURL:     firstNonEmptyStr(s.WebpURL, primaryURL),
			SpriteURL:   strings.TrimSpace(s.SpriteURL),
			ThumbURL:    firstNonEmptyStr(s.ThumbURL, s.SpriteURL, primaryURL),
			TotalFrames: s.TotalFrames,
			Duration:    s.Duration,
		})
	}
	return out
}

type giphyMediaWire struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	URL    string `json:"url"`
}

type giphyWire struct {
	ID         wire.FlexibleString `json:"id"`
	Title      string              `json:"title"`
	URL        string              `json:"url"`
	PreviewRaw jsontext.Value      `json:"preview"`
	ThumbURL   string              `json:"thumb"`
	Original   *giphyMediaWire     `json:"original"`
	Normal     *giphyMediaWire     `json:"normal"`
	HD         *giphyMediaWire     `json:"hd"`
	Width      int                 `json:"width"`
	Height     int                 `json:"height"`
}

func parseGiphyGifList(data []byte) ([]GiphyGif, error) {
	var res struct {
		DataList []giphyWire `json:"data_list"`
		List     []giphyWire `json:"list"`
		Data     []giphyWire `json:"data"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		var direct []giphyWire
		if dErr := json.Unmarshal(data, &direct); dErr == nil {
			return mapGiphyGifs(direct), nil
		}
		return nil, err
	}
	src := res.DataList
	if len(src) == 0 {
		src = res.List
	}
	if len(src) == 0 {
		src = res.Data
	}
	return mapGiphyGifs(src), nil
}

func mapGiphyGifs(src []giphyWire) []GiphyGif {
	out := make([]GiphyGif, 0, len(src))
	for _, g := range src {
		var previewURL string
		width, height := g.Width, g.Height
		if len(g.PreviewRaw) > 0 {
			var media giphyMediaWire
			if err := json.Unmarshal(g.PreviewRaw, &media); err == nil && media.URL != "" {
				previewURL = media.URL
				if width == 0 {
					width = media.Width
				}
				if height == 0 {
					height = media.Height
				}
			} else {
				var s string
				if err := json.Unmarshal(g.PreviewRaw, &s); err == nil {
					previewURL = s
				}
			}
		}
		mainURL := g.URL
		for _, cand := range []*giphyMediaWire{g.Normal, g.Original, g.HD} {
			if cand != nil && cand.URL != "" {
				if mainURL == "" {
					mainURL = cand.URL
				}
				if width == 0 {
					width = cand.Width
				}
				if height == 0 {
					height = cand.Height
				}
			}
		}
		out = append(out, GiphyGif{
			ID:         string(g.ID),
			Title:      g.Title,
			URL:        firstNonEmptyStr(mainURL, previewURL, g.ThumbURL),
			PreviewURL: firstNonEmptyStr(previewURL, g.ThumbURL, mainURL),
			Width:      width,
			Height:     height,
		})
	}
	return out
}
