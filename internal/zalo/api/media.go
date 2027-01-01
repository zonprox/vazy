package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

const (
	defaultUploadChunkSize int64 = 1 << 20   // 1 MiB
	minUploadChunkSize     int64 = 256 << 10 // 256 KiB
)

// UploadResult describes an uploaded attachment metadata response.
type UploadResult struct {
	FileID       string `json:"file_id,omitempty"`
	ClientFileID string `json:"client_file_id,omitempty"`
	FileURL      string `json:"file_url"`
	NormalURL    string `json:"normal_url,omitempty"`
	HdURL        string `json:"hd_url,omitempty"`
	ThumbURL     string `json:"thumb_url,omitempty"`
	FileName     string `json:"file_name"`
	FileSize     int64  `json:"file_size"`
	FileType     string `json:"file_type"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	Checksum     string `json:"checksum,omitempty"`
}

// LinkPreviewResult describes parsed link preview metadata.
type LinkPreviewResult struct {
	URL         string         `json:"url"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	ThumbURL    string         `json:"thumb_url"`
	Src         string         `json:"src,omitempty"`
	Media       map[string]any `json:"media,omitempty"`
}

// ScanURLResult describes Zalo URL safety scan output.
type ScanURLResult struct {
	URL        string `json:"url"`
	Status     int    `json:"status"`
	IsSafe     bool   `json:"is_safe"`
	RiskLevel  string `json:"risk_level,omitempty"`
	WarningMsg string `json:"warning_msg,omitempty"`
}

// SendVideoInput captures complete parameters for SendVideoWithOptions.
type SendVideoInput struct {
	ThreadID   string
	ThreadType string
	VideoURL   string
	ThumbURL   string
	DurationMs int
	Width      int
	Height     int
	FileSize   int64
	FileName   string
	Checksum   string
	TTL        int64
}

// SendVoiceInput captures complete parameters for SendVoiceWithOptions.
type SendVoiceInput struct {
	ThreadID   string
	ThreadType string
	VoiceURL   string
	M4AURL     string
	FileSize   int64
	TTL        int
}

// SendLinkInput captures complete parameters for SendLinkWithOptions.
type SendLinkInput struct {
	ThreadID   string
	ThreadType string
	URL        string
	Message    string
	Title      string
	Desc       string
	ThumbURL   string
	Src        string
	Media      map[string]any
	TTL        int64
}

// SendCardInput captures parameters for SendCard.
type SendCardInput struct {
	ThreadID      string
	ThreadType    string
	UserID        string
	QRCodeURL     string
	PhoneBookName string
	TTL           int64
}

// SendCardNativeInput captures parameters for SendFriendCard.
type SendCardNativeInput struct {
	ThreadID   string
	ThreadType string // "user" | "group"
	UserID     string
	PhoneReq   bool
	TTL        int64
}

// SendBankCardInput captures parameters for SendBankCard.
type SendBankCardInput struct {
	ThreadID   string
	ThreadType string
	BinBank    string
	NumAccBank string
	NameAcc    string
	TTL        int64
}

// SendCustomStickerInput captures parameters for SendCustomSticker.
type SendCustomStickerInput struct {
	ThreadID        string
	ThreadType      string // "user" | "group"
	AnimatedWebPURL string
	StaticThumbURL  string
	Width           int
	Height          int
	TTL             int64
}

// UploadAttachment uploads an image, video, or file attachment for a 1-1 or group thread
// using dynamic chunk sizing from session.SharefileSettings.ChunkSizeFile and WS cmd 601 callback awaiting
// for async file/video uploads.
func (c *Client) UploadAttachment(ctx context.Context, threadID, threadType, fileName string, data []byte) (UploadResult, error) {
	if len(data) == 0 {
		return UploadResult{}, errors.New("attachment data must not be empty")
	}
	sum := sha256.Sum256(data)
	return c.UploadAttachmentStream(ctx, threadID, threadType, fileName, bytes.NewReader(data), int64(len(data)), hex.EncodeToString(sum[:]))
}

// UploadAttachmentStream uploads an attachment from an io.ReaderAt chunk-by-chunk so large files
// do not need to be materialized in Go heap at once.
func (c *Client) UploadAttachmentStream(ctx context.Context, threadID, threadType, fileName string, r io.ReaderAt, totalSize int64, checksum string) (UploadResult, error) {
	if r == nil || totalSize <= 0 {
		return UploadResult{}, errors.New("attachment data must not be empty")
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." {
		cleanName = "attachment.bin"
	}

	ext := strings.ToLower(filepath.Ext(cleanName))
	isGroup := threadType == threadTypeGroup
	isImage := ext == extJPG || ext == ".jpeg" || ext == extPNG || ext == extWebP

	var uploadPath, fileType string
	if isImage {
		fileType = attachmentTypeImage
		if isGroup {
			uploadPath = "/api/group/photo_original/upload"
		} else {
			uploadPath = "/api/message/photo_original/upload"
		}
	} else {
		fileType = attachmentTypeFile
		if ext == ".mp4" || ext == ".mov" || ext == ".webm" {
			fileType = "video"
		}
		if isGroup {
			uploadPath = "/api/group/asyncfile/upload"
		} else {
			uploadPath = "/api/message/asyncfile/upload"
		}
	}

	var imgW, imgH int
	if isImage {
		headLen := min(totalSize, int64(256<<10))
		headBuf := make([]byte, headLen)
		if n, _ := r.ReadAt(headBuf, 0); n > 0 {
			if w, h, _, dimErr := ReadImageDimensions(headBuf[:n]); dimErr == nil {
				imgW, imgH = w, h
			}
		}
	}

	sess := c.Session()
	chunkSize := sess.SharefileSettings.ChunkSizeFile
	if chunkSize <= 0 {
		chunkSize = defaultUploadChunkSize
	} else {
		chunkSize = max(chunkSize, minUploadChunkSize)
	}
	if isImage {
		// Photos upload in a single multipart frame per Zalo photo_original protocol.
		chunkSize = totalSize
	}

	totalChunks := max(int((totalSize+chunkSize-1)/chunkSize), 1)
	clientIDNum := nextClientTimestampID()
	clientFileID := strconv.FormatInt(clientIDNum, 10)
	typeParam := "2"
	if isGroup {
		typeParam = "11"
	}

	if checksum == "" {
		h := sha256.New()
		sr := io.NewSectionReader(r, 0, totalSize)
		if _, err := io.Copy(h, sr); err != nil {
			return UploadResult{}, fmt.Errorf("hash attachment: %w", err)
		}
		checksum = hex.EncodeToString(h.Sum(nil))
	}

	chunkBuf := make([]byte, min(chunkSize, totalSize))
	var lastResp []byte
	for chunkIdx := range totalChunks {
		start := int64(chunkIdx) * chunkSize
		end := min(start+chunkSize, totalSize)
		partLen := int(end - start)
		chunkBytes := chunkBuf[:partLen]
		if _, err := io.ReadFull(io.NewSectionReader(r, start, int64(partLen)), chunkBytes); err != nil {
			return UploadResult{}, fmt.Errorf("read upload chunk %d: %w", chunkIdx+1, err)
		}

		queryParams := map[string]any{
			paramTotalSize: totalSize,
			"chunkId":      chunkIdx + 1,
			"totalChunk":   totalChunks,
			paramFileName:  cleanName,
			paramClientID:  clientIDNum,
			paramIMEI:      sess.IMEI,
			"isE2EE":       0,
			"jxl":          0,
		}
		if isGroup {
			queryParams[paramGroupID] = threadID
		} else {
			queryParams[paramToID] = threadID
		}

		respData, err := c.doMultipartUploadWithQueries(
			ctx,
			svcFile,
			uploadPath,
			"chunkContent",
			cleanName,
			chunkBytes,
			nil,
			map[string]string{paramType: typeParam},
			queryParams,
		)
		if err != nil {
			return UploadResult{}, err
		}
		lastResp = respData
	}

	var parsed struct {
		NormalURL    string              `json:"normalUrl"`
		HdURL        string              `json:"hdUrl"`
		ThumbURL     string              `json:"thumbUrl"`
		FileURL      string              `json:"fileUrl"`
		URL          string              `json:"url"`
		FileID       wire.FlexibleString `json:"fileId"`
		PhotoID      wire.FlexibleString `json:"photoId"`
		ClientFileID wire.FlexibleString `json:"clientFileId"`
	}
	if len(lastResp) > 0 {
		_ = json.Unmarshal(lastResp, &parsed)
	}
	urlOut := firstNonEmptyStr(parsed.FileURL, parsed.HdURL, parsed.NormalURL, parsed.URL)
	rawFileID := strings.TrimSpace(string(parsed.FileID))
	if rawFileID == "-1" {
		rawFileID = ""
	}
	rawPhotoID := strings.TrimSpace(string(parsed.PhotoID))
	if rawPhotoID == "-1" {
		rawPhotoID = ""
	}
	fileID := firstNonEmptyStr(rawFileID, rawPhotoID)
	if cfid := strings.TrimSpace(string(parsed.ClientFileID)); cfid != "" {
		clientFileID = cfid
	}

	// Async file/video uploads deliver their final CDN URL via WS cmd 601 (act_type: "file")
	// whenever the HTTP chunk upload ack does not immediately return a URL.
	if urlOut == "" && !isImage {
		wsTr, err := c.getWSTransport()
		if err != nil {
			return UploadResult{}, fmt.Errorf("%w: awaiting async upload callback", err)
		}
		waitKey := firstNonEmptyStr(fileID, clientFileID)
		wsRes, err := wsTr.AwaitUpload(ctx, waitKey)
		if err != nil {
			return UploadResult{}, err
		}
		urlOut = wsRes.FileURL
		if fileID == "" {
			fileID = wsRes.FileID
		}
	}

	return UploadResult{
		FileID:       fileID,
		ClientFileID: clientFileID,
		FileURL:      urlOut,
		NormalURL:    parsed.NormalURL,
		HdURL:        parsed.HdURL,
		ThumbURL:     parsed.ThumbURL,
		FileName:     cleanName,
		FileSize:     totalSize,
		FileType:     fileType,
		Width:        imgW,
		Height:       imgH,
		Checksum:     checksum,
	}, nil
}

// SendVideo sends a video message via file[0] /api/message/forward or /api/group/forward.
func (c *Client) SendVideo(ctx context.Context, threadID, threadType, videoURL, thumbURL string, durationMs int) (string, error) {
	return c.SendVideoWithOptions(ctx, SendVideoInput{
		ThreadID:   threadID,
		ThreadType: threadType,
		VideoURL:   videoURL,
		ThumbURL:   thumbURL,
		DurationMs: durationMs,
	})
}

// SendVideoWithOptions sends a video message with full msgInfo metadata via file[0] forward.
func (c *Client) SendVideoWithOptions(ctx context.Context, in SendVideoInput) (string, error) {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.VideoURL) == "" {
		return "", errors.New("thread_id and video_url must not be empty")
	}
	cliID := newClientID()
	msgInfoMap := map[string]any{
		"videoUrl":    in.VideoURL,
		"thumbUrl":    in.ThumbURL,
		"duration":    in.DurationMs,
		paramWidth:    in.Width,
		paramHeight:   in.Height,
		"fileSize":    in.FileSize,
		paramFileName: in.FileName,
		"checksum":    in.Checksum,
	}
	msgInfoJSON, err := json.Marshal(msgInfoMap)
	if err != nil {
		return "", err
	}

	path := pathMessageForward
	params := map[string]any{
		paramMsgType:  5,
		paramZSource:  704,
		paramMsgInfo:  string(msgInfoJSON),
		paramClientID: cliID,
		paramTTL:      in.TTL,
		paramToID:     in.ThreadID,
	}
	if in.ThreadType == threadTypeGroup {
		path = pathGroupForward
		delete(params, paramToID)
		params[paramGroupID] = in.ThreadID
		params["visibility"] = 0
	}

	data, err := c.DoClassEncryptedPOST(ctx, svcFile, path, antiban.ClassWrite, in.ThreadID, params)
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

// SendVoice sends a voice message via file[0] /api/message/forward or /api/group/forward.
func (c *Client) SendVoice(ctx context.Context, threadID, threadType, voiceURL string, ttl int) (string, error) {
	return c.SendVoiceWithOptions(ctx, SendVoiceInput{
		ThreadID:   threadID,
		ThreadType: threadType,
		VoiceURL:   voiceURL,
		M4AURL:     voiceURL,
		TTL:        ttl,
	})
}

// SendVoiceWithOptions sends a voice message with full msgInfo metadata via file[0] forward.
func (c *Client) SendVoiceWithOptions(ctx context.Context, in SendVoiceInput) (string, error) {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.VoiceURL) == "" {
		return "", errors.New("thread_id and voice_url must not be empty")
	}
	cliID := newClientID()
	m4a := in.M4AURL
	if m4a == "" {
		m4a = in.VoiceURL
	}
	msgInfoJSON, err := json.Marshal(map[string]any{
		"voiceUrl": in.VoiceURL,
		"m4aUrl":   m4a,
		"fileSize": in.FileSize,
		paramTTL:   in.TTL,
	})
	if err != nil {
		return "", err
	}

	path := pathMessageForward
	params := map[string]any{
		paramMsgType:  3,
		paramZSource:  -1,
		paramMsgInfo:  string(msgInfoJSON),
		paramClientID: cliID,
		paramTTL:      in.TTL,
		paramToID:     in.ThreadID,
	}
	if in.ThreadType == threadTypeGroup {
		path = pathGroupForward
		delete(params, paramToID)
		params[paramGroupID] = in.ThreadID
		params["visibility"] = 0
	}

	data, err := c.DoClassEncryptedPOST(ctx, svcFile, path, antiban.ClassWrite, in.ThreadID, params)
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

func normalizeWebLinkURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return trimmed
	}
	return "https://" + trimmed
}

// ParseLink resolves OpenGraph metadata via GET file[0] /api/message/parselink.
func (c *Client) ParseLink(ctx context.Context, linkURL string) (LinkPreviewResult, error) {
	normalized := normalizeWebLinkURL(linkURL)
	if normalized == "" {
		return LinkPreviewResult{}, errors.New("link URL must not be empty")
	}
	data, err := c.DoEncryptedGET(ctx, svcFile, "/api/message/parselink", map[string]any{
		paramLink:    normalized,
		paramVersion: 1,
	})
	if err != nil {
		return LinkPreviewResult{}, err
	}
	var res struct {
		Data struct {
			URL   string         `json:"href"`
			Title string         `json:"title"`
			Desc  string         `json:"desc"`
			Thumb string         `json:"thumb"`
			Src   string         `json:"src"`
			Media map[string]any `json:"media"`
		} `json:"data"`
		URL   string         `json:"href"`
		Title string         `json:"title"`
		Desc  string         `json:"desc"`
		Thumb string         `json:"thumb"`
		Src   string         `json:"src"`
		Media map[string]any `json:"media"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return LinkPreviewResult{}, err
	}
	out := LinkPreviewResult{
		URL:         res.URL,
		Title:       res.Title,
		Description: res.Desc,
		ThumbURL:    res.Thumb,
		Src:         res.Src,
		Media:       res.Media,
	}
	if res.Data.Title != "" || res.Data.URL != "" {
		out = LinkPreviewResult{
			URL:         res.Data.URL,
			Title:       res.Data.Title,
			Description: res.Data.Desc,
			ThumbURL:    res.Data.Thumb,
			Src:         res.Data.Src,
			Media:       res.Data.Media,
		}
	}
	if out.URL == "" {
		out.URL = linkURL
	}
	return out, nil
}

// SendLink sends a rich link message (group uses POST group[0] /api/group/sendlink).
func (c *Client) SendLink(ctx context.Context, threadID, threadType, linkURL, title string) (string, error) {
	return c.SendLinkWithOptions(ctx, SendLinkInput{
		ThreadID:   threadID,
		ThreadType: threadType,
		URL:        linkURL,
		Message:    title,
		Title:      title,
	})
}

// SendLinkWithOptions sends a rich link message with full OpenGraph metadata.
func (c *Client) SendLinkWithOptions(ctx context.Context, in SendLinkInput) (string, error) {
	href := normalizeWebLinkURL(in.URL)
	if strings.TrimSpace(in.ThreadID) == "" || href == "" {
		return "", errors.New("thread_id and url must not be empty")
	}

	title := strings.TrimSpace(in.Title)
	desc := strings.TrimSpace(in.Desc)
	thumb := strings.TrimSpace(in.ThumbURL)
	src := strings.TrimSpace(in.Src)
	mediaMap := in.Media

	// Populate OpenGraph metadata via parseLink when not pre-fetched.
	if title == "" || src == "" || mediaMap == nil {
		if preview, pErr := c.ParseLink(ctx, href); pErr == nil {
			if preview.URL != "" {
				href = preview.URL
			}
			if title == "" {
				title = preview.Title
			}
			if desc == "" {
				desc = preview.Description
			}
			if thumb == "" {
				thumb = preview.ThumbURL
			}
			if src == "" {
				src = preview.Src
			}
			if mediaMap == nil {
				mediaMap = preview.Media
			}
		}
	}

	cliTS := time.Now().UnixMilli()
	cliID := strconv.FormatInt(cliTS, 10)
	msg := strings.TrimSpace(in.Message)
	switch {
	case msg == "":
		msg = href
	case !strings.Contains(msg, href):
		msg = msg + " " + href
	}

	mediaStr := "{}"
	if mediaMap != nil {
		if mb, mErr := json.Marshal(mediaMap); mErr == nil && len(mb) > 0 {
			mediaStr = string(mb)
		}
	}
	params := map[string]any{
		"href":         href,
		"msg":          msg,
		paramTitle:     title,
		"desc":         desc,
		"thumb":        thumb,
		paramSrc:       src,
		paramType:      2,
		paramMedia:     mediaStr,
		paramClientID:  cliTS,
		paramTTL:       in.TTL,
		paramToIDCamel: in.ThreadID,
		"mentionInfo":  "",
	}

	path := "/api/message/link"
	svc := svcChat
	if in.ThreadType == threadTypeGroup {
		path = "/api/group/sendlink"
		svc = svcGroup
		delete(params, paramToIDCamel)
		delete(params, "mentionInfo")
		params[paramGroupID] = in.ThreadID
		if imei := c.Session().IMEI; imei != "" {
			params[paramIMEI] = imei
		}
	}
	data, err := c.DoClassEncryptedPOSTExact(ctx, svc, path, antiban.ClassWrite, in.ThreadID, map[string]string{paramNRetry: "0"}, params)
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

// ScanURL checks a URL against Zalo's phishing/malware scanner.
func (c *Client) ScanURL(ctx context.Context, targetURL string) (ScanURLResult, error) {
	normalized := normalizeWebLinkURL(targetURL)
	if normalized == "" {
		return ScanURLResult{}, errors.New("url must not be empty")
	}
	data, err := c.DoClassEncryptedPOSTExact(ctx, svcFile, "/api/message/scanurl", antiban.ClassRead, "", nil, map[string]any{
		"url": normalized,
	})
	if err != nil {
		return ScanURLResult{}, err
	}
	var res struct {
		Status     int    `json:"status"`
		IsSafe     *bool  `json:"isSafe"`
		RiskLevel  string `json:"riskLevel"`
		WarningMsg string `json:"message"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return ScanURLResult{}, err
	}
	safe := res.Status == 0
	if res.IsSafe != nil {
		safe = *res.IsSafe
	}
	return ScanURLResult{
		URL:        normalized,
		Status:     res.Status,
		IsSafe:     safe,
		RiskLevel:  res.RiskLevel,
		WarningMsg: res.WarningMsg,
	}, nil
}

// SendSticker sends a sticker by ID and category ID.
func (c *Client) SendSticker(ctx context.Context, threadID, threadType string, stickerID, cateID, stickerType int) (string, error) {
	path := "/api/message/sticker"
	svc := svcChat
	cliID := newClientID()
	params := map[string]any{
		"stickerId":   stickerID,
		"cateId":      cateID,
		paramType:     stickerType,
		paramClientID: cliID,
		paramZSource:  101,
		paramToID:     threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/sticker"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoClassEncryptedPOSTWithQuery(ctx, svc, path, antiban.ClassWrite, threadID, map[string]string{paramNRetry: "0"}, params)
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

// SendCard sends a Zalo contact business card via forward with msgType=6.
func (c *Client) SendCard(ctx context.Context, in SendCardInput) (string, error) {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.UserID) == "" {
		return "", errors.New("thread_id and user_id must not be empty")
	}
	qrURL := strings.TrimSpace(in.QRCodeURL)
	if qrURL == "" {
		qrMap, err := c.GetQR(ctx, []string{in.UserID})
		if err != nil {
			return "", fmt.Errorf("fetch contact QR URL: %w", err)
		}
		qrURL = strings.TrimSpace(qrMap[in.UserID])
		if qrURL == "" {
			return "", errors.New("contact QR URL unavailable for contact card")
		}
	}
	cliID := newClientID()
	msgInfoMap := map[string]any{
		"contactUid": in.UserID,
		"qrCodeUrl":  qrURL,
	}
	if strings.TrimSpace(in.PhoneBookName) != "" {
		msgInfoMap["phone"] = strings.TrimSpace(in.PhoneBookName)
	}
	msgInfoJSON, err := json.Marshal(msgInfoMap)
	if err != nil {
		return "", err
	}

	var data jsontext.Value
	if in.ThreadType == threadTypeGroup {
		params := map[string]any{
			paramTTL:      in.TTL,
			paramMsgType:  6,
			paramClientID: cliID,
			paramMsgInfo:  string(msgInfoJSON),
			"visibility":  0,
			paramGroupID:  in.ThreadID,
		}
		data, err = c.DoClassEncryptedPOSTExact(ctx, svcGroup, pathGroupForward, antiban.ClassWrite, in.ThreadID, nil, params)
	} else {
		params := map[string]any{
			paramTTL:       in.TTL,
			paramMsgType:   6,
			paramClientID:  cliID,
			paramMsgInfo:   string(msgInfoJSON),
			paramToIDCamel: in.ThreadID,
		}
		data, err = c.DoClassEncryptedPOST(ctx, svcFile, pathMessageForward, antiban.ClassWrite, in.ThreadID, params)
	}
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

// SendFriendCard sends a native Personal Zalo contact card via /api/message/sendfriend or /api/group/sendfriend.
func (c *Client) SendFriendCard(ctx context.Context, in SendCardNativeInput) (string, error) {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.UserID) == "" {
		return "", errors.New("thread_id and user_id must not be empty")
	}
	cliID := newClientID()
	sess := c.Session()
	params := map[string]any{
		"userId":      in.UserID,
		"phoneReq":    boolToInt(in.PhoneReq),
		paramClientID: cliID,
		paramTTL:      in.TTL,
		paramIMEI:     sess.IMEI,
	}
	svc := svcChat
	path := "/api/message/sendfriend"
	if in.ThreadType == threadTypeGroup {
		svc = svcGroup
		path = "/api/group/sendfriend"
		params[paramGroupID] = in.ThreadID
		params["visibility"] = 0
	} else {
		params[paramToID] = in.ThreadID
	}
	data, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, in.ThreadID, params)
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

// SendBankCard sends a Vietnamese bank transfer / VietQR card via zimsg[0] /api/transfer/card.
func (c *Client) SendBankCard(ctx context.Context, in SendBankCardInput) (string, error) {
	if strings.TrimSpace(in.ThreadID) == "" || strings.TrimSpace(in.NumAccBank) == "" {
		return "", errors.New("thread_id and account number must not be empty")
	}
	bin := ResolveBankBIN(in.BinBank)
	if bin == "" {
		return "", fmt.Errorf("unsupported bank BIN or code: %q", in.BinBank)
	}
	cliID := newClientID()
	accName := strings.ToUpper(strings.TrimSpace(in.NameAcc))
	if accName == "" {
		accName = "---"
	}
	destType := 0
	if in.ThreadType == threadTypeGroup {
		destType = 1
	}
	params := map[string]any{
		"binBank":     bin,
		"numAccBank":  strings.TrimSpace(in.NumAccBank),
		"nameAccBank": accName,
		paramCliMsgID: cliID,
		"tsMsg":       time.Now().UnixMilli(),
		"destUid":     in.ThreadID,
		"destType":    destType,
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcZimsg, "/api/transfer/card", antiban.ClassWrite, in.ThreadID, params)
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

// SendCustomSticker sends a custom animated or static WebP sticker via file[0]
// /api/message/photo_url (1-1) or /api/group/photo_url (group).
func (c *Client) SendCustomSticker(ctx context.Context, in SendCustomStickerInput) (string, error) {
	threadID := strings.TrimSpace(in.ThreadID)
	animatedURL := strings.TrimSpace(in.AnimatedWebPURL)
	thumbURL := strings.TrimSpace(in.StaticThumbURL)
	if threadID == "" || animatedURL == "" || thumbURL == "" {
		return "", errors.New("thread_id, animated_webp_url, and static_thumb_url must not be empty")
	}
	if in.Width <= 0 || in.Height <= 0 {
		return "", errors.New("width and height must be positive")
	}

	webpJSON, err := json.Marshal(map[string]any{
		paramWidth:  in.Width,
		paramHeight: in.Height,
		"url":       animatedURL,
	})
	if err != nil {
		return "", err
	}
	jcpJSON, err := json.Marshal(map[string]any{
		"pStickerType": 1,
	})
	if err != nil {
		return "", err
	}
	extJSON, err := json.Marshal(map[string]any{
		"sSrcStr":  "",
		"sSrcType": -1,
	})
	if err != nil {
		return "", err
	}
	propsJSON, err := json.Marshal(map[string]any{
		"subType": 0,
		"color":   -1,
		"size":    -1,
		paramType: 3,
		"ext":     string(extJSON),
	})
	if err != nil {
		return "", err
	}

	clientID := nextClientTimestampID()
	contentID := nextClientTimestampID()
	cliID := strconv.FormatInt(clientID, 10)
	path := "/api/message/photo_url"
	params := map[string]any{
		paramClientID:  clientID,
		paramTitle:     "",
		"oriUrl":       animatedURL,
		"hdUrl":        animatedURL,
		"thumbUrl":     thumbURL,
		paramWidth:     in.Width,
		paramHeight:    in.Height,
		"thumb_width":  in.Width,
		"thumb_height": in.Height,
		"contentId":    contentID,
		"webp":         string(webpJSON),
		"jcp":          string(jcpJSON),
		"properties":   string(propsJSON),
		paramZSource:   -1,
		paramTTL:       in.TTL,
		paramToIDCamel: threadID,
	}
	if in.ThreadType == threadTypeGroup {
		path = "/api/group/photo_url"
		delete(params, paramToIDCamel)
		params[paramGroupID] = threadID
		params["visibility"] = 0
	}

	data, err := c.DoClassEncryptedPOSTExact(ctx, svcFile, path, antiban.ClassWrite, threadID, map[string]string{paramNRetry: "0"}, params)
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

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
