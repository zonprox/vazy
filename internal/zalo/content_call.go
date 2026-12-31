package zalo

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"

	"vazy/internal/zalo/wire"
)

const (
	callTypeVoice      = "voice"
	callTypeVideo      = "video"
	callTypeGroupVoice = "group_voice"
	callTypeGroupVideo = "group_video"

	callStatusCompleted = "completed"
	callStatusMissed    = "missed"
	callStatusRejected  = "rejected"
	callStatusCancelled = "cancelled"
	callStatusEnded     = "ended"

	callDirIncoming = "incoming"
	callDirOutgoing = "outgoing"
	callDirUnknown  = "unknown"
)

// IsCallMsgType reports whether a Zalo wire or stored msg_type represents a voice/video call event.
func IsCallMsgType(msgType string) bool {
	low := strings.ToLower(strings.TrimSpace(msgType))
	if low == "" {
		return false
	}
	return low == attKindCall ||
		low == "chat.call" ||
		low == "group.call" ||
		strings.HasPrefix(low, "call.") ||
		strings.HasPrefix(low, "chat.call.") ||
		strings.HasPrefix(low, "ec.call")
}

// IsCallPlaceholderText reports whether text is Zalo's internal call bubble marker ("sendBubbleMessage" / "sendGroupCallMessage").
func IsCallPlaceholderText(text string) bool {
	t := strings.TrimSpace(text)
	return strings.EqualFold(t, "sendbubblemessage") || strings.EqualFold(t, "sendgroupcallmessage")
}

// IsCallOnlyMessage reports whether a message represents a Zalo call log bubble rather than human text.
func IsCallOnlyMessage(msgType, text string, atts []AttachmentMeta) bool {
	if IsCallMsgType(msgType) || IsCallPlaceholderText(text) {
		return true
	}
	if strings.TrimSpace(text) != "" || len(atts) == 0 {
		return false
	}
	for _, a := range atts {
		if strings.EqualFold(strings.TrimSpace(a.Type), attKindCall) {
			return true
		}
	}
	return false
}

// SynthesizeCallAttachment constructs a normalized call attachment from msgType and optional fallback hint.
func SynthesizeCallAttachment(msgType, direction string) AttachmentMeta {
	callType := inferCallType(msgType, "", false, false, 0)
	dir := normalizeCallDirection(direction)
	return AttachmentMeta{
		Type: attKindCall,
		Payload: map[string]any{
			"call_type":    callType,
			"call_status":  callStatusEnded,
			"direction":    dir,
			"duration_sec": 0,
		},
	}
}

func parseWireCallEnvelope(msgType, unwrapped string) (AttachmentMeta, bool) {
	var env struct {
		Title         string              `json:"title"`
		Description   string              `json:"description"`
		Action        string              `json:"action"`
		Params        jsontext.Value      `json:"params"`
		CallID        wire.FlexibleString `json:"callid"`
		CallIDAlt     wire.FlexibleString `json:"callId"`
		CallIDSnake   wire.FlexibleString `json:"call_id"`
		CallType      jsontext.Value      `json:"callType"`
		CallTypeSnake jsontext.Value      `json:"call_type"`
		Type          jsontext.Value      `json:"type"`
		Duration      flexInt64           `json:"duration"`
		CallDuration  flexInt64           `json:"callDuration"`
		Reason        jsontext.Value      `json:"reason"`
		Status        jsontext.Value      `json:"status"`
		CallStatus    jsontext.Value      `json:"callStatus"`
		CallerID      wire.FlexibleString `json:"callerId"`
		CallerIDSnake wire.FlexibleString `json:"caller_id"`
		CalleeID      wire.FlexibleString `json:"calleeId"`
		CalleeIDSnake wire.FlexibleString `json:"callee_id"`
		IsCaller      jsontext.Value      `json:"isCaller"`
		IsCallerSnake jsontext.Value      `json:"is_caller"`
		IsVideo       jsontext.Value      `json:"isVideo"`
		IsVideoSnake  jsontext.Value      `json:"is_video"`
		Video         jsontext.Value      `json:"video"`
		IsGroupCall   jsontext.Value      `json:"isGroupCall"`
		Direction     string              `json:"direction"`
	}
	if err := json.Unmarshal([]byte(unwrapped), &env); err != nil {
		return AttachmentMeta{}, false
	}

	var params struct {
		CallID        wire.FlexibleString `json:"callid"`
		CallIDAlt     wire.FlexibleString `json:"callId"`
		CallIDSnake   wire.FlexibleString `json:"call_id"`
		CallType      jsontext.Value      `json:"callType"`
		CallTypeSnake jsontext.Value      `json:"call_type"`
		Type          jsontext.Value      `json:"type"`
		SubType       jsontext.Value      `json:"subType"`
		Duration      flexInt64           `json:"duration"`
		CallDuration  flexInt64           `json:"callDuration"`
		CallDurSnake  flexInt64           `json:"call_duration"`
		Reason        jsontext.Value      `json:"reason"`
		Status        jsontext.Value      `json:"status"`
		CallStatus    jsontext.Value      `json:"callStatus"`
		CallStatusSn  jsontext.Value      `json:"call_status"`
		CallerID      wire.FlexibleString `json:"callerId"`
		CallerIDSnake wire.FlexibleString `json:"caller_id"`
		FromUID       wire.FlexibleString `json:"fromUid"`
		CalleeID      wire.FlexibleString `json:"calleeId"`
		CalleeIDSnake wire.FlexibleString `json:"callee_id"`
		ToUID         wire.FlexibleString `json:"toUid"`
		IsCaller      jsontext.Value      `json:"isCaller"`
		IsCallerSnake jsontext.Value      `json:"is_caller"`
		IsVideo       jsontext.Value      `json:"isVideo"`
		IsVideoSnake  jsontext.Value      `json:"is_video"`
		Video         jsontext.Value      `json:"video"`
		IsGroupCall   jsontext.Value      `json:"isGroupCall"`
		GroupCall     jsontext.Value      `json:"groupCall"`
		Direction     string              `json:"direction"`
	}
	if pStr := unwrapJSONString(env.Params); strings.HasPrefix(pStr, "{") {
		_ = json.Unmarshal([]byte(pStr), &params)
	}

	callID := firstNonEmptyString(
		string(env.CallID), string(env.CallIDAlt), string(env.CallIDSnake),
		string(params.CallID), string(params.CallIDAlt), string(params.CallIDSnake),
	)
	hasCallKey := callID != "" ||
		len(params.CallType) > 0 || len(params.CallTypeSnake) > 0 ||
		len(env.CallType) > 0 || len(env.CallTypeSnake) > 0 ||
		len(params.IsGroupCall) > 0 || len(params.GroupCall) > 0 ||
		len(params.CallStatus) > 0 || len(params.CallStatusSn) > 0

	lowAction := strings.ToLower(strings.TrimSpace(env.Action))
	isCallAction := IsCallPlaceholderText(lowAction) ||
		strings.HasPrefix(lowAction, "call.") ||
		strings.Contains(lowAction, ".call") ||
		strings.Contains(lowAction, "voicecall") ||
		strings.Contains(lowAction, "videocall")

	if !IsCallMsgType(msgType) && !IsCallPlaceholderText(env.Title) && !isCallAction && !hasCallKey {
		return AttachmentMeta{}, false
	}

	rawDur := firstNonZeroInt64(
		int64(params.Duration), int64(params.CallDuration), int64(params.CallDurSnake),
		int64(env.Duration), int64(env.CallDuration),
	)
	durationSec := normalizeCallDurationSec(rawDur)

	isVideo := parseFlexibleBool(params.IsVideo) ||
		parseFlexibleBool(params.IsVideoSnake) ||
		parseFlexibleBool(params.Video) ||
		parseFlexibleBool(env.IsVideo) ||
		parseFlexibleBool(env.IsVideoSnake) ||
		parseFlexibleBool(env.Video)

	isGroup := parseFlexibleBool(params.IsGroupCall) ||
		parseFlexibleBool(params.GroupCall) ||
		parseFlexibleBool(env.IsGroupCall)

	rawCallTypeVal := firstNonEmptyString(
		jsonScalarString(params.CallType),
		jsonScalarString(params.CallTypeSnake),
		jsonScalarString(env.CallType),
		jsonScalarString(env.CallTypeSnake),
		jsonScalarString(params.Type),
		jsonScalarString(env.Type),
	)
	rawCallTypeNum, _ := strconv.Atoi(rawCallTypeVal)
	callType := inferCallType(msgType, rawActionOrType(env.Action, rawCallTypeVal, env.Description), isVideo, isGroup, rawCallTypeNum)

	rawStatus := firstNonEmptyString(
		jsonScalarString(params.CallStatus),
		jsonScalarString(params.CallStatusSn),
		jsonScalarString(env.CallStatus),
		jsonScalarString(params.Reason),
		jsonScalarString(env.Reason),
		jsonScalarString(params.Status),
		jsonScalarString(env.Status),
		jsonScalarString(params.SubType),
	)
	callStatus := inferCallStatus(durationSec, rawStatus, env.Description)

	callerUID := normalizeControlID(firstNonEmptyString(
		string(params.CallerID), string(params.CallerIDSnake), string(params.FromUID),
		string(env.CallerID), string(env.CallerIDSnake),
	))
	calleeUID := normalizeControlID(firstNonEmptyString(
		string(params.CalleeID), string(params.CalleeIDSnake), string(params.ToUID),
		string(env.CalleeID), string(env.CalleeIDSnake),
	))
	isCallerPtr := firstOptionalBool(params.IsCaller, params.IsCallerSnake, env.IsCaller, env.IsCallerSnake)

	direction := normalizeCallDirection(firstNonEmptyString(params.Direction, env.Direction))
	if direction == callDirUnknown && isCallerPtr != nil {
		if *isCallerPtr {
			direction = callDirOutgoing
		} else {
			direction = callDirIncoming
		}
	}

	payload := map[string]any{
		"call_type":    callType,
		"call_status":  callStatus,
		"direction":    direction,
		"duration_sec": durationSec,
	}
	if callID != "" {
		payload["call_id"] = callID
	}
	if callerUID != "" {
		payload["caller_uid"] = callerUID
	}
	if calleeUID != "" {
		payload["callee_uid"] = calleeUID
	}
	if isCallerPtr != nil {
		payload["is_caller"] = *isCallerPtr
	}

	return AttachmentMeta{
		Type:     attKindCall,
		Duration: int(durationSec * 1000),
		Payload:  payload,
	}, true
}

// ResolveCallDirectionAndSelf determines the true direction and is_self flag for a Zalo call bubble,
// preventing incoming/missed calls delivered with uidFrom="0" from being misattributed to the owner.
func ResolveCallDirectionAndSelf(atts []AttachmentMeta, selfUID, rawUIDFrom string) (isSelf bool, direction string, isCall bool) {
	var callAtt *AttachmentMeta
	for i := range atts {
		if strings.EqualFold(strings.TrimSpace(atts[i].Type), attKindCall) {
			callAtt = &atts[i]
			break
		}
	}
	if callAtt == nil {
		return false, "", false
	}
	if callAtt.Payload == nil {
		callAtt.Payload = map[string]any{}
	}

	self := strings.TrimSpace(selfUID)
	rawFrom := strings.TrimSpace(rawUIDFrom)

	callerUID, _ := callAtt.Payload["caller_uid"].(string)
	calleeUID, _ := callAtt.Payload["callee_uid"].(string)
	explicitDir := normalizeCallDirection(stringVal(callAtt.Payload["direction"]))

	resolvedDir := explicitDir
	switch {
	case callerUID != "" && self != "":
		if callerUID == self {
			resolvedDir = callDirOutgoing
		} else {
			resolvedDir = callDirIncoming
		}
	case calleeUID != "" && self != "":
		if calleeUID == self {
			resolvedDir = callDirIncoming
		} else {
			resolvedDir = callDirOutgoing
		}
	case resolvedDir != callDirUnknown:
		// Keep explicit is_caller / direction hint.
	case rawFrom != "" && rawFrom != "0" && self != "" && rawFrom != self:
		resolvedDir = callDirIncoming
	default:
		// Zalo often emits sendBubbleMessage with uidFrom="0" for both incoming and outgoing calls.
		// Without an explicit caller/direction marker, never misattribute the call as sent by self.
		resolvedDir = callDirUnknown
	}

	callAtt.Payload["direction"] = resolvedDir
	return resolvedDir == callDirOutgoing, resolvedDir, true
}

func inferCallType(msgType, hint string, isVideo, isGroup bool, typeNum int) string {
	combined := strings.ToLower(strings.TrimSpace(msgType) + " " + strings.TrimSpace(hint))
	if strings.Contains(combined, "video") || typeNum == 2 {
		isVideo = true
	}
	if strings.Contains(combined, "group") {
		isGroup = true
	}
	switch {
	case isGroup && isVideo:
		return callTypeGroupVideo
	case isGroup:
		return callTypeGroupVoice
	case isVideo:
		return callTypeVideo
	default:
		return callTypeVoice
	}
}

func inferCallStatus(durationSec int64, rawStatus, desc string) string {
	if durationSec > 0 {
		return callStatusCompleted
	}
	low := strings.ToLower(strings.TrimSpace(rawStatus) + " " + strings.TrimSpace(desc))
	switch {
	case strings.Contains(low, "miss") || strings.Contains(low, "no_answer") || strings.Contains(low, "unanswered") || strings.Contains(low, "timeout") || strings.Contains(low, "nhỡ"):
		return callStatusMissed
	case strings.Contains(low, "reject") || strings.Contains(low, "declin") || strings.Contains(low, "busy") || strings.Contains(low, "từ chối") || strings.Contains(low, "bận"):
		return callStatusRejected
	case strings.Contains(low, "cancel") || strings.Contains(low, "hủy"):
		return callStatusCancelled
	}
	if code, err := strconv.Atoi(strings.TrimSpace(rawStatus)); err == nil {
		switch code {
		case 2, 3, 102, 103, 202, 203, 302:
			return callStatusMissed
		case 4, 5, 104, 105, 204, 205:
			return callStatusRejected
		case 6, 106, 206:
			return callStatusCancelled
		}
	}
	return callStatusEnded
}

func normalizeCallDurationSec(raw int64) int64 {
	if raw <= 0 {
		return 0
	}
	// Values above 24 hours in seconds are almost certainly milliseconds.
	if raw > 86_400 {
		return raw / 1000
	}
	return raw
}

func normalizeCallDirection(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "in", "incoming", "received":
		return callDirIncoming
	case "out", "outgoing", "sent":
		return callDirOutgoing
	default:
		return callDirUnknown
	}
}

func firstNonZeroInt64(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}

func jsonScalarString(raw jsontext.Value) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == jsonNullLiteral {
		return ""
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if json.Unmarshal([]byte(trimmed), &s) == nil {
			return strings.TrimSpace(s)
		}
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return ""
	}
	return trimmed
}

func parseFlexibleBool(raw jsontext.Value) bool {
	b := firstOptionalBool(raw)
	return b != nil && *b
}

func firstOptionalBool(vals ...jsontext.Value) *bool {
	for _, raw := range vals {
		s := strings.ToLower(jsonScalarString(raw))
		switch s {
		case "true", "1", "yes":
			v := true
			return &v
		case "false", "0", "no":
			v := false
			return &v
		}
	}
	return nil
}

func rawActionOrType(parts ...string) string {
	return strings.Join(parts, " ")
}

func stringVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
