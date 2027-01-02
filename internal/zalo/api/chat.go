package api

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"time"

	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/wire"
)

const (
	maxReceiptBatchSize = 50
	paramOnlyMe         = "onlyMe"
	literalNull         = "null"
)

// TextStyleName enumerates the 13 Zalo rich-text formatting styles.
type TextStyleName string

const (
	StyleBold          TextStyleName = "b"
	StyleItalic        TextStyleName = "i"
	StyleUnderline     TextStyleName = "u"
	StyleStrikeThrough TextStyleName = "s"
	StyleRed           TextStyleName = "c_db342e"
	StyleOrange        TextStyleName = "c_f27806"
	StyleYellow        TextStyleName = "c_f7b503"
	StyleGreen         TextStyleName = "c_15a85f"
	StyleSmall         TextStyleName = "f_13"
	StyleBig           TextStyleName = "f_18"
	StyleUnorderedList TextStyleName = "lst_1"
	StyleOrderedList   TextStyleName = "lst_2"
	StyleIndent        TextStyleName = "ind_$"
)

// TextStyleSpec specifies a rich-text style span for SendMessage.
type TextStyleSpec struct {
	Start      int           `json:"start"`
	Len        int           `json:"len"`
	Style      TextStyleName `json:"st"`
	IndentSize int           `json:"indentSize,omitempty"`
}

// MentionSpec specifies a text mention span for outbound messages (uid "-1" for @All).
type MentionSpec struct {
	UID  string `json:"uid"`
	Pos  int    `json:"pos"`
	Len  int    `json:"len"`
	Type int    `json:"type"`
}

// QuoteSpec provides the complete wire metadata required by Zalo quote endpoints.
type QuoteSpec struct {
	MsgID       string `json:"qmsgId"`
	CliMsgID    string `json:"qmsgCliId"`
	OwnerUID    string `json:"qmsgOwner"`
	MsgType     int    `json:"qmsgType"`
	Timestamp   int64  `json:"qmsgTs"`
	Text        string `json:"qmsg"`
	Attach      string `json:"qmsgAttach,omitempty"`
	TTL         int64  `json:"qmsgTTL,omitempty"`
	IsEncrypted bool   `json:"is_encrypted,omitempty"`
}

func (q *QuoteSpec) isValid() bool {
	return q != nil &&
		strings.TrimSpace(q.MsgID) != "" &&
		strings.TrimSpace(q.CliMsgID) != "" &&
		strings.TrimSpace(q.OwnerUID) != "" &&
		q.Timestamp > 0
}

// ClientMessageType maps a Zalo wire or normalized msg_type string to the numeric
// qmsgType expected by Personal Zalo quote endpoints.
func ClientMessageType(msgType string) int {
	low := strings.ToLower(strings.TrimSpace(msgType))
	if low == "" {
		return 1
	}
	if n, err := strconv.Atoi(low); err == nil && n > 0 {
		return n
	}
	switch low {
	case "chat.voice", "voice", "audio":
		return 31
	case "chat.photo", "photo", "image":
		return 32
	case "chat.sticker", "sticker":
		return 36
	case "chat.doodle", "doodle":
		return 37
	case "chat.recommended", "link":
		return 38
	case "chat.link", "web_link":
		return 40
	case "chat.location.new", "location":
		return 43
	case "chat.video.msg", "video":
		return 44
	case "chat.undo", "undo":
		return 45
	case "share.file", "file":
		return 46
	case "chat.gif", kindGIF:
		return 49
	case "chat.webcontent":
		return 52
	case "chat.webcontent.v2":
		return 61
	default:
		return 1
	}
}

// AttachmentInput specifies an inline or pre-uploaded attachment bundled into SendMessage.
type AttachmentInput struct {
	FileName string
	Data     []byte
	FileURL  string
	FileID   string
	FileType string // "image" | "file"
	FileSize int64
	Width    int
	Height   int
}

// SendMessageInput captures parameters for SendText / SendMessage.
type SendMessageInput struct {
	ThreadID    string
	ThreadType  string // "user" | "group"
	Text        string
	ClientMsgID string
	Styles      []TextStyleSpec
	QuoteMsgID  string
	Quote       *QuoteSpec
	Mentions    []MentionSpec
	Urgency     string // "" | "important" | "urgent"
	TTL         int64
	Attachments []AttachmentInput
}

// SendMessageResult returns message IDs produced by SendMessage (text + any attachments).
type SendMessageResult struct {
	MsgID       string           `json:"msg_id"`
	Attachments []AttachmentSent `json:"attachments,omitempty"`
}

// AttachmentSent identifies an uploaded and dispatched attachment message.
type AttachmentSent struct {
	MsgID  string       `json:"msg_id"`
	Upload UploadResult `json:"upload"`
}

// ForwardMessageInput specifies parameters for ForwardMessage.
type ForwardMessageInput struct {
	ThreadIDs  []string
	ThreadType string // "user" | "group"
	Message    string
	MsgType    string // e.g. "1" text, "3" voice, "5" video
	MsgInfo    string // serialized JSON metadata when forwarding media
	Reference  string
	FwLvl      int
	TTL        int64
}

// ErrDeleteForAllUnsupported indicates a 1-on-1 chat cannot use only_me=false deletion
// (Zalo requires UndoMessage to recall one's own message for everyone).
var ErrDeleteForAllUnsupported = errors.New("delete for everyone is only supported in group chats; use undo to recall your own message")

// DeleteMessageItem identifies one message inside a batched DeleteMessagesBatch request.
type DeleteMessageItem struct {
	MsgID    string
	CliMsgID string
	OwnerUID string
}

// DeleteMessagesBatchInput specifies parameters for DeleteMessagesBatch.
type DeleteMessagesBatchInput struct {
	ThreadID   string
	ThreadType string // "user" | "group"
	Items      []DeleteMessageItem
	OnlyMe     bool
}

// DeleteMessageInput specifies parameters for DeleteMessage.
type DeleteMessageInput struct {
	ThreadID   string
	ThreadType string // "user" | "group"
	MsgID      string
	CliMsgID   string
	OwnerUID   string
	OnlyMe     bool
}

// AddReactionInput specifies full parameters for AddReactionWithOptions.
type AddReactionInput struct {
	ThreadID   string
	ThreadType string
	MsgID      string
	CliMsgID   string
	Icon       string
	RMsg       []map[string]any
}

// ReceiptMsgInput provides full per-message receipt metadata required by seenv2/deliveredv2.
type ReceiptMsgInput struct {
	CliMsgID    string `json:"cmi"`
	GlobalMsgID string `json:"gmi"`
	SenderUID   string `json:"si"`
	DestUID     string `json:"di"` // "0" if self
	MsgType     int    `json:"mt"`
	St          int    `json:"st"`
	At          int64  `json:"at"`
	Cmd         int    `json:"cmd"`
	Timestamp   int64  `json:"ts"`
}

// CloudMessage represents one historical message retrieved from getCloudMessage.
type CloudMessage struct {
	MsgID       string `json:"msg_id"`
	CliMsgID    string `json:"cli_msg_id,omitempty"`
	SenderUID   string `json:"sender_uid"`
	Content     string `json:"content"`
	MsgType     string `json:"msg_type,omitempty"`
	Timestamp   int64  `json:"ts"`
	At          int64  `json:"at,omitempty"`
	Cmd         int    `json:"cmd,omitempty"`
	St          int    `json:"st,omitempty"`
	Status      int    `json:"status,omitempty"`
	SubType     int    `json:"sub_type,omitempty"`
	TTL         int    `json:"ttl,omitempty"`
	RealMsgID   string `json:"real_msg_id,omitempty"`
	PropertyExt string `json:"property_ext,omitempty"`
}

// SendText sends a 1-1 or group text message (with quote, mentions, styles, urgency, ttl, and attachments).
func (c *Client) SendText(ctx context.Context, in SendMessageInput) (string, error) {
	res, err := c.SendMessage(ctx, in)
	if err != nil {
		return "", err
	}
	return res.MsgID, nil
}

// SendMessage sends a rich 1-1 or group message using the verified Personal Zalo wire endpoints:
//   - Quote: /api/message/quote or /api/group/quote
//   - Group mention: /api/group/mention (mentionInfo serialized as JSON string)
//   - Plain/styled text: /api/message/sms or /api/group/sendmsg
//   - Optional bundled attachments uploaded and dispatched sequentially.
func (c *Client) SendMessage(ctx context.Context, in SendMessageInput) (SendMessageResult, error) {
	if strings.TrimSpace(in.ThreadID) == "" {
		return SendMessageResult{}, errors.New("thread_id must not be empty")
	}
	if in.Text == "" && len(in.Attachments) == 0 {
		return SendMessageResult{}, errors.New("text or attachments must not be empty")
	}

	var result SendMessageResult
	if in.Text != "" {
		msgID, err := c.sendTextPayload(ctx, in)
		if err != nil {
			return SendMessageResult{}, err
		}
		result.MsgID = msgID
	}

	for _, att := range in.Attachments {
		var (
			up  UploadResult
			err error
		)
		if att.FileURL != "" && len(att.Data) == 0 {
			ft := attachmentTypeFile
			if att.FileType == attachmentTypeImage {
				ft = attachmentTypeImage
			}
			up = UploadResult{
				FileURL:  att.FileURL,
				FileID:   att.FileID,
				FileName: att.FileName,
				FileType: ft,
				FileSize: att.FileSize,
				Width:    att.Width,
				Height:   att.Height,
			}
		} else {
			up, err = c.UploadAttachment(ctx, in.ThreadID, in.ThreadType, att.FileName, att.Data)
			if err != nil {
				return result, err
			}
		}
		attMsgID, err := c.dispatchUploadedAttachment(ctx, in.ThreadID, in.ThreadType, up, in.TTL)
		if err != nil {
			return result, err
		}
		result.Attachments = append(result.Attachments, AttachmentSent{
			MsgID:  attMsgID,
			Upload: up,
		})
		if result.MsgID == "" {
			result.MsgID = attMsgID
		}
	}

	return result, nil
}

func isNumericDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (c *Client) sendTextPayload(ctx context.Context, in SendMessageInput) (string, error) {
	cliID := strings.TrimSpace(in.ClientMsgID)
	if !isNumericDigits(cliID) {
		cliID = newClientID()
	}
	isGroup := in.ThreadType == threadTypeGroup

	params := map[string]any{
		paramMessage:  in.Text,
		paramClientID: cliID,
		paramTTL:      in.TTL,
	}
	if isGroup {
		params[paramGroupID] = in.ThreadID
		params["visibility"] = 0
	} else {
		params[paramToID] = in.ThreadID
	}

	if len(in.Styles) > 0 {
		tpJSON, err := json.Marshal(map[string]any{
			"styles": in.Styles,
			"ver":    0,
		})
		if err != nil {
			return "", err
		}
		params["textProperties"] = string(tpJSON)
	}

	switch in.Urgency {
	case "important":
		params["metaData"] = map[string]any{"urgency": 1}
	case "urgent":
		params["metaData"] = map[string]any{"urgency": 2}
	}

	quote := in.Quote

	var svc, path string
	switch {
	case quote.isValid():
		if isGroup {
			svc = svcGroup
			path = "/api/group/quote"
		} else {
			svc = svcChat
			path = "/api/message/quote"
		}
		qType := quote.MsgType
		if qType <= 0 {
			qType = 1
		}
		params["qmsgId"] = quote.MsgID
		params["qmsgCliId"] = quote.CliMsgID
		params["qmsgOwner"] = quote.OwnerUID
		params["qmsgType"] = qType
		params["qmsgTs"] = quote.Timestamp
		params["qmsg"] = quote.Text
		if isGroup {
			params["qmsgAttach"] = quote.Attach
		}
		params["qmsgTTL"] = quote.TTL
		if len(in.Mentions) > 0 && isGroup {
			mJSON, err := json.Marshal(in.Mentions)
			if err != nil {
				return "", err
			}
			params["mentionInfo"] = string(mJSON)
		}
	case isGroup && len(in.Mentions) > 0:
		svc = svcGroup
		path = "/api/group/mention"
		mJSON, err := json.Marshal(in.Mentions)
		if err != nil {
			return "", err
		}
		params["mentionInfo"] = string(mJSON)
	default:
		if isGroup {
			svc = svcGroup
			path = "/api/group/sendmsg"
		} else {
			svc = svcChat
			path = "/api/message/sms"
		}
		if len(in.Mentions) > 0 {
			mJSON, err := json.Marshal(in.Mentions)
			if err != nil {
				return "", err
			}
			params["mentionInfo"] = string(mJSON)
		}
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

// ForwardMessage forwards a text or media payload to one or more threads via file[0].
func (c *Client) ForwardMessage(ctx context.Context, in ForwardMessageInput) ([]string, error) {
	if len(in.ThreadIDs) == 0 {
		return nil, errors.New("at least one target thread_id is required")
	}
	if in.Message == "" && in.MsgInfo == "" {
		return nil, errors.New("message or msg_info must not be empty")
	}

	class := antiban.ClassWrite
	if len(in.ThreadIDs) > 1 {
		class = antiban.ClassDestructive
	}

	cliID := newClientID()
	msgType := in.MsgType
	if msgType == "" {
		msgType = "1"
	}

	msgInfoStr := strings.TrimSpace(in.MsgInfo)
	if msgInfoStr == "" {
		infoMap := map[string]any{
			paramMessage: in.Message,
		}
		if strings.TrimSpace(in.Reference) != "" {
			infoMap["reference"] = in.Reference
		}
		encoded, err := json.Marshal(infoMap)
		if err != nil {
			return nil, err
		}
		msgInfoStr = string(encoded)
	}

	threadScope := in.ThreadIDs[0]
	var (
		data jsontext.Value
		err  error
	)
	if in.ThreadType == threadTypeGroup {
		grids := make([]map[string]any, 0, len(in.ThreadIDs))
		for _, gid := range in.ThreadIDs {
			grids = append(grids, map[string]any{
				paramClientID: newClientID(),
				paramGroupID:  gid,
				paramTTL:      in.TTL,
			})
		}
		params := map[string]any{
			"grids":      grids,
			paramTTL:     in.TTL,
			paramMsgType: msgType,
			"totalIds":   len(grids),
			paramMsgInfo: msgInfoStr,
			"decorLog":   literalNull,
		}
		data, err = c.DoClassEncryptedPOSTExact(ctx, svcFile, "/api/group/mforward", class, threadScope, nil, params)
	} else {
		toIDs := make([]map[string]any, 0, len(in.ThreadIDs))
		for _, tid := range in.ThreadIDs {
			toIDs = append(toIDs, map[string]any{
				paramClientID: newClientID(),
				paramToUID:    tid,
				paramTTL:      in.TTL,
			})
		}
		params := map[string]any{
			"toIds":      toIDs,
			paramTTL:     in.TTL,
			paramMsgType: msgType,
			"totalIds":   len(toIDs),
			paramMsgInfo: msgInfoStr,
			"decorLog":   literalNull,
		}
		data, err = c.DoClassEncryptedPOST(ctx, svcFile, "/api/message/mforward", class, threadScope, params)
	}
	if err != nil {
		return nil, err
	}
	var res struct {
		MsgID   wire.FlexibleString   `json:"msgId"`
		List    []wire.FlexibleString `json:"msgIds"`
		Success []struct {
			ClientID wire.FlexibleString `json:"clientId"`
			MsgID    wire.FlexibleString `json:"msgId"`
		} `json:"success"`
	}
	if err := json.Unmarshal(data, &res); err == nil {
		if len(res.Success) > 0 {
			out := make([]string, 0, len(res.Success))
			for _, item := range res.Success {
				if item.MsgID != "" {
					out = append(out, string(item.MsgID))
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
		if len(res.List) > 0 {
			out := make([]string, len(res.List))
			for i, id := range res.List {
				out[i] = string(id)
			}
			return out, nil
		}
		if res.MsgID != "" {
			return []string{string(res.MsgID)}, nil
		}
	}
	return []string{cliID}, nil
}

// SendSeen sends a seen receipt for a single message (wrapping SendSeenBatch).
func (c *Client) SendSeen(ctx context.Context, threadID, threadType, msgID string) error {
	return c.SendSeenBatch(ctx, threadID, threadType, []ReceiptMsgInput{{
		CliMsgID:    msgID,
		GlobalMsgID: msgID,
		SenderUID:   threadID,
		DestUID:     "0",
		Timestamp:   time.Now().UnixMilli(),
	}})
}

// SendSeenBatch sends full seenv2 receipts (max 50 messages per API call).
func (c *Client) SendSeenBatch(ctx context.Context, threadID, threadType string, items []ReceiptMsgInput) error {
	if len(items) == 0 {
		return nil
	}
	isGroup := threadType == threadTypeGroup
	path := "/api/message/seenv2"
	svc := svcChat
	if isGroup {
		path = "/api/group/seenv2"
		svc = svcGroup
	}

	for start := 0; start < len(items); start += maxReceiptBatchSize {
		end := min(start+maxReceiptBatchSize, len(items))
		batch := items[start:end]
		msgInfos := map[string]any{paramData: batch}
		if isGroup {
			msgInfos[paramGroupID] = threadID
		} else {
			senderID := threadID
			if senderID == "" && batch[0].SenderUID != "" {
				senderID = batch[0].SenderUID
			}
			msgInfos["senderId"] = senderID
		}
		msgInfosJSON, err := json.Marshal(msgInfos)
		if err != nil {
			return err
		}
		params := map[string]any{
			"msgInfos": string(msgInfosJSON),
		}
		if _, err := c.DoClassEncryptedPOSTWithQuery(ctx, svc, path, antiban.ClassRead, threadID, map[string]string{paramNRetry: "0"}, params); err != nil {
			return err
		}
	}
	return nil
}

// SendDelivered sends a delivered receipt for a single message (wrapping SendDeliveredBatch).
func (c *Client) SendDelivered(ctx context.Context, threadID, threadType, msgID string) error {
	return c.SendDeliveredBatch(ctx, threadID, threadType, []ReceiptMsgInput{{
		CliMsgID:    msgID,
		GlobalMsgID: msgID,
		SenderUID:   threadID,
		DestUID:     "0",
		Timestamp:   time.Now().UnixMilli(),
	}}, false)
}

// SendDeliveredBatch sends full deliveredv2 receipts (max 50 messages per API call).
func (c *Client) SendDeliveredBatch(ctx context.Context, threadID, threadType string, items []ReceiptMsgInput, seen bool) error {
	if len(items) == 0 {
		return nil
	}
	isGroup := threadType == threadTypeGroup
	path := "/api/message/deliveredv2"
	svc := svcChat
	if isGroup {
		path = "/api/group/deliveredv2"
		svc = svcGroup
	}
	seenInt := 0
	if seen {
		seenInt = 1
	}

	for start := 0; start < len(items); start += maxReceiptBatchSize {
		end := min(start+maxReceiptBatchSize, len(items))
		batch := items[start:end]
		msgInfos := map[string]any{
			"seen":    seenInt,
			paramData: batch,
		}
		if isGroup {
			msgInfos[paramGroupID] = threadID
		}
		msgInfosJSON, err := json.Marshal(msgInfos)
		if err != nil {
			return err
		}
		params := map[string]any{
			"msgInfos": string(msgInfosJSON),
		}
		if _, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassRead, threadID, params); err != nil {
			return err
		}
	}
	return nil
}

// SendTyping emits a typing indicator to a user or group thread.
func (c *Client) SendTyping(ctx context.Context, threadID, threadType string) error {
	path := "/api/message/typing"
	svc := svcChat
	params := map[string]any{paramToID: threadID, "destType": 3}
	if threadType == threadTypeGroup {
		path = "/api/group/typing"
		svc = svcGroup
		params = map[string]any{paramGroupID: threadID}
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassRead, threadID, params)
	return err
}

// AddReaction adds or removes a reaction on a message via reaction[0].
func (c *Client) AddReaction(ctx context.Context, threadID, threadType, msgID, icon string) error {
	_, err := c.AddReactionWithOptions(ctx, AddReactionInput{
		ThreadID:   threadID,
		ThreadType: threadType,
		MsgID:      msgID,
		CliMsgID:   msgID,
		Icon:       icon,
	})
	return err
}

// AddReactionWithOptions sends a reaction[0] payload.
func (c *Client) AddReactionWithOptions(ctx context.Context, in AddReactionInput) (string, error) {
	spec := LookupReaction(in.Icon)
	cliMsgID := in.CliMsgID
	if cliMsgID == "" {
		cliMsgID = in.MsgID
	}
	rMsg := in.RMsg
	if rMsg == nil {
		gID := any(in.MsgID)
		if n, err := strconv.ParseInt(in.MsgID, 10, 64); err == nil {
			gID = n
		}
		cID := any(cliMsgID)
		if n, err := strconv.ParseInt(cliMsgID, 10, 64); err == nil {
			cID = n
		}
		rMsg = []map[string]any{{
			"gMsgID":  gID,
			"cMsgID":  cID,
			"msgType": 1,
		}}
	}

	msgPayload, err := json.Marshal(map[string]any{
		"rMsg":   rMsg,
		"rIcon":  spec.Icon,
		"rType":  spec.RType,
		"source": spec.Source,
	})
	if err != nil {
		return "", err
	}

	reactEntry := map[string]any{
		paramMessage:  string(msgPayload),
		paramClientID: time.Now().UnixMilli(),
	}

	path := "/api/message/reaction"
	params := map[string]any{
		"react_list": []map[string]any{reactEntry},
		paramToID:    in.ThreadID,
	}
	if in.ThreadType == threadTypeGroup {
		path = "/api/group/reaction"
		delete(params, paramToID)
		params[paramGroupID] = in.ThreadID
	}

	data, err := c.DoClassEncryptedPOST(ctx, svcReaction, path, antiban.ClassWrite, in.ThreadID, params)
	if err != nil {
		return "", err
	}
	var res struct {
		MsgID  wire.FlexibleString `json:"msgId"`
		MsgIDs jsontext.Value      `json:"msgIds"`
	}
	if err := json.Unmarshal(data, &res); err == nil {
		if res.MsgID != "" {
			return string(res.MsgID), nil
		}
		rawIDs := bytes.TrimSpace(res.MsgIDs)
		if len(rawIDs) > 0 && rawIDs[0] == '"' {
			var inner string
			if json.Unmarshal(rawIDs, &inner) == nil {
				rawIDs = bytes.TrimSpace([]byte(inner))
			}
		}
		var idList []wire.FlexibleString
		if len(rawIDs) > 0 && json.Unmarshal(rawIDs, &idList) == nil && len(idList) > 0 {
			return string(idList[0]), nil
		}
	}
	return "", nil
}

// UndoMessage recalls a previously sent message (group uses /api/group/undomsg).
func (c *Client) UndoMessage(ctx context.Context, threadID, threadType, msgID, cliMsgID string) error {
	if cliMsgID == "" {
		cliMsgID = msgID
	}
	cliID := newClientID()
	path := "/api/message/undo"
	svc := svcChat
	params := map[string]any{
		paramMsgID:     msgID,
		paramCliMsgID:  cliMsgID,
		"cliMsgIdUndo": cliMsgID,
		paramClientID:  cliID,
		paramToID:      threadID,
	}
	if threadType == threadTypeGroup {
		path = "/api/group/undomsg"
		svc = svcGroup
		delete(params, paramToID)
		params[paramGroupID] = threadID
		params["visibility"] = 0
	}
	_, err := c.DoClassEncryptedPOST(ctx, svc, path, antiban.ClassWrite, threadID, params)
	return err
}

// DeleteMessage deletes a message locally (onlyMe) or for everyone when allowed (group admin).
func (c *Client) DeleteMessage(ctx context.Context, in DeleteMessageInput) error {
	return c.DeleteMessagesBatch(ctx, DeleteMessagesBatchInput{
		ThreadID:   in.ThreadID,
		ThreadType: in.ThreadType,
		OnlyMe:     in.OnlyMe,
		Items: []DeleteMessageItem{{
			MsgID:    in.MsgID,
			CliMsgID: in.CliMsgID,
			OwnerUID: in.OwnerUID,
		}},
	})
}

// DeleteMessagesBatch deletes one or more messages in a thread in a single Zalo API call.
// For My Documents (send2me_id), onlyMe is always coerced to 1 and ownerId is normalized to
// the authenticated Zalo UID (never literal "self" or "0").
func (c *Client) DeleteMessagesBatch(ctx context.Context, in DeleteMessagesBatchInput) error {
	threadID := strings.TrimSpace(in.ThreadID)
	if threadID == "" {
		return errors.New("thread_id is required")
	}
	if len(in.Items) == 0 {
		return errors.New("at least one message item is required")
	}

	sess := c.Session()
	selfUID := strings.TrimSpace(sess.UID)
	isGroup := in.ThreadType == threadTypeGroup
	isMyDocuments := sess.Send2MeID != "" && threadID == strings.TrimSpace(sess.Send2MeID)

	onlyMe := 0
	switch {
	case isMyDocuments, in.OnlyMe:
		onlyMe = 1
	case !isGroup:
		return ErrDeleteForAllUnsupported
	}

	msgs := make([]map[string]any, 0, len(in.Items))
	for _, item := range in.Items {
		msgID := strings.TrimSpace(item.MsgID)
		if msgID == "" {
			continue
		}
		cliMsgID := strings.TrimSpace(item.CliMsgID)
		if !isNumericDigits(cliMsgID) {
			cliMsgID = msgID
		}
		ownerUID := strings.TrimSpace(item.OwnerUID)
		if isMyDocuments || ownerUID == "" || ownerUID == "0" || strings.EqualFold(ownerUID, "self") {
			ownerUID = selfUID
		}
		if onlyMe == 0 && ownerUID == selfUID {
			return ErrDeleteForAllUnsupported
		}
		msgs = append(msgs, map[string]any{
			paramCliMsgID:    cliMsgID,
			paramGlobalMsgID: msgID,
			"ownerId":        ownerUID,
			"destId":         threadID,
		})
	}
	if len(msgs) == 0 {
		return errors.New("at least one valid message ID is required")
	}

	class := antiban.ClassWrite
	if len(msgs) > 1 {
		class = antiban.ClassDestructive
	}

	if isGroup {
		params := map[string]any{
			paramGroupID:  threadID,
			paramCliMsgID: time.Now().UnixMilli(),
			paramOnlyMe:   onlyMe,
			"msgs":        msgs,
		}
		_, err := c.DoClassEncryptedPOSTExact(ctx, svcGroup, "/api/group/deletemsg", class, threadID, nil, params)
		return err
	}

	params := map[string]any{
		paramToID:     threadID,
		paramCliMsgID: time.Now().UnixMilli(),
		paramOnlyMe:   onlyMe,
		"msgs":        msgs,
	}
	_, err := c.DoClassEncryptedPOST(ctx, svcChat, "/api/message/delete", class, threadID, params)
	return err
}

// FetchCloudHistory retrieves recent and older cloud messages via group_cloud_message[0]
// (/api/cm/getrecentv2 + /api/cm/getoldv2), halting cleanly on hasMore == 0 or error -69.
// Deprecated /api/group/history is NEVER called.
func (c *Client) FetchCloudHistory(ctx context.Context, threadID, threadType string) ([]CloudMessage, error) {
	sess := c.Session()
	cleanGroupID := strings.TrimPrefix(threadID, "g")
	isOA := sess.Send2MeID != "" && threadID == sess.Send2MeID
	_ = threadType

	recentParams := map[string]any{
		"groupId":        cleanGroupID,
		paramGlobalMsgID: "0",
		paramCount:       50,
		"msgIds":         []string{},
		paramSrc:         1,
	}
	if isOA {
		recentParams["isOA"] = 1
	}

	var all []CloudMessage
	recentData, err := c.DoEncryptedGETWithQuery(ctx, svcGroupCloudMessage, "/api/cm/getrecentv2", map[string]string{paramNRetry: "0"}, recentParams)
	if err != nil {
		if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == -69 {
			return all, nil
		}
		return nil, err
	}

	page, hasMore, lastMsgID, err := parseCloudPage(recentData)
	if err != nil {
		return nil, err
	}
	all = append(all, page...)

	for pageIdx := 0; hasMore == 1 && lastMsgID != "" && pageIdx < 20; pageIdx++ {
		oldParams := map[string]any{
			"groupId":        cleanGroupID,
			paramGlobalMsgID: lastMsgID,
			paramCount:       50,
			"msgIds":         []string{lastMsgID},
			paramSrc:         3,
		}
		if isOA {
			oldParams["isOA"] = 1
		}
		oldData, err := c.DoEncryptedGETWithQuery(ctx, svcGroupCloudMessage, "/api/cm/getoldv2", map[string]string{paramNRetry: "0"}, oldParams)
		if err != nil {
			if apiErr, ok := errors.AsType[*wire.APIError](err); ok && apiErr.Code == -69 {
				break
			}
			return all, err
		}
		oldPage, nextMore, nextLast, err := parseCloudPage(oldData)
		if err != nil {
			return all, err
		}
		if len(oldPage) == 0 {
			break
		}
		all = append(all, oldPage...)
		hasMore = nextMore
		lastMsgID = nextLast
	}

	return all, nil
}

// MessageStatusInfo describes delivery and read receipt status for a sent message.
type MessageStatusInfo struct {
	MsgID       string   `json:"msg_id"`
	Status      int      `json:"status"`
	Delivered   []string `json:"delivered,omitempty"`
	Seen        []string `json:"seen,omitempty"`
	DeliveredAt int64    `json:"delivered_at,omitempty"`
	SeenAt      int64    `json:"seen_at,omitempty"`
}

// GetMessageStatus queries delivery and read receipt status for msgID via
// GET /api/message/getStatusMsg (1-1) or GET /api/group/getStatusMsg (group).
func (c *Client) GetMessageStatus(ctx context.Context, threadID, threadType, msgID string) (MessageStatusInfo, error) {
	threadID = strings.TrimSpace(threadID)
	msgID = strings.TrimSpace(msgID)
	if threadID == "" || msgID == "" {
		return MessageStatusInfo{}, errors.New("thread_id and msg_id must not be empty")
	}
	svc := svcChat
	path := "/api/message/getStatusMsg"
	params := map[string]any{
		paramMsgID:       msgID,
		paramGlobalMsgID: msgID,
		paramToID:        threadID,
	}
	if threadType == threadTypeGroup {
		svc = svcGroup
		path = "/api/group/getStatusMsg"
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoClassEncryptedGET(ctx, svc, path, antiban.ClassRead, params)
	if err != nil {
		return MessageStatusInfo{}, err
	}
	var res struct {
		Status        int                `json:"status"`
		Seen          jsontext.Value     `json:"seen"`
		SeenUIDs      jsontext.Value     `json:"seenUids"`
		Delivered     jsontext.Value     `json:"delivered"`
		DeliverUIDs   jsontext.Value     `json:"deliverUids"`
		DeliveredUIDs jsontext.Value     `json:"deliveredUids"`
		SeenAt        wire.FlexibleInt64 `json:"seenAt"`
		DeliveredAt   wire.FlexibleInt64 `json:"deliveredAt"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return MessageStatusInfo{}, err
	}
	seenRaw := res.SeenUIDs
	if len(bytes.TrimSpace(seenRaw)) == 0 {
		seenRaw = res.Seen
	}
	delRaw := res.DeliveredUIDs
	if len(bytes.TrimSpace(delRaw)) == 0 {
		delRaw = res.DeliverUIDs
	}
	if len(bytes.TrimSpace(delRaw)) == 0 {
		delRaw = res.Delivered
	}
	seen, _ := extractUIDSlice(seenRaw)
	delivered, _ := extractUIDSlice(delRaw)
	return MessageStatusInfo{
		MsgID:       msgID,
		Status:      res.Status,
		Delivered:   delivered,
		Seen:        seen,
		DeliveredAt: int64(res.DeliveredAt),
		SeenAt:      int64(res.SeenAt),
	}, nil
}

func parseCloudPage(raw []byte) ([]CloudMessage, int, string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, 0, "", nil
	}
	// Zalo may return data as a JSON-encoded string containing the cloud page object.
	if trimmed[0] == '"' {
		var inner string
		if err := json.Unmarshal(trimmed, &inner); err == nil {
			trimmed = bytes.TrimSpace([]byte(inner))
			if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
				return nil, 0, "", nil
			}
		}
	}
	var page struct {
		HasMore   jsontext.Value       `json:"hasMore"`
		LastMsgID wire.FlexibleString  `json:"lastMsgId"`
		GroupMsgs []wire.WSMessageWire `json:"groupMsgs"`
		Msgs      []wire.WSMessageWire `json:"msgs"`
	}
	if err := json.Unmarshal(trimmed, &page); err != nil {
		return nil, 0, "", err
	}
	hasMore := 0
	if hm := bytes.TrimSpace(page.HasMore); len(hm) > 0 {
		if bytes.Equal(hm, []byte("true")) {
			hasMore = 1
		} else {
			var n wire.FlexibleInt64
			if json.Unmarshal(hm, &n) == nil && n > 0 {
				hasMore = 1
			}
		}
	}
	wireMsgs := page.GroupMsgs
	if len(wireMsgs) == 0 {
		wireMsgs = page.Msgs
	}
	out := make([]CloudMessage, 0, len(wireMsgs))
	lastID := string(page.LastMsgID)
	for _, m := range wireMsgs {
		id := string(m.MsgID)
		if id != "" && lastID == "" {
			lastID = id
		}
		var text string
		if len(m.Content) > 0 && m.Content[0] == '"' {
			_ = json.Unmarshal(m.Content, &text)
		} else {
			text = string(m.Content)
		}
		out = append(out, CloudMessage{
			MsgID:       id,
			CliMsgID:    string(m.CliMsgID),
			SenderUID:   string(m.UIDFrom),
			Content:     text,
			MsgType:     m.MsgType,
			Timestamp:   int64(m.TS),
			At:          int64(m.At),
			Cmd:         m.Cmd,
			St:          m.St,
			Status:      m.Status,
			SubType:     m.SubType,
			TTL:         m.TTL,
			RealMsgID:   string(m.RealMsgID),
			PropertyExt: string(m.PropertyExt),
		})
	}
	return out, hasMore, lastID, nil
}

func (c *Client) dispatchUploadedAttachment(ctx context.Context, threadID, threadType string, up UploadResult, ttl int64) (string, error) {
	cliID := newClientID()
	isGroup := threadType == threadTypeGroup
	if up.FileType == attachmentTypeImage {
		path := "/api/message/photo_original/send"
		params := map[string]any{
			"normalUrl":    up.FileURL,
			"hdUrl":        up.FileURL,
			paramWidth:     up.Width,
			paramHeight:    up.Height,
			paramTotalSize: up.FileSize,
			paramClientID:  cliID,
			paramTTL:       ttl,
			paramToID:      threadID,
		}
		if isGroup {
			path = "/api/group/photo_original/send"
			delete(params, paramToID)
			params[paramGroupID] = threadID
		}
		data, err := c.DoClassEncryptedPOST(ctx, svcFile, path, antiban.ClassWrite, threadID, params)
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

	path := "/api/message/asyncfile/msg"
	params := map[string]any{
		paramFileName:  up.FileName,
		"fileUrl":      up.FileURL,
		"fileId":       up.FileID,
		paramTotalSize: up.FileSize,
		paramClientID:  cliID,
		paramTTL:       ttl,
		paramToID:      threadID,
	}
	if isGroup {
		path = "/api/group/asyncfile/msg"
		delete(params, paramToID)
		params[paramGroupID] = threadID
	}
	data, err := c.DoClassEncryptedPOST(ctx, svcFile, path, antiban.ClassWrite, threadID, params)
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
