package zalo

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"

	"vazy/internal/zalo/api"
	"vazy/internal/zalo/wire"
)

const (
	// MsgTypeE2EE marks end-to-end encrypted Zalo messages whose ciphertext cannot be
	// decrypted without the phone's Signal session keys.
	MsgTypeE2EE = "e2ee"

	jsonNullLiteral = "null"
	wireKeyParams   = "params"

	msgTypeText        = "text"
	attKindImage       = "image"
	attKindPhoto       = "photo"
	attKindGIF         = "gif"
	attKindVideo       = "video"
	attKindAudio       = "audio"
	attKindVoice       = "voice"
	attKindFile        = "file"
	attKindSticker     = "sticker"
	attKindLink        = "link"
	attKindCall        = "call"
	attKindCard        = "card"
	attKindBankCard    = "bank_card"
	attKindLocation    = "location"
	attKindUnsupported = "unsupported"
	attKindGroupEvent  = "group_event"

	minSignalCiphertextBytes = 40
	minSignalBase64Chars     = 52
	maxE2EEInspectBytes      = 64 << 10
)

// IsAllowedZaloStickerURL reports whether rawURL is a safe HTTPS URL on an official Zalo CDN domain.
func IsAllowedZaloStickerURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return false
	}
	for _, allowed := range []string{"zadn.vn", "zdn.vn", "zaloapp.com", "zalo.me"} {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

func firstAllowedZaloStickerURL(candidates ...string) string {
	for _, c := range candidates {
		trimmed := strings.TrimSpace(c)
		if IsAllowedZaloStickerURL(trimmed) {
			return trimmed
		}
	}
	return ""
}

// IsEncryptedMsgType reports whether a stored or wire msg_type represents an E2EE message.
func IsEncryptedMsgType(msgType string) bool {
	low := strings.ToLower(strings.TrimSpace(msgType))
	if low == "" {
		return false
	}
	return low == MsgTypeE2EE ||
		low == "e2e" ||
		strings.HasSuffix(low, ".e2e") ||
		strings.HasSuffix(low, ".e2ee") ||
		strings.HasSuffix(low, "_e2e") ||
		strings.HasSuffix(low, "_e2ee") ||
		strings.Contains(low, "encrypted")
}

// ClientMessageType maps a Zalo wire or normalized msg_type string to the numeric
// qmsgType expected by Personal Zalo quote endpoints.
func ClientMessageType(msgType string) int {
	return api.ClientMessageType(msgType)
}

// IsEncryptedE2EEPayload detects Base64-encoded Signal Protocol v3 wire payloads
// emitted by Zalo for end-to-end encrypted 1-1 and group chats:
//   - Signal PreKeySignalMessage (Zalo 0x03 0x33 e.g. "AzMI...", legacy 0x01 0x33, or bare 0x33)
//   - Signal WhisperMessage / SignalMessage (Zalo 0x02 0x33 e.g. "AjM...", legacy 0x01 0x33, or bare 0x33)
//   - Signal SenderKeyMessage (Group E2EE, Zalo 0x04 0x33 or bare 0x33)
//   - Signal SenderKeyDistributionMessage (Group E2EE, Zalo 0x05 0x33 or bare 0x33)
//   - Structured Zalo JSON media/sticker envelopes (e.g. `{"id":"AzMI...","catId":"AzMI...","type":"AzMI...","extInfo":""}`)
//     whose known Zalo wire fields carry Signal v3 ciphertexts.
//
// Every candidate is structurally validated as complete Signal v3 protobuf framing to
// prevent false positives on arbitrary Base64 strings or human text.
func IsEncryptedE2EEPayload(raw string) bool {
	s := unwrapQuotedString(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "{") {
		return containsEncryptedE2EEObject([]byte(s), 0)
	}
	return isRawSignalE2EEPayload(s)
}

func isRawSignalE2EEPayload(raw string) bool {
	s := unwrapQuotedString(strings.TrimSpace(raw))
	if len(s) < minSignalBase64Chars {
		return false
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	decoded, err := decodeBase64Candidate(s)
	if err != nil || len(decoded) < minSignalCiphertextBytes {
		return false
	}
	switch decoded[0] {
	case 0x03:
		return isValidPreKeySignalMessage(decoded[1:])
	case 0x02:
		return isValidSignalMessage(decoded[1:])
	case 0x01:
		return isValidSignalMessage(decoded[1:]) || isValidPreKeySignalMessage(decoded[1:])
	case 0x04:
		return isValidSenderKeyMessage(decoded[1:])
	case 0x05:
		return isValidSenderKeyDistributionMessage(decoded[1:])
	case 0x33:
		return isValidSignalMessage(decoded) ||
			isValidPreKeySignalMessage(decoded) ||
			isValidSenderKeyMessage(decoded) ||
			isValidSenderKeyDistributionMessage(decoded)
	default:
		return false
	}
}

func isKnownZaloE2EEField(key string) bool {
	switch key {
	case "id", "stickerId", "catId", "cateId", "type", "extInfo",
		"href", "thumb", "title", "description", "text", wireKeyParams,
		"hd", "oriUrl", "rawUrl", "fileName", "uri", "stickerUrl",
		"stickerWebpUrl", "stickerSpriteUrl", "thumbUrl", "address":
		return true
	default:
		return false
	}
}

func containsEncryptedE2EEObject(raw []byte, depth int) bool {
	if depth > 2 {
		return false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || len(trimmed) > maxE2EEInspectBytes || trimmed[0] != '{' {
		return false
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(trimmed, &fields); err != nil || len(fields) == 0 {
		return false
	}
	for k, v := range fields {
		if !isKnownZaloE2EEField(k) {
			continue
		}
		vt := bytes.TrimSpace(v)
		if len(vt) == 0 || bytes.Equal(vt, []byte(jsonNullLiteral)) {
			continue
		}
		if vt[0] == '"' {
			var strVal string
			if err := json.Unmarshal(vt, &strVal); err != nil {
				continue
			}
			strVal = strings.TrimSpace(strVal)
			if strVal == "" {
				continue
			}
			if isRawSignalE2EEPayload(strVal) {
				return true
			}
			if k == wireKeyParams && strings.HasPrefix(strVal, "{") && containsEncryptedE2EEObject([]byte(strVal), depth+1) {
				return true
			}
			continue
		}
		if k == wireKeyParams && vt[0] == '{' && containsEncryptedE2EEObject(vt, depth+1) {
			return true
		}
	}
	return false
}

func decodeBase64Candidate(s string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}

const (
	signalVersion33       = 0x33
	signalCurve25519Tag   = 0x05
	signalCurve25519Len   = 33
	signalMACLen          = 8
	signalSenderKeySigLen = 64
	signalChainKeyLen     = 32
)

// isValidSignalMessage validates Signal v3 WhisperMessage:
// [0x33][protobuf {1: 33B Curve25519 ratchetKey, 2: varint counter, 3?: varint prevCounter, 4: bytes ciphertext}][8B MAC]
func isValidSignalMessage(buf []byte) bool {
	if len(buf) < 1+signalCurve25519Len+4+signalMACLen || buf[0] != signalVersion33 {
		return false
	}
	body := buf[1 : len(buf)-signalMACLen]
	var hasRatchetKey, hasCounter, hasCiphertext bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != signalCurve25519Len || v[0] != signalCurve25519Tag {
				return false
			}
			hasRatchetKey = true
			body = body[m:]
		case (num == 2 || num == 3) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			if num == 2 {
				hasCounter = true
			}
			body = body[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) == 0 {
				return false
			}
			hasCiphertext = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasRatchetKey && hasCounter && hasCiphertext
}

// isValidPreKeySignalMessage validates Signal v3 PreKeySignalMessage:
// [0x33][protobuf {1?: varint preKeyId, 2: 33B baseKey, 3: 33B identityKey, 4: bytes(SignalMessage), 5?: varint regId, 6?: varint signedPreKeyId}]
func isValidPreKeySignalMessage(buf []byte) bool {
	if len(buf) < 1+2*(signalCurve25519Len+2)+signalCurve25519Len || buf[0] != signalVersion33 {
		return false
	}
	body := buf[1:]
	var hasBaseKey, hasIdentityKey, hasInnerMsg bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case (num == 1 || num == 5 || num == 6) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			body = body[m:]
		case (num == 2 || num == 3) && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != signalCurve25519Len || v[0] != signalCurve25519Tag {
				return false
			}
			if num == 2 {
				hasBaseKey = true
			} else {
				hasIdentityKey = true
			}
			body = body[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || !isValidSignalMessage(v) {
				return false
			}
			hasInnerMsg = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasBaseKey && hasIdentityKey && hasInnerMsg
}

// isValidSenderKeyMessage validates Group E2EE Signal v3 SenderKeyMessage:
// [0x33][protobuf {1: varint id, 2: varint iteration, 3: bytes ciphertext}][64B signature]
func isValidSenderKeyMessage(buf []byte) bool {
	if len(buf) < 1+6+signalSenderKeySigLen || buf[0] != signalVersion33 {
		return false
	}
	body := buf[1 : len(buf)-signalSenderKeySigLen]
	var hasID, hasIter, hasCiphertext bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case (num == 1 || num == 2) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			if num == 1 {
				hasID = true
			} else {
				hasIter = true
			}
			body = body[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) == 0 {
				return false
			}
			hasCiphertext = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasID && hasIter && hasCiphertext
}

// isValidSenderKeyDistributionMessage validates Group E2EE Signal v3 SenderKeyDistributionMessage:
// [0x33][protobuf {1: varint id, 2: varint iteration, 3: 32B chainKey, 4: 33B Curve25519 signingKey}]
func isValidSenderKeyDistributionMessage(buf []byte) bool {
	if len(buf) < 1+signalChainKeyLen+signalCurve25519Len+6 || buf[0] != signalVersion33 {
		return false
	}
	body := buf[1:]
	var hasID, hasIter, hasChainKey, hasSigningKey bool
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			return false
		}
		body = body[n:]
		switch {
		case (num == 1 || num == 2) && typ == protowire.VarintType:
			_, m := protowire.ConsumeVarint(body)
			if m < 0 {
				return false
			}
			if num == 1 {
				hasID = true
			} else {
				hasIter = true
			}
			body = body[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != signalChainKeyLen {
				return false
			}
			hasChainKey = true
			body = body[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(body)
			if m < 0 || len(v) != signalCurve25519Len || v[0] != signalCurve25519Tag {
				return false
			}
			hasSigningKey = true
			body = body[m:]
		default:
			return false
		}
	}
	return hasID && hasIter && hasChainKey && hasSigningKey
}

// ControlKind identifies internal Zalo control packets delivered inside message streams
// (such as chat.delete, chat.undo, or inline chat.reaction) that mutate existing messages
// rather than representing renderable user chat bubbles.
type ControlKind string

const (
	ControlKindNone     ControlKind = ""
	ControlKindDelete   ControlKind = "delete"
	ControlKindUndo     ControlKind = "undo"
	ControlKindReaction ControlKind = "reaction"
)

// DeleteTarget identifies one message targeted by a Zalo chat.delete control packet.
type DeleteTarget struct {
	GlobalMsgID string
	CliMsgID    string
	UIDFrom     string
	UIDTo       string
	DestID      string
	ActionType  *int
	Type        int
}

// ReactionTarget identifies one message targeted by an inline Zalo chat.reaction control packet.
type ReactionTarget struct {
	GlobalMsgID string
	CliMsgID    string
}

// ControlMessage describes a parsed Zalo control packet extracted from msgType + content.
type ControlMessage struct {
	Kind          ControlKind
	DeleteTargets []DeleteTarget
	UndoMsgID     string
	UndoCliMsgID  string
	UndoRealMsgID string
	UndoUIDFrom   string
	UndoIDTo      string
	ReactTargets  []ReactionTarget
	ReactIcon     string
	ReactType     int
}

type flexInt64 int64

func (f *flexInt64) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		*f = 0
	case '0':
		if v, iErr := tok.Int(); iErr == nil {
			*f = flexInt64(v)
			return nil
		}
		if fv, fErr := tok.Float(); fErr == nil {
			*f = flexInt64(fv)
			return nil
		}
		return fmt.Errorf("parse flexInt64 token %q", tok.String())
	case '"':
		s := strings.TrimSpace(tok.String())
		if s == "" {
			*f = 0
			return nil
		}
		if v, iErr := strconv.ParseInt(s, 10, 64); iErr == nil {
			*f = flexInt64(v)
			return nil
		}
		if fv, fErr := strconv.ParseFloat(s, 64); fErr == nil {
			*f = flexInt64(fv)
			return nil
		}
		*f = 0
	default:
		*f = 0
	}
	return nil
}

func normalizeControlID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" {
		return ""
	}
	return s
}

// ParseControlMessage detects internal Zalo control payloads (chat.delete arrays/objects,
// chat.undo / deleteMsg objects, and inline chat.reaction objects) across live WS, old_messages,
// getCloudMessage, Sync v2, and legacy persisted rows.
// Arbitrary human-typed JSON (such as `[{"id":1,"name":"foo"}]` or `{"status":502}`) returns false.
func ParseControlMessage(msgType string, raw []byte) (ControlMessage, bool) {
	mt := strings.ToLower(strings.TrimSpace(msgType))
	unwrapped := unwrapQuotedString(strings.TrimSpace(string(raw)))

	// 1. chat.delete / chat.del or JSON array/object carrying clientDelMsgId / globalDelMsgId.
	isExplicitDelete := mt == "chat.delete" || mt == "chat.del"
	if ctrl, matched := parseDeleteControl(isExplicitDelete, unwrapped); matched {
		return ctrl, true
	}

	// 2. chat.undo or JSON object carrying non-null deleteMsg.
	isExplicitUndo := mt == "chat.undo"
	if ctrl, matched := parseUndoControl(isExplicitUndo, unwrapped); matched {
		return ctrl, true
	}

	// 3. chat.reaction or JSON object carrying rMsg[] + rIcon/rType.
	isExplicitReact := mt == "chat.reaction"
	if ctrl, matched := parseReactionControl(isExplicitReact, unwrapped); matched {
		return ctrl, true
	}

	return ControlMessage{}, false
}

// IsControlMessage reports whether a msg_type + content string represents a non-displayable
// Zalo control packet (chat.delete, chat.undo, chat.reaction).
func IsControlMessage(msgType, raw string) bool {
	_, ok := ParseControlMessage(msgType, []byte(raw))
	return ok
}

type rawDeleteControlItem struct {
	GlobalDelMsgID *wire.FlexibleString `json:"globalDelMsgId"`
	ClientDelMsgID *wire.FlexibleString `json:"clientDelMsgId"`
	UIDFrom        wire.FlexibleString  `json:"uidFrom"`
	UIDTo          wire.FlexibleString  `json:"uidTo"`
	DestID         wire.FlexibleString  `json:"destId"`
	ActionType     *int                 `json:"actionType"`
	Type           flexInt64            `json:"type"`
}

func (r rawDeleteControlItem) hasDeleteKey() bool {
	return r.GlobalDelMsgID != nil || r.ClientDelMsgID != nil
}

func (r rawDeleteControlItem) toTarget() (DeleteTarget, bool) {
	var globalID, cliID string
	if r.GlobalDelMsgID != nil {
		globalID = normalizeControlID(string(*r.GlobalDelMsgID))
	}
	if r.ClientDelMsgID != nil {
		cliID = normalizeControlID(string(*r.ClientDelMsgID))
	}
	if globalID == "" && cliID == "" {
		return DeleteTarget{}, false
	}
	return DeleteTarget{
		GlobalMsgID: globalID,
		CliMsgID:    cliID,
		UIDFrom:     normalizeControlID(string(r.UIDFrom)),
		UIDTo:       normalizeControlID(string(r.UIDTo)),
		DestID:      normalizeControlID(string(r.DestID)),
		ActionType:  r.ActionType,
		Type:        int(r.Type),
	}, true
}

func parseDeleteControl(isExplicit bool, unwrapped string) (ControlMessage, bool) {
	if unwrapped == "" {
		if isExplicit {
			return ControlMessage{Kind: ControlKindDelete}, true
		}
		return ControlMessage{}, false
	}
	switch unwrapped[0] {
	case '[':
		var items []rawDeleteControlItem
		if err := json.Unmarshal([]byte(unwrapped), &items); err != nil || len(items) == 0 {
			if isExplicit {
				return ControlMessage{Kind: ControlKindDelete}, true
			}
			return ControlMessage{}, false
		}
		allHaveKey := true
		targets := make([]DeleteTarget, 0, len(items))
		for _, it := range items {
			if !it.hasDeleteKey() {
				allHaveKey = false
				continue
			}
			if t, ok := it.toTarget(); ok {
				targets = append(targets, t)
			}
		}
		if isExplicit || allHaveKey {
			return ControlMessage{
				Kind:          ControlKindDelete,
				DeleteTargets: targets,
			}, true
		}
		return ControlMessage{}, false
	case '{':
		var item rawDeleteControlItem
		if err := json.Unmarshal([]byte(unwrapped), &item); err != nil {
			if isExplicit {
				return ControlMessage{Kind: ControlKindDelete}, true
			}
			return ControlMessage{}, false
		}
		if !isExplicit && !item.hasDeleteKey() {
			return ControlMessage{}, false
		}
		var targets []DeleteTarget
		if t, ok := item.toTarget(); ok {
			targets = append(targets, t)
		}
		return ControlMessage{
			Kind:          ControlKindDelete,
			DeleteTargets: targets,
		}, true
	default:
		if isExplicit {
			return ControlMessage{Kind: ControlKindDelete}, true
		}
		return ControlMessage{}, false
	}
}

func parseUndoControl(isExplicit bool, unwrapped string) (ControlMessage, bool) {
	if unwrapped == "" || unwrapped[0] != '{' {
		if isExplicit {
			return ControlMessage{Kind: ControlKindUndo}, true
		}
		return ControlMessage{}, false
	}
	parsed, ok := wire.ParseUndoPayload([]byte(unwrapped))
	if !ok {
		if isExplicit {
			return ControlMessage{Kind: ControlKindUndo}, true
		}
		return ControlMessage{}, false
	}
	if !parsed.HasDeleteMsg && !isExplicit {
		// Preserve compatibility for Zalo control envelopes where deleteMsg is 0 alongside explicit target IDs.
		var rawProbe struct {
			DeleteMsg jsontext.Value `json:"deleteMsg"`
		}
		if json.Unmarshal([]byte(unwrapped), &rawProbe) != nil ||
			!bytes.Equal(bytes.TrimSpace(rawProbe.DeleteMsg), []byte("0")) ||
			(parsed.GlobalMsgID == "" && parsed.CliMsgID == "") {
			return ControlMessage{}, false
		}
	}
	return ControlMessage{
		Kind:          ControlKindUndo,
		UndoMsgID:     parsed.GlobalMsgID,
		UndoCliMsgID:  parsed.CliMsgID,
		UndoRealMsgID: parsed.RealMsgID,
		UndoUIDFrom:   parsed.UIDFrom,
		UndoIDTo:      parsed.IDTo,
	}, true
}

func parseReactionControl(isExplicit bool, unwrapped string) (ControlMessage, bool) {
	if unwrapped == "" || unwrapped[0] != '{' {
		if isExplicit {
			return ControlMessage{Kind: ControlKindReaction}, true
		}
		return ControlMessage{}, false
	}
	var probe struct {
		RMsg []struct {
			GMsgID wire.FlexibleString `json:"gMsgID"`
			CMsgID wire.FlexibleString `json:"cMsgID"`
		} `json:"rMsg"`
		RIcon string `json:"rIcon"`
		RType *int   `json:"rType"`
	}
	if err := json.Unmarshal([]byte(unwrapped), &probe); err != nil {
		if isExplicit {
			return ControlMessage{Kind: ControlKindReaction}, true
		}
		return ControlMessage{}, false
	}
	hasReactShape := len(probe.RMsg) > 0 && (probe.RIcon != "" || probe.RType != nil)
	if !hasReactShape && !isExplicit {
		return ControlMessage{}, false
	}
	rType := 0
	if probe.RType != nil {
		rType = *probe.RType
	}
	targets := make([]ReactionTarget, 0, len(probe.RMsg))
	for _, rm := range probe.RMsg {
		gID := normalizeControlID(string(rm.GMsgID))
		cID := normalizeControlID(string(rm.CMsgID))
		if gID == "" && cID == "" {
			continue
		}
		targets = append(targets, ReactionTarget{GlobalMsgID: gID, CliMsgID: cID})
	}
	return ControlMessage{
		Kind:         ControlKindReaction,
		ReactTargets: targets,
		ReactIcon:    probe.RIcon,
		ReactType:    rType,
	}, true
}

// SanitizeQuoteText cleans a quoted message excerpt, stripping E2EE Signal ciphertext,
// internal Zalo control payloads, or raw Zalo media JSON envelopes so replies never display raw wire payloads.
func SanitizeQuoteText(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if IsEncryptedE2EEPayload(trimmed) {
		return "", true
	}
	if _, isCtrl := ParseControlMessage("", []byte(trimmed)); isCtrl {
		return "", false
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "\"{") ||
		strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "\"[") {
		cleanText, atts, enc := ParseWireContentFull("", []byte(trimmed))
		if enc {
			return "", true
		}
		if len(atts) > 0 || cleanText != trimmed {
			return FormatContentPreview(cleanText, atts), false
		}
	}
	return raw, false
}

func unwrapQuotedString(s string) string {
	unwrapped := s
	for range 2 {
		if !strings.HasPrefix(unwrapped, "\"") {
			break
		}
		var out string
		if err := json.Unmarshal([]byte(unwrapped), &out); err != nil {
			break
		}
		unwrapped = strings.TrimSpace(out)
	}
	return unwrapped
}

// ParseWireContent extracts human-readable text and structured media/link attachments
// from a Zalo message content payload (whether plain text, a JSON object, or a JSON-encoded string).
// Arbitrary non-Zalo JSON typed by a human user is preserved verbatim as text.
func ParseWireContent(msgType string, raw []byte) (string, []AttachmentMeta) {
	text, atts, _ := ParseWireContentFull(msgType, raw)
	return text, atts
}

// WireDebugSummary captures zero-PII structural metadata about an incoming Zalo wire payload
// for runtime debug diagnostics. Field names intentionally avoid sensitive substrings.
type WireDebugSummary struct {
	MsgType        string   `json:"msg_type"`
	IsJSON         bool     `json:"is_json"`
	TopFields      []string `json:"top_fields,omitempty"`
	ParamsFields   []string `json:"params_fields,omitempty"`
	HasWebP        bool     `json:"has_webp"`
	PStickerType   int64    `json:"p_sticker_type,omitempty"`
	Action         string   `json:"action,omitempty"`
	URLHost        string   `json:"url_host,omitempty"`
	URLExt         string   `json:"url_ext,omitempty"`
	ParsedAttKinds []string `json:"parsed_att_kinds,omitempty"`
	ParsedAttCount int      `json:"parsed_att_count"`
	IsEncrypted    bool     `json:"is_encrypted"`
}

// InspectWireStructure extracts structural metadata (sorted field names, action, sticker
// flags, and sanitized URL host/extension) without exposing message text, credentials, or
// query strings.
func InspectWireStructure(msgType string, raw []byte) WireDebugSummary {
	summary := WireDebugSummary{
		MsgType: strings.TrimSpace(msgType),
	}
	_, atts, isEnc := ParseWireContentFull(msgType, raw)
	summary.IsEncrypted = isEnc
	summary.ParsedAttCount = len(atts)
	if len(atts) > 0 {
		kinds := make([]string, len(atts))
		for i, a := range atts {
			kinds[i] = a.Type
		}
		summary.ParsedAttKinds = kinds
	}
	if isEnc {
		return summary
	}

	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return summary
	}
	unwrapped := unwrapQuotedString(trimmed)
	if !strings.HasPrefix(unwrapped, "{") {
		return summary
	}

	var topMap map[string]jsontext.Value
	if err := json.Unmarshal([]byte(unwrapped), &topMap); err != nil {
		return summary
	}
	summary.IsJSON = true
	if len(topMap) > 0 {
		fields := make([]string, 0, len(topMap))
		for k := range topMap {
			fields = append(fields, k)
		}
		slices.Sort(fields)
		summary.TopFields = fields
	}

	if rawAction, ok := topMap["action"]; ok {
		var actionStr string
		if json.Unmarshal(rawAction, &actionStr) == nil {
			summary.Action = strings.TrimSpace(actionStr)
		}
	}

	var paramsMap map[string]jsontext.Value
	if rawParams, ok := topMap[wireKeyParams]; ok {
		paramsStr := unwrapJSONString(rawParams)
		if strings.HasPrefix(paramsStr, "{") && json.Unmarshal([]byte(paramsStr), &paramsMap) == nil && len(paramsMap) > 0 {
			fields := make([]string, 0, len(paramsMap))
			for k := range paramsMap {
				fields = append(fields, k)
			}
			slices.Sort(fields)
			summary.ParamsFields = fields
		}
	}

	var webpURL string
	for _, rawWebp := range []jsontext.Value{paramsMap["webp"], topMap["webp"]} {
		webpStr := unwrapJSONString(rawWebp)
		if webpStr == "" || webpStr == jsonNullLiteral {
			continue
		}
		summary.HasWebP = true
		if wm, ok := parseWireWebpMeta(rawWebp); ok && webpURL == "" {
			webpURL = strings.TrimSpace(wm.URL)
		}
	}

	var objPType, extraPType flexInt64
	if rawVal, ok := topMap["pStickerType"]; ok {
		_ = json.Unmarshal(rawVal, &objPType)
	}
	if rawVal, ok := paramsMap["pStickerType"]; ok {
		_ = json.Unmarshal(rawVal, &extraPType)
	}
	summary.PStickerType = resolvePStickerType(objPType, topMap["jcp"], extraPType, paramsMap["jcp"])

	var href string
	if rawHref, ok := topMap["href"]; ok {
		var s string
		if json.Unmarshal(rawHref, &s) == nil {
			href = strings.TrimSpace(s)
		}
	}
	if urlCand := firstNonEmptyString(webpURL, href); urlCand != "" {
		if u, err := url.Parse(urlCand); err == nil {
			summary.URLHost = strings.ToLower(strings.TrimSpace(u.Hostname()))
			summary.URLExt = strings.ToLower(path.Ext(u.Path))
		}
	}

	return summary
}

// ParseWireContentFull parses a Zalo wire content payload and also reports whether the payload
// is an undecryptable Signal E2EE message (in which case text is cleared and isEncrypted is true).
func ParseWireContentFull(msgType string, raw []byte) (string, []AttachmentMeta, bool) {
	if IsEncryptedMsgType(msgType) {
		return "", nil, true
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return "", nil, false
	}

	// Unwrap up to two layers of JSON string quoting (Zalo sometimes double-encodes media payloads).
	unwrapped := unwrapQuotedString(trimmed)
	if unwrapped == "" {
		return "", nil, false
	}
	if IsEncryptedE2EEPayload(unwrapped) {
		return "", nil, true
	}
	if _, isCtrl := ParseControlMessage(msgType, []byte(unwrapped)); isCtrl {
		return "", nil, false
	}
	if !strings.HasPrefix(unwrapped, "{") {
		if IsCallMsgType(msgType) || IsCallPlaceholderText(unwrapped) {
			return "", []AttachmentMeta{SynthesizeCallAttachment(msgType, "")}, false
		}
		if isUnsupportedWebContentMsgType(msgType) {
			return "", []AttachmentMeta{{Type: attKindUnsupported}}, false
		}
		return unwrapped, nil, false
	}

	if callAtt, isCall := parseWireCallEnvelope(msgType, unwrapped); isCall {
		return "", []AttachmentMeta{callAtt}, false
	}

	var obj struct {
		Title            string              `json:"title"`
		Description      string              `json:"description"`
		Text             string              `json:"text"`
		Href             string              `json:"href"`
		Thumb            string              `json:"thumb"`
		Avatar           string              `json:"avatar"`
		AvatarURL        string              `json:"avatarUrl"`
		Action           string              `json:"action"`
		Type             jsontext.Value      `json:"type"`
		Params           jsontext.Value      `json:"params"`
		ChildNumber      *flexInt64          `json:"childnumber"`
		FileSize         flexInt64           `json:"fileSize"`
		Width            flexInt64           `json:"width"`
		Height           flexInt64           `json:"height"`
		Duration         flexInt64           `json:"duration"`
		CatID            flexInt64           `json:"catId"`
		CateID           flexInt64           `json:"cateId"`
		StickerID        flexInt64           `json:"id"`
		StickerIDAlt     flexInt64           `json:"stickerId"`
		UID              wire.FlexibleString `json:"uid"`
		UserID           wire.FlexibleString `json:"userId"`
		ContactUID       wire.FlexibleString `json:"contactUid"`
		DisplayName      string              `json:"displayName"`
		DName            string              `json:"dName"`
		ZaloName         string              `json:"zaloName"`
		Phone            string              `json:"phone"`
		PhoneNumber      string              `json:"phoneNumber"`
		QRCodeURL        string              `json:"qrCodeUrl"`
		QRURL            string              `json:"qrUrl"`
		IsBusiness       jsontext.Value      `json:"isBusiness"`
		IsBiz            jsontext.Value      `json:"isBiz"`
		BinBank          string              `json:"binBank"`
		BankBin          string              `json:"bankBin"`
		NumAccBank       string              `json:"numAccBank"`
		BankNumber       string              `json:"bankNumber"`
		NameAcc          string              `json:"nameAcc"`
		NameAccBank      string              `json:"nameAccBank"`
		HolderName       string              `json:"holderName"`
		BankName         string              `json:"bankName"`
		Amount           jsontext.Value      `json:"amount"`
		Note             string              `json:"note"`
		Latitude         jsontext.Value      `json:"latitude"`
		Lat              jsontext.Value      `json:"lat"`
		Longitude        jsontext.Value      `json:"longitude"`
		Lon              jsontext.Value      `json:"lon"`
		Lng              jsontext.Value      `json:"lng"`
		Address          string              `json:"address"`
		Name             string              `json:"name"`
		StickerURL       string              `json:"stickerUrl"`
		StickerWebpURL   string              `json:"stickerWebpUrl"`
		StickerSpriteURL string              `json:"stickerSpriteUrl"`
		ThumbURL         string              `json:"thumbUrl"`
		URI              string              `json:"uri"`
		Webp             jsontext.Value      `json:"webp"`
		Jcp              jsontext.Value      `json:"jcp"`
		PStickerType     flexInt64           `json:"pStickerType"`
	}
	if err := json.Unmarshal([]byte(unwrapped), &obj); err != nil {
		return unwrapped, nil, false
	}

	var extra struct {
		FileSize     flexInt64           `json:"fileSize"`
		Width        flexInt64           `json:"width"`
		Height       flexInt64           `json:"height"`
		Duration     flexInt64           `json:"duration"`
		HD           string              `json:"hd"`
		OriURL       string              `json:"oriUrl"`
		RawURL       string              `json:"rawUrl"`
		FileName     string              `json:"fileName"`
		Address      string              `json:"address"`
		Name         string              `json:"name"`
		Title        string              `json:"title"`
		UID          wire.FlexibleString `json:"uid"`
		UserID       wire.FlexibleString `json:"userId"`
		ContactUID   wire.FlexibleString `json:"contactUid"`
		ID           wire.FlexibleString `json:"id"`
		DisplayName  string              `json:"displayName"`
		DName        string              `json:"dName"`
		ZaloName     string              `json:"zaloName"`
		Phone        string              `json:"phone"`
		PhoneNumber  string              `json:"phoneNumber"`
		QRCodeURL    string              `json:"qrCodeUrl"`
		QRURL        string              `json:"qrUrl"`
		Avatar       string              `json:"avatar"`
		AvatarURL    string              `json:"avatarUrl"`
		Thumb        string              `json:"thumb"`
		IsBusiness   jsontext.Value      `json:"isBusiness"`
		IsBiz        jsontext.Value      `json:"isBiz"`
		BinBank      string              `json:"binBank"`
		BankBin      string              `json:"bankBin"`
		NumAccBank   string              `json:"numAccBank"`
		BankNumber   string              `json:"bankNumber"`
		NameAcc      string              `json:"nameAcc"`
		NameAccBank  string              `json:"nameAccBank"`
		HolderName   string              `json:"holderName"`
		BankName     string              `json:"bankName"`
		Amount       jsontext.Value      `json:"amount"`
		Note         string              `json:"note"`
		Content      string              `json:"content"`
		Latitude     jsontext.Value      `json:"latitude"`
		Lat          jsontext.Value      `json:"lat"`
		Longitude    jsontext.Value      `json:"longitude"`
		Lon          jsontext.Value      `json:"lon"`
		Lng          jsontext.Value      `json:"lng"`
		Webp         jsontext.Value      `json:"webp"`
		Jcp          jsontext.Value      `json:"jcp"`
		PStickerType flexInt64           `json:"pStickerType"`
		Action       string              `json:"action"`
	}
	paramsStr := unwrapJSONString(obj.Params)
	if strings.HasPrefix(paramsStr, "{") {
		if json.Unmarshal([]byte(paramsStr), &extra) == nil {
			if obj.FileSize == 0 {
				obj.FileSize = extra.FileSize
			}
			if obj.Width == 0 {
				obj.Width = extra.Width
			}
			if obj.Height == 0 {
				obj.Height = extra.Height
			}
			if obj.Duration == 0 {
				obj.Duration = extra.Duration
			}
		}
	}

	if bankAtt, isBank := parseWireBankCard(obj.Action, obj.Title, obj.Description, obj.Text, paramsStr,
		firstNonEmptyString(obj.BinBank, obj.BankBin, extra.BinBank, extra.BankBin),
		firstNonEmptyString(obj.BankName, extra.BankName),
		firstNonEmptyString(obj.NumAccBank, obj.BankNumber, extra.NumAccBank, extra.BankNumber),
		firstNonEmptyString(obj.NameAcc, obj.NameAccBank, obj.HolderName, extra.NameAcc, extra.NameAccBank, extra.HolderName),
		firstNonEmptyString(jsonScalarString(obj.Amount), jsonScalarString(extra.Amount)),
		firstNonEmptyString(obj.Note, extra.Note, extra.Content),
	); isBank {
		return "", []AttachmentMeta{bankAtt}, false
	}

	var fallbackCardID string
	if obj.StickerID > 0 {
		fallbackCardID = strconv.FormatInt(int64(obj.StickerID), 10)
	}
	if cardAtt, isCard := parseWireContactCard(
		msgType, obj.Action, obj.Href, obj.Description, paramsStr,
		firstNonEmptyString(string(extra.ContactUID), string(extra.UserID), string(extra.UID), string(extra.ID), string(obj.ContactUID), string(obj.UserID), string(obj.UID)),
		fallbackCardID,
		firstNonEmptyString(obj.Title, obj.DisplayName, obj.DName, obj.ZaloName, extra.DisplayName, extra.DName, extra.ZaloName),
		firstNonEmptyString(extra.Phone, extra.PhoneNumber, obj.Phone, obj.PhoneNumber),
		firstNonEmptyString(extra.QRCodeURL, extra.QRURL, obj.QRCodeURL, obj.QRURL),
		firstNonEmptyString(obj.Thumb, obj.Avatar, obj.AvatarURL, extra.Thumb, extra.Avatar, extra.AvatarURL),
		parseFlexibleBoolVal(obj.IsBusiness) || parseFlexibleBoolVal(obj.IsBiz) || parseFlexibleBoolVal(extra.IsBusiness) || parseFlexibleBoolVal(extra.IsBiz),
	); isCard {
		return "", []AttachmentMeta{cardAtt}, false
	}

	if locAtt, isLoc := parseWireLocation(
		msgType, obj.Href,
		firstNonEmptyString(obj.Title, obj.Name, extra.Title, extra.Name),
		firstNonEmptyString(obj.Address, obj.Description, extra.Address),
		firstNonEmptyFloat(obj.Latitude, obj.Lat, extra.Latitude, extra.Lat),
		firstNonEmptyFloat(obj.Longitude, obj.Lon, obj.Lng, extra.Longitude, extra.Lon, extra.Lng),
	); isLoc {
		return "", []AttachmentMeta{locAtt}, false
	}

	if isUnsupportedWebContentMsgType(msgType) {
		safeTitle := sanitizeUnsupportedTitle(firstNonEmptyString(obj.Title, extra.Title, obj.Description), msgType)
		payload := map[string]any{}
		if safeTitle != "" {
			payload["title"] = safeTitle
		}
		return "", []AttachmentMeta{{
			Type:     attKindUnsupported,
			FileName: safeTitle,
			Payload:  payload,
		}}, false
	}

	if customStickerAtt, isCustomSticker := parseWireCustomPhotoSticker(
		msgType,
		firstNonEmptyString(obj.Action, extra.Action),
		obj.Title,
		obj.Description,
		firstNonEmptyString(obj.Href, extra.HD, extra.OriURL, extra.RawURL),
		firstNonEmptyString(obj.Thumb, extra.Thumb, obj.ThumbURL),
		obj.Webp, obj.Jcp, obj.PStickerType,
		extra.Webp, extra.Jcp, extra.PStickerType,
		obj.Width, obj.Height,
	); isCustomSticker {
		return "", []AttachmentMeta{customStickerAtt}, false
	}

	mediaURL := firstNonEmptyString(obj.Href, extra.HD, extra.OriURL, extra.RawURL, obj.Thumb)
	thumbURL := firstNonEmptyString(obj.Thumb, obj.Href)
	title := strings.TrimSpace(obj.Title)
	desc := strings.TrimSpace(obj.Description)
	plainText := strings.TrimSpace(obj.Text)

	if mediaURL != "" || thumbURL != "" {
		attKind := inferWireAttachmentType(msgType, obj.Action, mediaURL, thumbURL, title, desc)
		fileName := firstNonEmptyString(extra.FileName, title)
		att := AttachmentMeta{
			Type:     attKind,
			URL:      mediaURL,
			ThumbURL: thumbURL,
			FileName: fileName,
			FileSize: int64(obj.FileSize),
			Width:    int(obj.Width),
			Height:   int(obj.Height),
			Duration: int(obj.Duration),
		}
		text := title
		switch attKind {
		case attKindFile:
			text = ""
		case attKindLink:
			text = firstNonEmptyString(title, desc, plainText)
		}
		return text, []AttachmentMeta{att}, false
	}

	stickerID := obj.StickerID
	if stickerID == 0 {
		stickerID = obj.StickerIDAlt
	}
	catID := obj.CatID
	if catID == 0 {
		catID = obj.CateID
	}
	isStickerMsg := strings.EqualFold(strings.TrimSpace(msgType), "chat.sticker") || strings.EqualFold(strings.TrimSpace(msgType), attKindSticker)
	if stickerID > 0 && (catID > 0 || isStickerMsg) {
		stickerURL := firstAllowedZaloStickerURL(
			obj.StickerWebpURL,
			obj.StickerURL,
			obj.URI,
			obj.ThumbURL,
			obj.StickerSpriteURL,
		)
		if stickerURL == "" {
			stickerURL = api.StickerWebpURL(int(stickerID))
		}
		thumb := firstAllowedZaloStickerURL(obj.ThumbURL, obj.StickerSpriteURL)
		if thumb == "" {
			thumb = stickerURL
		}
		w := int(obj.Width)
		if w <= 0 {
			w = 130
		}
		h := int(obj.Height)
		if h <= 0 {
			h = 130
		}
		return "", []AttachmentMeta{{
			Type:       attKindSticker,
			URL:        stickerURL,
			ThumbURL:   thumb,
			Width:      w,
			Height:     h,
			StickerID:  int(stickerID),
			StickerCat: int(catID),
		}}, false
	}

	if title != "" || plainText != "" || desc != "" || strings.TrimSpace(extra.Address) != "" {
		candidate := firstNonEmptyString(title, plainText, desc, extra.Address)
		if IsEncryptedE2EEPayload(candidate) {
			return "", nil, true
		}
		return candidate, nil, false
	}

	// Recognize empty Zalo wire envelopes (containing Zalo-specific keys like childnumber/params/action)
	// without mangling arbitrary non-Zalo JSON that a user explicitly typed in chat.
	if obj.ChildNumber != nil || len(obj.Params) > 0 || obj.Action != "" || len(obj.Type) > 0 {
		return "", nil, false
	}

	return unwrapped, nil, false
}

// FormatContentPreview produces a concise single-line preview suitable for conversation list items.
func FormatContentPreview(text string, atts []AttachmentMeta) string {
	trimmed := strings.TrimSpace(text)
	if trimmed != "" {
		return trimmed
	}
	if len(atts) == 0 {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(atts[0].Type)) {
	case attKindImage, attKindPhoto:
		return "[Photo]"
	case attKindGIF:
		return "[GIF]"
	case attKindVideo:
		return "[Video]"
	case attKindAudio, attKindVoice:
		return "[Voice]"
	case attKindSticker:
		return "[Sticker]"
	case attKindLink:
		return firstNonEmptyString(atts[0].FileName, atts[0].URL, "[Link]")
	case attKindCall:
		return "[Call]"
	case attKindCard:
		name := firstNonEmptyString(atts[0].FileName, payloadStr(atts[0].Payload, "display_name"))
		if name != "" {
			return "[Contact Card] " + name
		}
		return "[Contact Card]"
	case attKindBankCard:
		bankName := firstNonEmptyString(payloadStr(atts[0].Payload, "bank_name"), atts[0].FileName)
		num := payloadStr(atts[0].Payload, "bank_number")
		switch {
		case bankName != "" && num != "":
			return "[Bank Card] " + bankName + " " + num
		case bankName != "":
			return "[Bank Card] " + bankName
		case num != "":
			return "[Bank Card] " + num
		default:
			return "[Bank Card]"
		}
	case attKindLocation:
		locTitle := firstNonEmptyString(atts[0].FileName, payloadStr(atts[0].Payload, "title"), payloadStr(atts[0].Payload, "address"))
		if locTitle != "" {
			return "[Location] " + locTitle
		}
		return "[Location]"
	case attKindUnsupported:
		return "[Open in Zalo]"
	case attKindGroupEvent:
		return "[Group update]"
	case attKindFile:
		if atts[0].FileName != "" {
			return "[File] " + atts[0].FileName
		}
		return "[File]"
	default:
		return "[Attachment]"
	}
}

var (
	bankBinHTMLRe      = regexp.MustCompile(`(?is)<[^>]+(?:id|class)=["'][^"']*bank_bin[^"']*["'][^>]*>(.*?)</[^>]+>`)
	bankInfoHTMLRe     = regexp.MustCompile(`(?is)<[^>]+(?:id|class)=["'][^"']*bank_info[^"']*["'][^>]*>(.*?)</[^>]+>`)
	bankNumberHTMLRe   = regexp.MustCompile(`(?is)<[^>]+(?:id|class)=["'][^"']*number_text[^"']*["'][^>]*>(.*?)</[^>]+>`)
	bankHolderHTMLRe   = regexp.MustCompile(`(?is)<[^>]+(?:id|class)=["'][^"']*(?:holder|acc_name|name_acc|account_name|owner|user_name)[^"']*["'][^>]*>(.*?)</[^>]+>`)
	htmlScriptBlockRe  = regexp.MustCompile(`(?is)<\s*script\b[^>]*>.*?<\s*/\s*script\s*>`)
	htmlStyleBlockRe   = regexp.MustCompile(`(?is)<\s*style\b[^>]*>.*?<\s*/\s*style\s*>`)
	htmlUnclosedExecRe = regexp.MustCompile(`(?is)<\s*(?:script|style)\b[^>]*>.*$`)
	htmlTagStripRe     = regexp.MustCompile(`<[^>]*>`)
	htmlExecTagStripRe = regexp.MustCompile(`<[/!]?[a-zA-Z][^>]*>`)
	digitsOnlyUIDRe    = regexp.MustCompile(`^\d{6,24}$`)
)

func stripScriptStyleBlocks(raw string) string {
	s := htmlScriptBlockRe.ReplaceAllString(raw, " ")
	s = htmlStyleBlockRe.ReplaceAllString(s, " ")
	return s
}

func cleanHTMLFragment(raw string) string {
	stripped := stripScriptStyleBlocks(raw)
	stripped = htmlUnclosedExecRe.ReplaceAllString(stripped, " ")
	stripped = htmlTagStripRe.ReplaceAllString(stripped, " ")
	unescaped := html.UnescapeString(stripped)
	unescaped = stripScriptStyleBlocks(unescaped)
	unescaped = htmlUnclosedExecRe.ReplaceAllString(unescaped, " ")
	unescaped = htmlExecTagStripRe.ReplaceAllString(unescaped, " ")
	return strings.TrimSpace(strings.Join(strings.Fields(unescaped), " "))
}

func extractHTMLMatch(re *regexp.Regexp, src string) string {
	m := re.FindStringSubmatch(src)
	if len(m) < 2 {
		return ""
	}
	return cleanHTMLFragment(m[1])
}

func parseWireBankCard(action, title, desc, text, paramsStr, bin, bankName, num, holder, amount, note string) (AttachmentMeta, bool) {
	isBankAction := strings.EqualFold(strings.TrimSpace(action), "zinstant.bankcard")
	hasStructured := bin != "" || num != "" || holder != ""
	if !isBankAction && !hasStructured {
		return AttachmentMeta{}, false
	}
	if isBankAction {
		for _, cand := range []string{title, desc, text, paramsStr} {
			if cand == "" {
				continue
			}
			sanitizedCand := stripScriptStyleBlocks(cand)
			if bin == "" {
				bin = extractHTMLMatch(bankBinHTMLRe, sanitizedCand)
			}
			if bankName == "" {
				bankName = extractHTMLMatch(bankInfoHTMLRe, sanitizedCand)
			}
			if num == "" {
				num = extractHTMLMatch(bankNumberHTMLRe, sanitizedCand)
			}
			if holder == "" {
				holder = extractHTMLMatch(bankHolderHTMLRe, sanitizedCand)
			}
		}
	}
	if bankName == "" && bin != "" {
		if info, ok := api.VietnamBankBINs[strings.TrimSpace(bin)]; ok {
			bankName = firstNonEmptyString(info.ShortName, info.Name)
		}
	}
	payload := map[string]any{
		"bank_bin":    strings.TrimSpace(bin),
		"bank_name":   strings.TrimSpace(bankName),
		"bank_number": strings.TrimSpace(num),
		"holder_name": strings.TrimSpace(holder),
	}
	if strings.TrimSpace(amount) != "" {
		payload["amount"] = strings.TrimSpace(amount)
	}
	if strings.TrimSpace(note) != "" {
		payload["note"] = strings.TrimSpace(note)
	}
	return AttachmentMeta{
		Type:     attKindBankCard,
		FileName: strings.TrimSpace(bankName),
		Payload:  payload,
	}, true
}

func parseWireContactCard(
	msgType, action, href, desc, paramsStr string,
	uid, fallbackObjID, displayName, phone, qrURL, avatar string,
	isBiz bool,
) (AttachmentMeta, bool) {
	lowAction := strings.ToLower(strings.TrimSpace(action))
	lowType := strings.ToLower(strings.TrimSpace(msgType))

	isCardAction := false
	switch lowAction {
	case "recommened.user", "recommend.user", "recommended.user",
		"recommender.user", "recommender.userinfo", "recommender.biz",
		"recommender.user.qr", "recommender.phone", "show.profile":
		isCardAction = true
	}

	isCardMsgType := false
	switch lowType {
	case "chat.contact", "chat.vcard", "chat.card", "share.contact", "chat.ecard":
		isCardMsgType = true
	}

	if uid == "" && desc != "" {
		trimmedDesc := strings.TrimSpace(desc)
		if strings.HasPrefix(trimmedDesc, "{") {
			var d struct {
				UID        wire.FlexibleString `json:"uid"`
				UserID     wire.FlexibleString `json:"userId"`
				ContactUID wire.FlexibleString `json:"contactUid"`
				ID         wire.FlexibleString `json:"id"`
			}
			if json.Unmarshal([]byte(trimmedDesc), &d) == nil {
				uid = firstNonEmptyString(string(d.ContactUID), string(d.UserID), string(d.UID), string(d.ID))
			}
		} else if digitsOnlyUIDRe.MatchString(trimmedDesc) {
			uid = trimmedDesc
		}
	}
	if uid == "" && (isCardAction || isCardMsgType) && fallbackObjID != "" && fallbackObjID != "0" {
		uid = fallbackObjID
	}

	isRecommendedCard := lowType == "chat.recommended" && strings.TrimSpace(href) == "" && uid != ""
	if !isCardAction && !isCardMsgType && !isRecommendedCard {
		return AttachmentMeta{}, false
	}
	if displayName == "" && paramsStr == "" && uid == "" && qrURL == "" && phone == "" {
		return AttachmentMeta{}, false
	}

	return AttachmentMeta{
		Type:     attKindCard,
		URL:      strings.TrimSpace(qrURL),
		ThumbURL: strings.TrimSpace(avatar),
		FileName: strings.TrimSpace(displayName),
		Payload: map[string]any{
			"user_id":      strings.TrimSpace(uid),
			"display_name": strings.TrimSpace(displayName),
			"phone_number": strings.TrimSpace(phone),
			"qr_code_url":  strings.TrimSpace(qrURL),
			"is_business":  isBiz,
		},
	}, true
}

func parseWireLocation(msgType, href, title, address string, lat, lon float64) (AttachmentMeta, bool) {
	lowType := strings.ToLower(strings.TrimSpace(msgType))
	if lowType != "chat.location.new" && lowType != attKindLocation {
		return AttachmentMeta{}, false
	}
	locTitle := strings.TrimSpace(title)
	locAddr := strings.TrimSpace(address)
	if locTitle == "" {
		locTitle = locAddr
	}
	if locTitle == "" {
		locTitle = "Location"
	}
	mapURL := strings.TrimSpace(href)
	if !strings.HasPrefix(strings.ToLower(mapURL), "https://") {
		mapURL = ""
	}
	if mapURL == "" && (lat != 0 || lon != 0) {
		mapURL = fmt.Sprintf("https://maps.google.com/?q=%.6f,%.6f", lat, lon)
	}
	return AttachmentMeta{
		Type:     attKindLocation,
		URL:      mapURL,
		FileName: locTitle,
		Payload: map[string]any{
			"latitude":  lat,
			"longitude": lon,
			"address":   locAddr,
			"title":     locTitle,
		},
	}, true
}

func isUnsupportedWebContentMsgType(msgType string) bool {
	low := strings.ToLower(strings.TrimSpace(msgType))
	return low == "chat.webcontent" || low == "chat.webcontent.v2"
}

func sanitizeUnsupportedTitle(raw, msgType string) string {
	t := strings.TrimSpace(raw)
	if t == "" || strings.EqualFold(t, msgType) || isUnsupportedWebContentMsgType(t) {
		return ""
	}
	return t
}

func firstNonEmptyFloat(vals ...jsontext.Value) float64 {
	for _, raw := range vals {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" || trimmed == jsonNullLiteral {
			continue
		}
		if strings.HasPrefix(trimmed, "\"") {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				trimmed = strings.TrimSpace(s)
			}
		}
		if f, err := strconv.ParseFloat(trimmed, 64); err == nil && f != 0 {
			return f
		}
	}
	return 0
}

func parseFlexibleBoolVal(raw jsontext.Value) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return false
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			trimmed = strings.TrimSpace(s)
		}
	}
	return strings.EqualFold(trimmed, "true") || trimmed == "1"
}

func payloadStr(m map[string]any, key string) string {
	if len(m) == 0 {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func inferWireAttachmentType(msgType, action, mediaURL, thumbURL, title, desc string) string {
	switch strings.ToLower(strings.TrimSpace(msgType)) {
	case "chat.photo", "chat.doodle", attKindImage, attKindPhoto:
		return attKindImage
	case "chat.gif", attKindGIF:
		return attKindGIF
	case "chat.video.msg", "chat.video", attKindVideo:
		return attKindVideo
	case "chat.voice", attKindAudio, attKindVoice:
		return attKindAudio
	case "share.file", attKindFile:
		return attKindFile
	case "chat.sticker", attKindSticker:
		return attKindSticker
	}

	lowAction := strings.ToLower(strings.TrimSpace(action))
	if lowAction == "recommender.link" {
		return attKindLink
	}

	if kind := inferAttachmentTypeFromURL(mediaURL); kind != "" {
		return kind
	}
	if kind := inferAttachmentTypeFromURL(thumbURL); kind != "" && mediaURL == thumbURL {
		return kind
	}

	if strings.EqualFold(strings.TrimSpace(msgType), "chat.recommended") || (title != "" && desc != "") {
		return attKindLink
	}
	if mediaURL != "" && thumbURL != "" {
		return attKindImage
	}
	return attKindFile
}

func inferAttachmentTypeFromURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(path.Ext(u.Path))
	switch ext {
	case ".gif":
		return attKindGIF
	case ".jpg", ".jpeg", ".png", ".webp", ".heic", ".avif", ".bmp":
		return attKindImage
	case ".mp4", ".mov", ".webm", ".m4v", ".mkv":
		return attKindVideo
	case ".aac", ".m4a", ".mp3", ".ogg", ".opus", ".wav":
		return attKindAudio
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".zip", ".rar", ".7z", ".txt", ".csv":
		return attKindFile
	}
	host := strings.ToLower(u.Hostname())
	if (strings.HasSuffix(host, ".zdn.vn") || strings.HasSuffix(host, ".zadn.vn")) &&
		(strings.HasPrefix(host, "photo-") || strings.HasPrefix(host, "b-f") || strings.HasPrefix(host, "f")) {
		return attKindImage
	}
	return ""
}

func unwrapJSONString(raw jsontext.Value) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return ""
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return strings.TrimSpace(s)
		}
	}
	return trimmed
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

type wireWebpMeta struct {
	Width  flexInt64 `json:"width"`
	Height flexInt64 `json:"height"`
	URL    string    `json:"url"`
}

type wireJcpMeta struct {
	PStickerType flexInt64 `json:"pStickerType"`
}

func parseWireWebpMeta(raw jsontext.Value) (wireWebpMeta, bool) {
	s := unwrapJSONString(raw)
	if !strings.HasPrefix(s, "{") {
		return wireWebpMeta{}, false
	}
	var meta wireWebpMeta
	if err := json.Unmarshal([]byte(s), &meta); err != nil {
		return wireWebpMeta{}, false
	}
	return meta, true
}

func parseWireJcpMeta(raw jsontext.Value) (wireJcpMeta, bool) {
	s := unwrapJSONString(raw)
	if !strings.HasPrefix(s, "{") {
		return wireJcpMeta{}, false
	}
	var meta wireJcpMeta
	if err := json.Unmarshal([]byte(s), &meta); err != nil {
		return wireJcpMeta{}, false
	}
	return meta, true
}

func resolvePStickerType(objPType flexInt64, objJcp jsontext.Value, extraPType flexInt64, extraJcp jsontext.Value) int64 {
	if extraJcpMeta, ok := parseWireJcpMeta(extraJcp); ok && extraJcpMeta.PStickerType > 0 {
		return int64(extraJcpMeta.PStickerType)
	}
	if objJcpMeta, ok := parseWireJcpMeta(objJcp); ok && objJcpMeta.PStickerType > 0 {
		return int64(objJcpMeta.PStickerType)
	}
	if extraPType > 0 {
		return int64(extraPType)
	}
	if objPType > 0 {
		return int64(objPType)
	}
	return 0
}

func parseWireCustomPhotoSticker(
	msgType, action, title, desc, href, thumb string,
	objWebp, objJcp jsontext.Value, objPStickerType flexInt64,
	extraWebp, extraJcp jsontext.Value, extraPStickerType, width, height flexInt64,
) (AttachmentMeta, bool) {
	extraWebpMeta, _ := parseWireWebpMeta(extraWebp)
	objWebpMeta, _ := parseWireWebpMeta(objWebp)
	webpURL := firstNonEmptyString(extraWebpMeta.URL, objWebpMeta.URL)
	pStickerType := resolvePStickerType(objPStickerType, objJcp, extraPStickerType, extraJcp)

	lowType := strings.ToLower(strings.TrimSpace(msgType))
	isPhotoOrStickerMsg := lowType == "" ||
		lowType == "chat.photo" ||
		lowType == attKindPhoto ||
		lowType == "chat.sticker" ||
		lowType == attKindSticker

	if pStickerType != 1 {
		if webpURL == "" || !isPhotoOrStickerMsg {
			return AttachmentMeta{}, false
		}
		lowAction := strings.ToLower(strings.TrimSpace(action))
		if strings.HasPrefix(lowAction, "recommender.") ||
			strings.HasPrefix(lowAction, "recommend.") ||
			strings.HasPrefix(lowAction, "recommended.") ||
			lowAction == "show.profile" ||
			strings.HasPrefix(lowAction, "zinstant.") {
			return AttachmentMeta{}, false
		}
		if strings.TrimSpace(title) != "" && strings.TrimSpace(desc) != "" {
			return AttachmentMeta{}, false
		}
		if mediaCand := firstNonEmptyString(href, thumb); mediaCand != "" {
			inferred := inferWireAttachmentType(msgType, action, mediaCand, firstNonEmptyString(thumb, href), strings.TrimSpace(title), strings.TrimSpace(desc))
			if inferred != attKindImage && inferred != attKindSticker {
				return AttachmentMeta{}, false
			}
		}
	}

	animatedURL := firstNonEmptyString(webpURL, href, thumb)
	if animatedURL == "" {
		return AttachmentMeta{}, false
	}
	thumbURL := firstNonEmptyString(thumb, href, animatedURL)

	w := int(width)
	if w <= 0 {
		w = int(extraWebpMeta.Width)
	}
	if w <= 0 {
		w = int(objWebpMeta.Width)
	}
	h := int(height)
	if h <= 0 {
		h = int(extraWebpMeta.Height)
	}
	if h <= 0 {
		h = int(objWebpMeta.Height)
	}

	return AttachmentMeta{
		Type:     attKindSticker,
		URL:      animatedURL,
		ThumbURL: thumbURL,
		Width:    w,
		Height:   h,
		Payload: map[string]any{
			"custom_sticker": true,
			"p_sticker_type": pStickerType,
		},
	}, true
}
