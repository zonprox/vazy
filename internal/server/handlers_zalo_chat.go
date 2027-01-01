package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"vazy/internal/ai"
	"vazy/internal/mediacodec"
	"vazy/internal/netguard"
	"vazy/internal/policy"
	"vazy/internal/zalo"
	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/api"
	"vazy/internal/zalo/ws"
)

const (
	maxAttachmentUploadBytes       = 100 << 20 // 100 MiB
	maxAttachmentMultipartOverhead = 1 << 20   // 1 MiB header/boundary allowance
	attachmentUploadMemSpoolBytes  = 2 << 20   // spool uploads > 2 MiB to temp file
	maxConcurrentUploadsPerAccount = 2
	maxConcurrentUploadsGlobal     = 2
	keySafe                        = "safe"
	mimeImageGIF                   = "image/gif"
)

type attachmentStreamUploader interface {
	UploadAttachmentStream(ctx context.Context, accountID, threadID, threadType, fileName string, r io.ReaderAt, totalSize int64, checksum string) (zalo.AttachmentResult, error)
}

func (s *Server) acquireUploadSlot(accountID string) (func(), bool) {
	if s.globalUploadSem != nil {
		select {
		case s.globalUploadSem <- struct{}{}:
		default:
			return nil, false
		}
	}

	s.uploadMu.Lock()
	if s.uploadSlots == nil {
		s.uploadSlots = make(map[string]chan struct{})
	}
	ch, ok := s.uploadSlots[accountID]
	if !ok {
		ch = make(chan struct{}, maxConcurrentUploadsPerAccount)
		s.uploadSlots[accountID] = ch
	}
	s.uploadMu.Unlock()

	select {
	case ch <- struct{}{}:
		return func() {
			<-ch
			if s.globalUploadSem != nil {
				<-s.globalUploadSem
			}
		}, true
	default:
		if s.globalUploadSem != nil {
			<-s.globalUploadSem
		}
		return nil, false
	}
}

func (s *Server) handleFetchCloudHistory(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		GlobalMsgID string `json:"global_msg_id"`
		Count       int    `json:"count"`
	}
	if err := decodeOptionalJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	fetched, err := s.zaloMgr.FetchCloudHistory(r.Context(), accountID, threadID, threadType)
	if err != nil {
		s.writeZaloDomainError(w, "cloud_history_failed", err)
		return
	}
	limit := req.Count
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var beforeSentAt int64
	if gid := strings.TrimSpace(req.GlobalMsgID); gid != "" {
		_ = s.db.SQL().QueryRowContext(r.Context(), `
			SELECT sent_at FROM messages
			WHERE account_id = ? AND thread_id = ? AND (zalo_msg_id = ? OR id = ?)
			LIMIT 1
		`, accountID, threadID, gid, gid).Scan(&beforeSentAt)
	}
	msgs, pageHasMore, loadErr := s.loadThreadMessagesPageDTO(r.Context(), accountID, threadID, limit, beforeSentAt, 0)
	if loadErr != nil {
		s.writeInternalError(w, "messages_list_failed", "Failed to load messages", loadErr)
		return
	}
	hasMore := len(msgs) > 0 && (pageHasMore || (beforeSentAt == 0 && fetched > 0))
	writeJSON(w, http.StatusOK, map[string]any{
		keyMessages: msgs,
		keyHasMore:  hasMore,
	})
}

func (s *Server) handleFetchOlderHistory(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		LastMsgID string `json:"last_msg_id"`
		Count     int    `json:"count"`
	}
	if err := decodeOptionalJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.RequestOldMessages(r.Context(), accountID, threadID, threadType, req.LastMsgID); err != nil {
		s.writeZaloDomainError(w, "older_history_failed", err)
		return
	}
	var beforeSentAt int64
	if req.LastMsgID != "" {
		_ = s.db.SQL().QueryRowContext(r.Context(), `
			SELECT sent_at FROM messages WHERE account_id = ? AND thread_id = ? AND (zalo_msg_id = ? OR id = ?) LIMIT 1
		`, accountID, threadID, req.LastMsgID, req.LastMsgID).Scan(&beforeSentAt)
	}
	limit := req.Count
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	msgs, loadErr := s.loadThreadMessagesDTO(r.Context(), accountID, threadID, limit, beforeSentAt)
	if loadErr != nil {
		s.writeInternalError(w, "messages_list_failed", "Failed to load older messages", loadErr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keyMessages: msgs,
		keyHasMore:  len(msgs) >= limit,
	})
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}

	if r.ContentLength > maxAttachmentUploadBytes+maxAttachmentMultipartOverhead {
		writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "File exceeds 100 MiB upload limit")
		return
	}

	releaseSlot, ok := s.acquireUploadSlot(accountID)
	if !ok {
		writeError(w, http.StatusTooManyRequests, "upload_busy", "Too many concurrent uploads for this account")
		return
	}
	defer releaseSlot()

	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentUploadBytes+maxAttachmentMultipartOverhead)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", "Expected multipart/form-data upload")
		return
	}

	var (
		fileName   string
		memData    []byte
		spoolFile  *os.File
		totalBytes int64
		sniffBuf   bytes.Buffer
		hasher     = sha256.New()
	)
	defer func() {
		if spoolFile != nil {
			name := spoolFile.Name()
			_ = spoolFile.Close()
			_ = os.Remove(name)
		}
	}()

	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			if _, isMax := errors.AsType[*http.MaxBytesError](partErr); isMax {
				writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "File exceeds 100 MiB upload limit")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_multipart", partErr.Error())
			return
		}
		if part.FormName() != keyFile {
			_ = part.Close()
			continue
		}
		fileName = strings.TrimSpace(part.FileName())
		limited := io.LimitReader(part, maxAttachmentUploadBytes+1)
		var memBuf bytes.Buffer
		buf := make([]byte, 32<<10)
		var readErr error
		for {
			n, rErr := limited.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				totalBytes += int64(n)
				if totalBytes > maxAttachmentUploadBytes {
					_ = part.Close()
					writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "File exceeds 100 MiB upload limit")
					return
				}
				if sniffBuf.Len() < 512 {
					need := min(512-sniffBuf.Len(), len(chunk))
					_, _ = sniffBuf.Write(chunk[:need])
				}
				_, _ = hasher.Write(chunk)
				if spoolFile == nil && int64(memBuf.Len()+n) > attachmentUploadMemSpoolBytes {
					tmp, tmpErr := os.CreateTemp("", "vazy-upload-*")
					if tmpErr != nil {
						_ = part.Close()
						s.writeInternalError(w, "upload_spool_failed", "Failed to spool large upload", tmpErr)
						return
					}
					spoolFile = tmp
					if memBuf.Len() > 0 {
						if _, wErr := spoolFile.Write(memBuf.Bytes()); wErr != nil {
							_ = part.Close()
							s.writeInternalError(w, "upload_spool_failed", "Failed to spool large upload", wErr)
							return
						}
						memBuf.Reset()
					}
				}
				if spoolFile != nil {
					if _, wErr := spoolFile.Write(chunk); wErr != nil {
						_ = part.Close()
						s.writeInternalError(w, "upload_spool_failed", "Failed to spool large upload", wErr)
						return
					}
				} else {
					_, _ = memBuf.Write(chunk)
				}
			}
			if rErr != nil {
				if !errors.Is(rErr, io.EOF) {
					readErr = rErr
				}
				break
			}
		}
		_ = part.Close()
		if readErr != nil {
			if _, isMax := errors.AsType[*http.MaxBytesError](readErr); isMax {
				writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "File exceeds 100 MiB upload limit")
				return
			}
			writeError(w, http.StatusBadRequest, "upload_read_failed", readErr.Error())
			return
		}
		if spoolFile == nil {
			memData = memBuf.Bytes()
		}
		break
	}

	if totalBytes == 0 {
		writeError(w, http.StatusBadRequest, "missing_file", "Multipart form field 'file' is required")
		return
	}
	if fileName == "" {
		fileName = "upload.bin"
	}

	detectedMIME := netguard.DetectMagicMIME(sniffBuf.Bytes())
	if !isAllowedUploadMIME(detectedMIME) {
		writeError(w, http.StatusUnsupportedMediaType, "disallowed_upload_mime", "Unsupported upload file type: "+detectedMIME)
		return
	}

	localChecksum := hex.EncodeToString(hasher.Sum(nil))
	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	var (
		res   zalo.AttachmentResult
		upErr error
	)
	if streamer, ok := s.zaloMgr.(attachmentStreamUploader); ok {
		var readerAt io.ReaderAt
		if spoolFile != nil {
			readerAt = spoolFile
		} else {
			readerAt = bytes.NewReader(memData)
		}
		res, upErr = streamer.UploadAttachmentStream(r.Context(), accountID, threadID, threadType, fileName, readerAt, totalBytes, localChecksum)
	} else {
		uploadBytes := memData
		if spoolFile != nil {
			if _, seekErr := spoolFile.Seek(0, io.SeekStart); seekErr != nil {
				s.writeInternalError(w, "upload_spool_failed", "Failed to read spooled upload", seekErr)
				return
			}
			var rErr error
			uploadBytes, rErr = io.ReadAll(io.LimitReader(spoolFile, maxAttachmentUploadBytes))
			if rErr != nil {
				s.writeInternalError(w, "upload_spool_failed", "Failed to read spooled upload", rErr)
				return
			}
		}
		res, upErr = s.zaloMgr.UploadAttachment(r.Context(), accountID, threadID, threadType, fileName, uploadBytes)
	}
	if upErr != nil {
		s.writeZaloDomainError(w, "upload_failed", upErr)
		return
	}

	checksum := res.Checksum
	if checksum == "" {
		checksum = localChecksum
	}
	fileSize := res.FileSize
	if fileSize <= 0 {
		fileSize = totalBytes
	}
	outFileName := res.FileName
	if outFileName == "" {
		outFileName = fileName
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"file_id":   res.FileID,
		"file_url":  s.signMediaURL(accountID, res.FileURL, strings.HasPrefix(detectedMIME, "application/")),
		"file_name": outFileName,
		"file_size": fileSize,
		"mime_type": detectedMIME,
		"width":     res.Width,
		"height":    res.Height,
		"checksum":  checksum,
	})
}

func (s *Server) handleSendVideo(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		VideoURL   string `json:"video_url"`
		ThumbURL   string `json:"thumb_url"`
		DurationMs int    `json:"duration_ms"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		FileSize   int64  `json:"file_size"`
		FileName   string `json:"file_name"`
		Checksum   string `json:"checksum"`
		TTLMs      int64  `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	rawVideo := s.unwrapMediaURL(accountID, req.VideoURL)
	rawThumb := s.unwrapMediaURL(accountID, req.ThumbURL)
	if rawVideo == "" {
		writeError(w, http.StatusBadRequest, "invalid_video_url", "video_url is required")
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	zaloMsgID, err := s.zaloMgr.SendVideo(r.Context(), accountID, zalo.SendVideoRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		VideoURL:   rawVideo,
		ThumbURL:   rawThumb,
		DurationMs: req.DurationMs,
		Width:      req.Width,
		Height:     req.Height,
		FileSize:   req.FileSize,
		FileName:   req.FileName,
		Checksum:   req.Checksum,
		TTL:        req.TTLMs,
	})
	if err != nil {
		s.writeZaloDomainError(w, "send_video_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindVideo, "",
		[]richMessageAttachment{{
			Kind:       kindVideo,
			URL:        rawVideo,
			ThumbURL:   rawThumb,
			FileName:   req.FileName,
			FileSize:   req.FileSize,
			MIME:       mimeVideoMP4,
			Width:      req.Width,
			Height:     req.Height,
			DurationMs: req.DurationMs,
		}}, req.TTLMs, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func (s *Server) handleSendVoice(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		VoiceURL   string `json:"voice_url"`
		FileSize   int64  `json:"file_size"`
		DurationMs int    `json:"duration_ms"`
		TTLMs      int    `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	rawVoice := s.unwrapMediaURL(accountID, req.VoiceURL)
	if rawVoice == "" {
		writeError(w, http.StatusBadRequest, "invalid_voice_url", "voice_url is required")
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	zaloMsgID, err := s.zaloMgr.SendVoiceWithOptions(r.Context(), accountID, zalo.SendVoiceRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		VoiceURL:   rawVoice,
		FileSize:   req.FileSize,
		TTL:        req.TTLMs,
	})
	if err != nil {
		s.writeZaloDomainError(w, "send_voice_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindAudio, "",
		[]richMessageAttachment{{
			Kind:       kindAudio,
			URL:        rawVoice,
			FileSize:   req.FileSize,
			DurationMs: req.DurationMs,
			MIME:       mimeAudioAAC,
		}}, int64(req.TTLMs), scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func (s *Server) handleSendLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		Href  string         `json:"href"`
		Msg   string         `json:"msg"`
		Title string         `json:"title"`
		Desc  string         `json:"desc"`
		Thumb string         `json:"thumb"`
		Src   string         `json:"src"`
		Media map[string]any `json:"media"`
		TTLMs int64          `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Href) == "" {
		writeError(w, http.StatusBadRequest, "invalid_href", "href is required")
		return
	}

	rawThumb := s.unwrapMediaURL(accountID, req.Thumb)
	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	zaloMsgID, err := s.zaloMgr.SendLinkWithOptions(r.Context(), accountID, zalo.SendLinkRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		URL:        req.Href,
		Message:    req.Msg,
		Title:      req.Title,
		Desc:       req.Desc,
		ThumbURL:   rawThumb,
		Src:        req.Src,
		Media:      req.Media,
		TTL:        req.TTLMs,
	})
	if err != nil {
		s.writeZaloDomainError(w, "send_link_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	contentText := strings.TrimSpace(req.Msg)
	if contentText == "" {
		contentText = strings.TrimSpace(req.Href)
	}
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, keyLink, contentText,
		[]richMessageAttachment{{
			Kind:        keyLink,
			Href:        req.Href,
			URL:         req.Href,
			ThumbURL:    rawThumb,
			Title:       req.Title,
			Description: req.Desc,
		}}, req.TTLMs, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func (s *Server) handleSendSticker(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		ID               int    `json:"id"`
		CatID            int    `json:"cat_id"`
		Type             int    `json:"type"`
		TTLMs            int64  `json:"ttl_ms"`
		StickerURL       string `json:"sticker_url"`
		StickerSpriteURL string `json:"sticker_sprite_url"`
		ThumbURL         string `json:"thumb_url"`
		TotalFrames      int    `json:"total_frames"`
		Duration         int    `json:"duration"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	zaloMsgID, err := s.zaloMgr.SendSticker(r.Context(), accountID, threadID, threadType, req.ID, req.CatID, req.Type)
	if err != nil {
		s.writeZaloDomainError(w, "send_sticker_failed", err)
		return
	}

	rawSpriteURL := s.unwrapMediaURL(accountID, req.StickerSpriteURL)
	rawStickerURL := s.unwrapMediaURL(accountID, req.StickerURL)
	if zalo.IsAllowedZaloStickerURL(rawSpriteURL) && isSafeProxyTargetURL(rawSpriteURL) &&
		(req.TotalFrames > 1 || rawStickerURL == "" || isZaloStickerWebpcURL(rawStickerURL)) {
		rawStickerURL = rawSpriteURL
	}
	if !zalo.IsAllowedZaloStickerURL(rawStickerURL) || !isSafeProxyTargetURL(rawStickerURL) {
		rawStickerURL = api.StickerWebpURL(req.ID)
	}
	rawThumbURL := s.unwrapMediaURL(accountID, req.ThumbURL)
	if !zalo.IsAllowedZaloStickerURL(rawThumbURL) || !isSafeProxyTargetURL(rawThumbURL) {
		rawThumbURL = rawStickerURL
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindSticker, "",
		[]richMessageAttachment{{
			Kind:       kindSticker,
			URL:        rawStickerURL,
			ThumbURL:   rawThumbURL,
			Width:      130,
			Height:     130,
			DurationMs: computeStickerFrameDelayMs(req.TotalFrames, req.Duration),
			StickerID:  req.ID,
			StickerCat: req.CatID,
		}}, req.TTLMs, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func isAllowedCustomStickerMIME(detected string) bool {
	switch strings.ToLower(strings.TrimSpace(detected)) {
	case mimeImageGIF, mimeImageWebP, mimeImagePNG:
		return true
	default:
		return false
	}
}

func (s *Server) handleSendCustomSticker(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if threadID == "" {
		writeError(w, http.StatusBadRequest, "invalid_thread_id", "thread_id is required")
		return
	}

	const maxStickerBodyBytes = mediacodec.CustomStickerMaxInputBytes + maxAttachmentMultipartOverhead
	if r.ContentLength > maxStickerBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Custom sticker exceeds 8 MiB upload limit")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxStickerBodyBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", "Expected multipart/form-data upload")
		return
	}

	var (
		rawBytes []byte
		ttlMs    int64
	)
	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			if _, isMax := errors.AsType[*http.MaxBytesError](partErr); isMax {
				writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Custom sticker exceeds 8 MiB upload limit")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_multipart", partErr.Error())
			return
		}

		formName := part.FormName()
		switch formName {
		case "ttl_ms":
			ttlRaw, readErr := io.ReadAll(io.LimitReader(part, 64))
			_ = part.Close()
			if readErr != nil {
				writeError(w, http.StatusBadRequest, "invalid_ttl_ms", "Failed to read ttl_ms")
				return
			}
			if trimmedTTL := strings.TrimSpace(string(ttlRaw)); trimmedTTL != "" {
				parsedTTL, convErr := strconv.ParseInt(trimmedTTL, 10, 64)
				if convErr != nil || parsedTTL < 0 {
					writeError(w, http.StatusBadRequest, "invalid_ttl_ms", "ttl_ms must be a non-negative integer")
					return
				}
				ttlMs = parsedTTL
			}
		case keyFile:
			data, readErr := io.ReadAll(io.LimitReader(part, mediacodec.CustomStickerMaxInputBytes+1))
			_ = part.Close()
			if readErr != nil {
				if _, isMax := errors.AsType[*http.MaxBytesError](readErr); isMax {
					writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Custom sticker exceeds 8 MiB upload limit")
					return
				}
				writeError(w, http.StatusBadRequest, "upload_read_failed", readErr.Error())
				return
			}
			if int64(len(data)) > mediacodec.CustomStickerMaxInputBytes {
				writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", "Custom sticker exceeds 8 MiB upload limit")
				return
			}
			rawBytes = data
		default:
			_ = part.Close()
		}
	}

	if len(rawBytes) == 0 {
		writeError(w, http.StatusBadRequest, "missing_file", "Multipart form field 'file' is required")
		return
	}

	detectedMIME := netguard.DetectMagicMIME(rawBytes)
	if !isAllowedCustomStickerMIME(detectedMIME) {
		writeError(w, http.StatusUnsupportedMediaType, "disallowed_upload_mime", "Unsupported custom sticker image type: "+detectedMIME)
		return
	}

	if s.customStickerSem != nil {
		select {
		case s.customStickerSem <- struct{}{}:
			defer func() { <-s.customStickerSem }()
		default:
			writeError(w, http.StatusTooManyRequests, "encode_busy", "Custom sticker encoder is busy")
			return
		}
	}

	assets, encErr := mediacodec.EncodeCustomSticker(rawBytes, mediacodec.CustomStickerOptions{})
	if encErr != nil {
		if errors.Is(encErr, mediacodec.ErrInvalidSticker) {
			writeError(w, http.StatusBadRequest, "invalid_sticker", encErr.Error())
			return
		}
		writeError(w, http.StatusUnprocessableEntity, "sticker_encode_failed", encErr.Error())
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	webpUpload, upErr := s.zaloMgr.UploadAttachment(r.Context(), accountID, threadID, threadType, "sticker.webp", assets.WebPData)
	if upErr != nil {
		s.writeZaloDomainError(w, "upload_failed", upErr)
		return
	}
	webpURL := strings.TrimSpace(webpUpload.NormalURL)
	if webpURL == "" {
		webpURL = strings.TrimSpace(webpUpload.FileURL)
	}
	if webpURL == "" {
		writeError(w, http.StatusBadGateway, "upload_failed", "Uploaded sticker WebP returned empty URL")
		return
	}

	thumbUpload, upErr := s.zaloMgr.UploadAttachment(r.Context(), accountID, threadID, threadType, "thumb.png", assets.ThumbPNG)
	if upErr != nil {
		s.writeZaloDomainError(w, "upload_failed", upErr)
		return
	}
	thumbURL := strings.TrimSpace(thumbUpload.NormalURL)
	if thumbURL == "" {
		thumbURL = strings.TrimSpace(thumbUpload.FileURL)
	}
	if thumbURL == "" {
		writeError(w, http.StatusBadGateway, "upload_failed", "Uploaded sticker thumbnail returned empty URL")
		return
	}

	zaloMsgID, err := s.zaloMgr.SendCustomSticker(r.Context(), accountID, threadID, threadType, zalo.SendCustomStickerRequest{
		AnimatedWebPURL: webpURL,
		StaticThumbURL:  thumbURL,
		Width:           assets.Width,
		Height:          assets.Height,
		TTL:             ttlMs,
		FrameCount:      assets.FrameCount,
		ByteSize:        int64(len(assets.WebPData)),
		MIME:            mimeImageWebP,
	})
	if err != nil {
		s.writeZaloDomainError(w, "send_custom_sticker_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindSticker, "",
		[]richMessageAttachment{{
			Kind:     kindSticker,
			URL:      webpURL,
			ThumbURL: thumbURL,
			MIME:     mimeImageWebP,
			Width:    assets.Width,
			Height:   assets.Height,
			Payload: map[string]any{
				"custom_sticker": true,
				"p_sticker_type": 1,
			},
		}}, ttlMs, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func (s *Server) handleSendCard(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		UserID      string `json:"user_id"`
		PhoneNumber string `json:"phone_number"`
		QRCodeURL   string `json:"qr_code_url"`
		Native      bool   `json:"native"`
		PhoneReq    bool   `json:"phone_req"`
		TTLMs       int64  `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	targetUID := strings.TrimSpace(req.UserID)
	if targetUID == "" {
		writeError(w, http.StatusBadRequest, "invalid_user_id", "user_id is required")
		return
	}

	resolved := s.resolveCardContactMetadata(r.Context(), accountID, targetUID, req.PhoneNumber, req.QRCodeURL)

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	var (
		zaloMsgID string
		err       error
	)
	if req.Native {
		zaloMsgID, err = s.zaloMgr.SendFriendCard(r.Context(), accountID, zalo.SendFriendCardRequest{
			ThreadID:   threadID,
			ThreadType: threadType,
			UserID:     targetUID,
			PhoneReq:   req.PhoneReq,
			TTL:        req.TTLMs,
		})
	} else {
		zaloMsgID, err = s.zaloMgr.SendCard(r.Context(), accountID, zalo.SendCardRequest{
			ThreadID:      threadID,
			ThreadType:    threadType,
			UserID:        targetUID,
			QRCodeURL:     resolved.qrCodeURL,
			PhoneBookName: resolved.phoneNumber,
			PhoneReq:      req.PhoneReq,
			TTL:           req.TTLMs,
		})
	}
	if err != nil {
		s.writeZaloDomainError(w, "send_card_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindCard, "",
		[]richMessageAttachment{{
			Kind:     kindCard,
			Title:    resolved.displayName,
			FileName: resolved.displayName,
			URL:      resolved.qrCodeURL,
			ThumbURL: resolved.avatarURL,
			Payload: map[string]any{
				keyUserID:      targetUID,
				keyDisplayName: resolved.displayName,
				keyPhoneNumber: resolved.phoneNumber,
				"qr_code_url":  resolved.qrCodeURL,
				keyIsBusiness:  resolved.isBusiness,
			},
		}}, req.TTLMs, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

type resolvedCardContact struct {
	displayName string
	avatarURL   string
	phoneNumber string
	qrCodeURL   string
	isBusiness  bool
}

func (s *Server) resolveCardContactMetadata(ctx context.Context, accountID, targetUID, reqPhone, reqQR string) resolvedCardContact {
	res := resolvedCardContact{
		phoneNumber: strings.TrimSpace(reqPhone),
		qrCodeURL:   s.unwrapMediaURL(accountID, reqQR),
	}

	var (
		alias, dbDisplay, dbZaloName, dbAvatar, dbPhone, bizJSON, extraJSON string
	)
	if s.db != nil {
		_ = s.db.SQL().QueryRowContext(ctx, `
			SELECT alias, display_name, zalo_name, avatar_url, phone_number, biz_pkg_json, extra_json
			FROM zalo_contacts
			WHERE account_id = ? AND user_id = ?
			LIMIT 1
		`, accountID, targetUID).Scan(&alias, &dbDisplay, &dbZaloName, &dbAvatar, &dbPhone, &bizJSON, &extraJSON)
	}

	res.avatarURL = strings.TrimSpace(dbAvatar)
	if res.phoneNumber == "" {
		res.phoneNumber = strings.TrimSpace(dbPhone)
	}
	res.displayName = firstNonEmptyStr(alias, dbDisplay, dbZaloName)
	if res.displayName == targetUID {
		res.displayName = ""
	}

	parseContactJSON := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || trimmed == "{}" {
			return
		}
		var m map[string]any
		if json.Unmarshal([]byte(trimmed), &m) != nil {
			return
		}
		if res.qrCodeURL == "" {
			res.qrCodeURL = payloadStringVal(m, "qr_code_url", "qrCodeUrl", "qrUrl")
		}
		if !res.isBusiness {
			res.isBusiness = payloadBoolVal(m, keyIsBusiness, "isBusiness", "isBiz")
		}
	}
	parseContactJSON(extraJSON)
	parseContactJSON(bizJSON)

	if (res.displayName == "" || res.avatarURL == "") && s.zaloMgr != nil {
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if users, uErr := s.zaloMgr.GetUserInfo(lookupCtx, accountID, []string{targetUID}); uErr == nil && len(users) > 0 {
			u := users[0]
			if cand := firstNonEmptyStr(u.Name, u.ZaloName); cand != "" && cand != targetUID && res.displayName == "" {
				res.displayName = cand
			}
			if res.avatarURL == "" && strings.TrimSpace(u.AvatarURL) != "" {
				res.avatarURL = strings.TrimSpace(u.AvatarURL)
			}
			if res.phoneNumber == "" && strings.TrimSpace(u.Phone) != "" {
				res.phoneNumber = strings.TrimSpace(u.Phone)
			}
		}
	}

	if res.qrCodeURL == "" && s.zaloMgr != nil {
		qrCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if qrs, qErr := s.zaloMgr.GetQR(qrCtx, accountID, []string{targetUID}); qErr == nil {
			if qr := strings.TrimSpace(qrs[targetUID]); qr != "" {
				res.qrCodeURL = qr
			}
		}
	}

	if res.displayName == "" {
		res.displayName = targetUID
	}
	return res
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) handleSendBankCard(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		BIN        string `json:"bin"`
		BankNumber string `json:"bank_number"`
		HolderName string `json:"holder_name"`
		Amount     int64  `json:"amount"`
		Note       string `json:"note"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.BIN) == "" || strings.TrimSpace(req.BankNumber) == "" {
		writeError(w, http.StatusBadRequest, "invalid_bank_card", "bin and bank_number are required")
		return
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	zaloMsgID, err := s.zaloMgr.SendBankCard(r.Context(), accountID, zalo.SendBankCardRequest{
		ThreadID:   threadID,
		ThreadType: threadType,
		BinBank:    req.BIN,
		NumAccBank: req.BankNumber,
		NameAcc:    req.HolderName,
	})
	if err != nil {
		s.writeZaloDomainError(w, "send_bank_card_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindBankCard, req.Note,
		[]richMessageAttachment{{
			Kind:  kindBankCard,
			Title: req.HolderName,
			Payload: map[string]any{
				keyBin:        req.BIN,
				keyBankNumber: req.BankNumber,
				keyHolderName: req.HolderName,
				"amount":      req.Amount,
				keyNote:       req.Note,
			},
		}}, 0, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func (s *Server) handleForwardMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		TargetThreadIDs []string `json:"target_thread_ids"`
		MsgID           string   `json:"msg_id"`
		Message         string   `json:"message"`
		TTLMs           int64    `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(req.TargetThreadIDs) == 0 {
		writeError(w, http.StatusBadRequest, "missing_targets", "target_thread_ids must not be empty")
		return
	}

	forwardText := strings.TrimSpace(req.Message)
	if forwardText == "" && strings.TrimSpace(req.MsgID) != "" {
		_ = s.db.SQL().QueryRowContext(r.Context(), `
			SELECT content_text FROM messages WHERE account_id = ? AND (zalo_msg_id = ? OR id = ?) LIMIT 1
		`, accountID, req.MsgID, req.MsgID).Scan(&forwardText)
	}

	var userTargets, groupTargets []string
	for _, tid := range req.TargetThreadIDs {
		if s.resolveThreadType(r.Context(), accountID, tid, "") == threadTypeGroup {
			groupTargets = append(groupTargets, tid)
		} else {
			userTargets = append(userTargets, tid)
		}
	}

	dispatchGroup := func(ctx context.Context, targets []string, tt string) error {
		if len(targets) == 0 {
			return nil
		}
		ids, err := s.zaloMgr.ForwardMessage(ctx, accountID, zalo.ForwardMessageRequest{
			ThreadIDs:  targets,
			ThreadType: tt,
			Message:    forwardText,
			TTL:        req.TTLMs,
		})
		if err != nil {
			return err
		}
		for i, tid := range targets {
			mid := ""
			if i < len(ids) {
				mid = ids[i]
			}
			scope, _, _ := s.policyEng.GetScope(ctx, accountID, tid, tt)
			_ = s.persistAndBroadcastOutboundMessage(
				ctx, accountID, tid, tt, mid, keyText, forwardText,
				nil, req.TTLMs, scope.Mode != policy.ModeIgnore,
			)
		}
		return nil
	}

	if err := dispatchGroup(r.Context(), userTargets, threadTypeUser); err != nil {
		s.writeZaloDomainError(w, "forward_failed", err)
		return
	}
	if err := dispatchGroup(r.Context(), groupTargets, threadTypeGroup); err != nil {
		s.writeZaloDomainError(w, "forward_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAddReaction(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	msgID := strings.TrimSpace(r.PathValue("mid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		ThreadID   string `json:"thread_id"`
		ThreadType string `json:"thread_type"`
		Icon       string `json:"icon"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, req.ThreadID, req.ThreadType)
	cliMsgID := s.lookupCliMsgID(r.Context(), accountID, msgID)
	if _, err := s.zaloMgr.AddReactionWithOptions(r.Context(), accountID, zalo.AddReactionRequest{
		ThreadID:   req.ThreadID,
		ThreadType: tt,
		MsgID:      msgID,
		CliMsgID:   cliMsgID,
		Icon:       req.Icon,
	}); err != nil {
		s.writeZaloDomainError(w, "reaction_failed", err)
		return
	}
	spec := api.LookupReaction(req.Icon)
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      wsEventMessageUpdated,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			keyThreadID:  req.ThreadID,
			keyZaloMsgID: msgID,
			keyCliMsgID:  cliMsgID,
			keySenderUID: keySelf,
			"by_self":    true,
			keyAction:    "reaction",
			"r_icon":     req.Icon,
			"r_type":     spec.RType,
		},
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUndoMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	msgID := strings.TrimSpace(r.PathValue("mid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		ThreadID   string `json:"thread_id"`
		ThreadType string `json:"thread_type"`
		CliMsgID   string `json:"cli_msg_id"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, req.ThreadID, req.ThreadType)
	cliMsgID := strings.TrimSpace(req.CliMsgID)
	if cliMsgID == "" {
		cliMsgID = s.lookupCliMsgID(r.Context(), accountID, msgID)
	}
	if err := s.zaloMgr.UndoMessage(r.Context(), accountID, req.ThreadID, tt, msgID, cliMsgID); err != nil {
		s.writeZaloDomainError(w, "undo_failed", err)
		return
	}

	nowMs := time.Now().UTC().UnixMilli()
	var selfUID string
	_ = s.db.SQL().QueryRowContext(r.Context(), `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, accountID).Scan(&selfUID)

	var (
		isRecalledInt   int
		recalledAt      int64
		recalledBy      string
		recallPreserved int
	)
	_ = s.db.SQL().QueryRowContext(r.Context(), `
		SELECT is_recalled, recalled_at, recalled_by, recall_preserved
		FROM messages
		WHERE account_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ? OR id = ?)
		LIMIT 1
	`, accountID, msgID, cliMsgID, msgID).Scan(&isRecalledInt, &recalledAt, &recalledBy, &recallPreserved)

	if isRecalledInt == 0 {
		type recallMarker interface {
			MarkMessageRecalled(ctx context.Context, accountID, selfUID, zaloMsgID, cliMsgID, realMsgID, recalledBy string, recalledAtMs int64) ([]string, string)
		}
		if marker, ok := s.zaloMgr.(recallMarker); ok {
			marker.MarkMessageRecalled(r.Context(), accountID, selfUID, msgID, cliMsgID, "", selfUID, nowMs)
			_ = s.db.SQL().QueryRowContext(r.Context(), `
				SELECT is_recalled, recalled_at, recalled_by, recall_preserved
				FROM messages
				WHERE account_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ? OR id = ?)
				LIMIT 1
			`, accountID, msgID, cliMsgID, msgID).Scan(&isRecalledInt, &recalledAt, &recalledBy, &recallPreserved)
		}
	}

	if recalledAt <= 0 {
		recalledAt = nowMs
	}
	if recalledBy == "" {
		recalledBy = selfUID
	}

	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      wsEventMessageUpdated,
		AccountID: accountID,
		Timestamp: recalledAt,
		Payload: map[string]any{
			keyThreadID:        req.ThreadID,
			keyZaloMsgID:       msgID,
			keyCliMsgID:        cliMsgID,
			keyAction:          "undo",
			keyIsRecalled:      true,
			"recalled_at":      recalledAt,
			"recalled_by":      recalledBy,
			"recall_preserved": recallPreserved == 1,
		},
	})
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: accountID,
		Timestamp: recalledAt,
		Payload: map[string]any{
			keyAction:   "message_recalled",
			keyThreadID: req.ThreadID,
		},
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	msgID := strings.TrimSpace(r.PathValue("mid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		ThreadID string `json:"thread_id"`
		OnlyMe   bool   `json:"only_me"`
	}
	if err := decodeOptionalJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var ownerUID, cliMsgID, dbThreadID string
	_ = s.db.SQL().QueryRowContext(r.Context(), `
		SELECT thread_id, cli_msg_id, sender_uid FROM messages
		WHERE account_id = ? AND (zalo_msg_id = ? OR id = ?) LIMIT 1
	`, accountID, msgID, msgID).Scan(&dbThreadID, &cliMsgID, &ownerUID)
	if req.ThreadID == "" {
		req.ThreadID = dbThreadID
	}
	if cliMsgID == "" {
		cliMsgID = msgID
	}
	tt := s.resolveThreadType(r.Context(), accountID, req.ThreadID, "")
	if err := s.zaloMgr.DeleteMessage(r.Context(), accountID, zalo.DeleteMessageRequest{
		ThreadID:   req.ThreadID,
		ThreadType: tt,
		MsgID:      msgID,
		CliMsgID:   cliMsgID,
		OwnerUID:   ownerUID,
		OnlyMe:     req.OnlyMe,
	}); err != nil {
		s.writeZaloDomainError(w, "delete_message_failed", err)
		return
	}
	if req.OnlyMe {
		s.wsHub.Broadcast(ai.RealtimeEvent{
			Type:      wsEventMessageUpdated,
			AccountID: accountID,
			Timestamp: time.Now().UTC().UnixMilli(),
			Payload: map[string]any{
				keyThreadID:        req.ThreadID,
				keyZaloMsgID:       msgID,
				keyAction:          actionDelete,
				"is_deleted_local": true,
			},
		})
	} else {
		s.broadcastRecalledUpdate(r.Context(), accountID, req.ThreadID, msgID, cliMsgID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) broadcastRecalledUpdate(ctx context.Context, accountID, threadID, msgID, cliMsgID string) {
	nowMs := time.Now().UTC().UnixMilli()
	var selfUID string
	_ = s.db.SQL().QueryRowContext(ctx, `SELECT COALESCE(zalo_uid, '') FROM zalo_accounts WHERE id = ?`, accountID).Scan(&selfUID)

	var (
		isRecalledInt   int
		recalledAt      int64
		recalledBy      string
		recallPreserved int
	)
	_ = s.db.SQL().QueryRowContext(ctx, `
		SELECT is_recalled, recalled_at, recalled_by, recall_preserved
		FROM messages
		WHERE account_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ? OR id = ?)
		LIMIT 1
	`, accountID, msgID, cliMsgID, msgID).Scan(&isRecalledInt, &recalledAt, &recalledBy, &recallPreserved)

	if isRecalledInt == 0 {
		type recallMarker interface {
			MarkMessageRecalled(ctx context.Context, accountID, selfUID, zaloMsgID, cliMsgID, realMsgID, recalledBy string, recalledAtMs int64) ([]string, string)
		}
		if marker, ok := s.zaloMgr.(recallMarker); ok {
			marker.MarkMessageRecalled(ctx, accountID, selfUID, msgID, cliMsgID, "", selfUID, nowMs)
			_ = s.db.SQL().QueryRowContext(ctx, `
				SELECT is_recalled, recalled_at, recalled_by, recall_preserved
				FROM messages
				WHERE account_id = ? AND (zalo_msg_id = ? OR cli_msg_id = ? OR id = ?)
				LIMIT 1
			`, accountID, msgID, cliMsgID, msgID).Scan(&isRecalledInt, &recalledAt, &recalledBy, &recallPreserved)
		}
	}

	if recalledAt <= 0 {
		recalledAt = nowMs
	}
	if recalledBy == "" {
		recalledBy = selfUID
	}

	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      wsEventMessageUpdated,
		AccountID: accountID,
		Timestamp: recalledAt,
		Payload: map[string]any{
			keyThreadID:        threadID,
			keyZaloMsgID:       msgID,
			keyCliMsgID:        cliMsgID,
			keyAction:          "undo",
			keyIsRecalled:      true,
			"recalled_at":      recalledAt,
			"recalled_by":      recalledBy,
			"recall_preserved": recallPreserved == 1,
		},
	})
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      eventConvUpdated,
		AccountID: accountID,
		Timestamp: recalledAt,
		Payload: map[string]any{
			keyAction:   "message_recalled",
			keyThreadID: threadID,
		},
	})
}

func (s *Server) handleSendTyping(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if s.getChatSettings(r.Context()).BlockTyping {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if err := s.zaloMgr.SendTyping(r.Context(), accountID, threadID, tt); err != nil {
		s.writeZaloDomainError(w, "typing_failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSendSeen(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		MsgIDs []string `json:"msg_ids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if s.getChatSettings(r.Context()).BlockSeen {
		// Suppress outbound Zalo seenv2 receipt while still clearing local Vazy unread badge.
		_, _ = s.db.SQL().ExecContext(r.Context(), `
			UPDATE zalo_conversations
			SET unread_count = 0, unread_marked = 0, updated_at = ?
			WHERE account_id = ? AND thread_id = ?
		`, time.Now().UTC().Unix(), accountID, threadID)
		s.db.MarkDirty()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	tt := s.resolveThreadType(r.Context(), accountID, threadID, "")
	if len(req.MsgIDs) > 0 {
		items := make([]zalo.ReceiptMessage, 0, len(req.MsgIDs))
		for _, mid := range req.MsgIDs {
			items = append(items, zalo.ReceiptMessage{
				GlobalMsgID: mid,
				CliMsgID:    s.lookupCliMsgID(r.Context(), accountID, mid),
				Timestamp:   time.Now().UTC().UnixMilli(),
			})
		}
		if err := s.zaloMgr.SendSeenBatch(r.Context(), accountID, threadID, tt, items); err != nil {
			s.writeZaloDomainError(w, "seen_failed", err)
			return
		}
	}
	s.wsHub.Broadcast(ai.RealtimeEvent{
		Type:      wsEventMessageUpdated,
		AccountID: accountID,
		Timestamp: time.Now().UTC().UnixMilli(),
		Payload: map[string]any{
			keyThreadID:       threadID,
			keyAction:         "seen",
			"delivery_status": "seen",
		},
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleParseLink(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	preview, err := s.zaloMgr.ParseLink(r.Context(), accountID, req.URL)
	if err != nil {
		s.writeZaloDomainError(w, "parse_link_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"href":         preview.URL,
		keyTitle:       preview.Title,
		keyDescription: preview.Description,
		keyThumbURL:    s.signMediaURL(accountID, preview.ThumbURL, false),
		"src":          preview.Src,
		"media":        preview.Media,
	})
}

func (s *Server) handleScanURL(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.zaloMgr.ScanURL(r.Context(), accountID, req.URL)
	if err != nil {
		if isGroupAdminOnlyWireError(err) {
			s.logger.Info("zalo url scan rejected target url", paramAccountID, accountID, "error", err)
			writeJSON(w, http.StatusOK, map[string]any{
				keyURL:       strings.TrimSpace(req.URL),
				keySafe:      true,
				"risk_level": "unknown",
				"reason":     "",
				keySupported: false,
			})
			return
		}
		s.writeZaloDomainError(w, "scan_url_failed", err)
		return
	}
	risk := res.RiskLevel
	if risk == "" {
		if res.IsSafe {
			risk = keySafe
		} else {
			risk = "suspicious"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		keyURL:       res.URL,
		keySafe:      res.IsSafe,
		"risk_level": risk,
		"reason":     res.WarningMsg,
	})
}

func (s *Server) handleListStickerCategories(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	cats, err := s.zaloMgr.GetStickerCategories(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "sticker_categories_failed", err)
		return
	}
	out := make([]map[string]any, len(cats))
	for i, c := range cats {
		out[i] = map[string]any{
			"id":             c.ID,
			keyName:          c.Name,
			"icon_url":       s.signMediaURL(accountID, c.IconURL, false),
			"total_stickers": c.TotalCount,
			"is_animated":    c.Status > 0,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": out})
}

func (s *Server) handleGetStickerCategoryDetail(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	cid, err := strconv.Atoi(strings.TrimSpace(r.PathValue("cid")))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_category_id", "Invalid sticker category id")
		return
	}
	items, err := s.zaloMgr.GetStickerCategoryDetail(r.Context(), accountID, cid)
	if err != nil {
		s.writeZaloDomainError(w, "sticker_detail_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyStickers: s.signStickerItems(accountID, items)})
}

func (s *Server) handleSearchStickers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.zaloMgr.SearchSticker(r.Context(), accountID, q, 1, 30)
	if err != nil {
		s.writeZaloDomainError(w, "sticker_search_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyStickers: s.signStickerItems(accountID, items)})
}

func (s *Server) handleStickerSuggestions(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	suggestions, err := s.zaloMgr.GetStickerSuggestedKeywords(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "sticker_suggestions_failed", err)
		return
	}
	if suggestions == nil {
		suggestions = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": suggestions})
}

func (s *Server) handleSendGIF(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		URL        string `json:"url"`
		PreviewURL string `json:"preview_url"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		Title      string `json:"title"`
		TTLMs      int64  `json:"ttl_ms"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	rawURL := s.unwrapMediaURL(accountID, req.URL)
	if rawURL == "" {
		writeError(w, http.StatusBadRequest, "invalid_gif_url", "url is required")
		return
	}
	rawPreview := s.unwrapMediaURL(accountID, req.PreviewURL)
	if rawPreview == "" {
		rawPreview = rawURL
	}

	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	zaloMsgID, err := s.zaloMgr.SendGIF(r.Context(), accountID, threadID, threadType, zalo.SendGIFRequest{
		URL:        rawURL,
		PreviewURL: rawPreview,
		Width:      req.Width,
		Height:     req.Height,
		Title:      req.Title,
		TTL:        req.TTLMs,
	})
	if err != nil {
		s.writeZaloDomainError(w, "send_gif_failed", err)
		return
	}

	scope, _, _ := s.policyEng.GetScope(r.Context(), accountID, threadID, threadType)
	dto := s.persistAndBroadcastOutboundMessage(
		r.Context(), accountID, threadID, threadType, zaloMsgID, kindGIF, "",
		[]richMessageAttachment{{
			Kind:     kindGIF,
			URL:      rawURL,
			ThumbURL: rawPreview,
			Title:    req.Title,
			Width:    req.Width,
			Height:   req.Height,
		}}, req.TTLMs, scope.Mode != policy.ModeIgnore,
	)
	writeJSON(w, http.StatusCreated, map[string]any{keyMessage: dto})
}

func (s *Server) handleGetPersonalizedStickers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	items, err := s.zaloMgr.GetPersonalizedStickers(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "personalized_stickers_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyStickers: s.signStickerItems(accountID, items)})
}

func (s *Server) handleUpdatePersonalizedStickers(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	var req struct {
		StickerIDs []int `json:"sticker_ids"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.zaloMgr.UpdatePersonalizedStickers(r.Context(), accountID, req.StickerIDs); err != nil {
		s.writeZaloDomainError(w, "update_personalized_stickers_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetStickerSuggestion(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	keyword := firstNonEmptyStr(r.URL.Query().Get("keyword"), r.URL.Query().Get("q"))
	items, err := s.zaloMgr.GetStickerSuggestion(r.Context(), accountID, keyword)
	if err != nil {
		s.writeZaloDomainError(w, "sticker_suggestion_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{keyStickers: s.signStickerItems(accountID, items)})
}

func (s *Server) handleGetMessageStatus(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	threadID := strings.TrimSpace(r.PathValue("tid"))
	rawMsgID := strings.TrimSpace(r.PathValue("mid"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	if threadID == "" || rawMsgID == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "thread_id and message_id are required")
		return
	}
	msgID := rawMsgID
	if s.db != nil {
		var resolvedZaloMsgID string
		if err := s.db.SQL().QueryRowContext(r.Context(), `
			SELECT zalo_msg_id FROM messages
			WHERE account_id = ? AND thread_id = ? AND (id = ? OR zalo_msg_id = ? OR cli_msg_id = ?)
			LIMIT 1
		`, accountID, threadID, rawMsgID, rawMsgID, rawMsgID).Scan(&resolvedZaloMsgID); err == nil && strings.TrimSpace(resolvedZaloMsgID) != "" {
			msgID = strings.TrimSpace(resolvedZaloMsgID)
		}
	}
	threadType := s.resolveThreadType(r.Context(), accountID, threadID, "")
	info, err := s.zaloMgr.GetMessageStatus(r.Context(), accountID, threadID, threadType, msgID)
	if err != nil {
		s.writeZaloDomainError(w, "message_status_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleListGiphyCategories(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	cats, err := s.zaloMgr.GetGiphyCategories(r.Context(), accountID)
	if err != nil {
		s.writeZaloDomainError(w, "giphy_categories_failed", err)
		return
	}
	out := make([]map[string]any, len(cats))
	for i, c := range cats {
		out[i] = map[string]any{
			keyName:        c.Name,
			"name_encoded": c.NameEncode,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": out})
}

func (s *Server) handleTrendingGiphy(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	gifs, err := s.zaloMgr.GetGiphyGifTrending(r.Context(), accountID, 0, 25)
	if err != nil {
		s.writeZaloDomainError(w, "giphy_trending_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"gifs": s.signGiphyGifs(accountID, gifs)})
}

func (s *Server) handleSearchGiphy(w http.ResponseWriter, r *http.Request) {
	if s.zaloMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "zalo_unavailable", "Zalo manager unavailable")
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	if !s.accountExists(r.Context(), accountID) {
		writeError(w, http.StatusNotFound, "account_not_found", "Zalo account not found")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	gifs, err := s.zaloMgr.SearchGiphyGif(r.Context(), accountID, q, 0, 25)
	if err != nil {
		s.writeZaloDomainError(w, "giphy_search_failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"gifs": s.signGiphyGifs(accountID, gifs)})
}

func computeStickerFrameDelayMs(totalFrames, duration int) int {
	if duration <= 0 {
		return 0
	}
	if duration <= 10 {
		// Duration expressed in seconds (e.g. 1..10s total loop).
		frames := max(totalFrames, 1)
		return clampStickerDelayMs((duration * 1000) / frames)
	}
	if totalFrames > 1 && duration >= totalFrames*stickerAPNGMinDelayMs {
		// Total animation cycle duration in ms -> per-frame interval.
		return clampStickerDelayMs(duration / totalFrames)
	}
	return clampStickerDelayMs(duration)
}

func (s *Server) signStickerItems(accountID string, items []zalo.StickerItem) []map[string]any {
	out := make([]map[string]any, len(items))
	for i, it := range items {
		frameMs := computeStickerFrameDelayMs(it.TotalFrames, it.Duration)

		baseURL := it.WebpURL
		if baseURL == "" {
			baseURL = it.StickerURL
		}
		if baseURL == "" {
			baseURL = it.ThumbURL
		}
		if baseURL == "" {
			baseURL = it.URI
		}
		if baseURL == "" && it.ID > 0 {
			baseURL = api.StickerWebpURL(it.ID)
		}

		spriteURL := strings.TrimSpace(it.SpriteURL)
		if spriteURL == "" && it.TotalFrames > 1 && it.ID > 0 {
			spriteURL = api.StickerSpriteURL(it.ID)
		}

		// Prefer the sprite sheet URL when Zalo provides one (webpc is often a single static frame
		// while /sprite contains all animation frames; media_proxy automatically transcodes /sprite
		// to animated APNG and falls back to /webpc if /sprite returns 404).
		animatedURL := baseURL
		if spriteURL != "" && (it.TotalFrames > 1 || baseURL == "" || isZaloStickerWebpcURL(baseURL)) {
			animatedURL = spriteURL
		}
		if spriteURL == "" {
			spriteURL = animatedURL
		}

		out[i] = map[string]any{
			"id":                 it.ID,
			"cat_id":             it.CateID,
			"type":               it.Type,
			keyText:              it.Text,
			"uri":                it.URI,
			"sticker_url":        s.signStickerMediaURL(accountID, animatedURL, frameMs),
			"sticker_sprite_url": s.signStickerMediaURL(accountID, spriteURL, frameMs),
			"total_frames":       it.TotalFrames,
			"duration":           it.Duration,
		}
	}
	return out
}

func (s *Server) signGiphyGifs(accountID string, gifs []zalo.GiphyGif) []map[string]any {
	out := make([]map[string]any, len(gifs))
	for i, g := range gifs {
		out[i] = map[string]any{
			"id":          g.ID,
			keyTitle:      g.Title,
			keyURL:        s.signMediaURL(accountID, g.URL, false),
			"preview_url": s.signMediaURL(accountID, g.PreviewURL, false),
			"width":       g.Width,
			"height":      g.Height,
		}
	}
	return out
}

func (s *Server) lookupCliMsgID(ctx context.Context, accountID, msgID string) string {
	var cliID string
	_ = s.db.SQL().QueryRowContext(ctx, `
		SELECT cli_msg_id FROM messages WHERE account_id = ? AND (zalo_msg_id = ? OR id = ?) LIMIT 1
	`, accountID, msgID, msgID).Scan(&cliID)
	if cliID == "" {
		return msgID
	}
	return cliID
}

func (s *Server) writeZaloDomainError(w http.ResponseWriter, code string, err error) {
	switch {
	case errors.Is(err, zalo.ErrAccountNotFound):
		writeError(w, http.StatusNotFound, "account_not_found", err.Error())
	case errors.Is(err, zalo.ErrSessionExpired), errors.Is(err, ws.ErrSessionExpired):
		writeError(w, http.StatusConflict, "session_expired", err.Error())
	case errors.Is(err, zalo.ErrAccountNotConnected):
		writeError(w, http.StatusConflict, "account_not_connected", err.Error())
	case errors.Is(err, antiban.ErrCircuitOpen),
		errors.Is(err, antiban.ErrHourlyQuotaExceeded),
		errors.Is(err, antiban.ErrDestructiveQuotaExceeded):
		s.logger.Warn("zalo API rate/breaker limited", "code", code, "error", err)
		writeError(w, http.StatusTooManyRequests, "zalo_rate_limited", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		s.logger.Warn("zalo API request timed out", "code", code, "error", err)
		writeError(w, http.StatusGatewayTimeout, "zalo_timeout", "Zalo request timed out")
	default:
		s.logger.Warn("zalo API request failed", "code", code, "error", err)
		writeError(w, http.StatusBadGateway, code, err.Error())
	}
}

func isAllowedUploadMIME(detected string) bool {
	m := strings.ToLower(strings.TrimSpace(detected))
	switch {
	case m == mimeImageJPEG, m == mimeImagePNG, m == mimeImageWebP, m == mimeImageGIF,
		m == mimeVideoMP4,
		m == mimeAudioAAC, m == "audio/mp4", m == "audio/mpeg", m == "audio/ogg", m == "audio/wave", m == "audio/webm",
		m == "application/pdf", m == "application/zip", m == mimeOctetStream,
		strings.HasPrefix(m, "text/plain"):
		return true
	default:
		return false
	}
}
