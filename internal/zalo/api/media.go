package api

import (
	"context"
	"encoding/json/v2"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vazy/internal/zalo/wire"
)

// UploadResult describes an uploaded attachment metadata response.
type UploadResult struct {
	FileURL  string `json:"file_url"`
	FileName string `json:"file_name"`
	FileSize int64  `json:"file_size"`
	FileType string `json:"file_type"`
}

// LinkPreviewResult describes parsed link preview metadata.
type LinkPreviewResult struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ThumbURL    string `json:"thumb_url"`
}

// UploadAttachment uploads an image or file attachment for a thread.
func (c *Client) UploadAttachment(ctx context.Context, threadID, threadType, fileName string, data []byte) (UploadResult, error) {
	if len(data) == 0 {
		return UploadResult{}, errors.New("attachment data must not be empty")
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." {
		cleanName = "attachment.bin"
	}

	ext := strings.ToLower(filepath.Ext(cleanName))
	uploadPath := "/api/message/asyncfile/upload"
	fileType := "file"
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp" {
		uploadPath = "/api/message/photo_original/upload"
		fileType = "image"
	}

	extra := map[string]string{
		paramToID:    threadID,
		"totalSize":  strconv.Itoa(len(data)),
		"chunkId":    "1",
		"totalChunk": "1",
		"fileName":   cleanName,
		"imei":       c.session.IMEI,
	}
	if threadType == threadTypeGroup {
		delete(extra, paramToID)
		extra[paramGroupID] = threadID
	}

	respData, err := c.DoMultipartUpload(ctx, svcFile, uploadPath, "chunkContent", cleanName, data, extra)
	if err != nil {
		return UploadResult{}, err
	}

	var parsed struct {
		NormalURL string `json:"normalUrl"`
		HdURL     string `json:"hdUrl"`
		FileURL   string `json:"fileUrl"`
		URL       string `json:"url"`
	}
	_ = json.Unmarshal(respData, &parsed)
	urlOut := parsed.FileURL
	if urlOut == "" {
		urlOut = parsed.HdURL
	}
	if urlOut == "" {
		urlOut = parsed.NormalURL
	}
	if urlOut == "" {
		urlOut = parsed.URL
	}

	return UploadResult{
		FileURL:  urlOut,
		FileName: cleanName,
		FileSize: int64(len(data)),
		FileType: fileType,
	}, nil
}

// SendVoice sends a voice message to a user or group thread.
func (c *Client) SendVoice(ctx context.Context, threadID, threadType, voiceURL string, ttl int) (string, error) {
	path := "/api/message/voice"
	svc := svcChat
	cliID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	params := map[string]any{
		"voiceUrl":    voiceURL,
		"ttl":         ttl,
		paramClientID: cliID,
		paramToID:     threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/voice"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoEncryptedPOST(ctx, svc, path, params)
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

// SendLink sends a rich link message to a user or group thread.
func (c *Client) SendLink(ctx context.Context, threadID, threadType, linkURL, title string) (string, error) {
	path := "/api/message/link"
	svc := svcChat
	cliID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	params := map[string]any{
		"href":        linkURL,
		"msg":         title,
		paramClientID: cliID,
		paramToID:     threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/link"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoEncryptedPOST(ctx, svc, path, params)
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

// ParseLink asks Zalo to resolve OpenGraph metadata for linkURL.
func (c *Client) ParseLink(ctx context.Context, linkURL string) (LinkPreviewResult, error) {
	data, err := c.DoEncryptedPOST(ctx, svcChat, "/api/link/parse", map[string]any{
		paramLink: linkURL,
		"version": 1,
	})
	if err != nil {
		return LinkPreviewResult{}, err
	}
	var res struct {
		Data struct {
			URL   string `json:"href"`
			Title string `json:"title"`
			Desc  string `json:"desc"`
			Thumb string `json:"thumb"`
		} `json:"data"`
		URL   string `json:"href"`
		Title string `json:"title"`
		Desc  string `json:"desc"`
		Thumb string `json:"thumb"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return LinkPreviewResult{}, err
	}
	out := LinkPreviewResult{
		URL:         res.URL,
		Title:       res.Title,
		Description: res.Desc,
		ThumbURL:    res.Thumb,
	}
	if res.Data.Title != "" || res.Data.URL != "" {
		out = LinkPreviewResult{
			URL:         res.Data.URL,
			Title:       res.Data.Title,
			Description: res.Data.Desc,
			ThumbURL:    res.Data.Thumb,
		}
	}
	if out.URL == "" {
		out.URL = linkURL
	}
	return out, nil
}

// SendSticker sends a sticker by ID and category ID.
func (c *Client) SendSticker(ctx context.Context, threadID, threadType string, stickerID, cateID, stickerType int) (string, error) {
	path := "/api/message/sticker"
	svc := svcChat
	cliID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	params := map[string]any{
		"stickerId":   stickerID,
		"cateId":      cateID,
		paramType:     stickerType,
		paramClientID: cliID,
		paramToID:     threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/sticker"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoEncryptedPOST(ctx, svc, path, params)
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

// SendVideo sends a video message to a user or group thread.
func (c *Client) SendVideo(ctx context.Context, threadID, threadType, videoURL, thumbURL string, durationMs int) (string, error) {
	path := "/api/message/video"
	svc := svcChat
	cliID := strconv.FormatInt(time.Now().UnixMilli(), 10)
	params := map[string]any{
		"videoUrl":    videoURL,
		"thumbUrl":    thumbURL,
		"duration":    durationMs,
		paramClientID: cliID,
		paramToID:     threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/video"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoEncryptedPOST(ctx, svc, path, params)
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
