package wire

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// APIError represents a non-zero error_code returned inside a Zalo wire envelope.
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("zalo wire error %d: %s", e.Code, e.Message)
}

// APIEnvelope models the standard outer Zalo REST/WS JSON envelope.
type APIEnvelope struct {
	ErrorCode    int            `json:"error_code"`
	ErrorMessage string         `json:"error_message"`
	Data         jsontext.Value `json:"data"`
}

// UnwrapEnvelope parses raw JSON into APIEnvelope, checks error_code == 0,
// and unwraps double-encoded JSON string payloads if present.
// If decryptFn is non-nil and Data is a JSON string (encrypted ciphertext),
// decryptFn is invoked and the resulting JSON is returned (recursively unwrapping
// an inner {error_code, error_message, data} envelope if present).
func UnwrapEnvelope(raw []byte, decryptFn func(string) ([]byte, error)) (jsontext.Value, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty wire response")
	}

	var env APIEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, fmt.Errorf("decode wire envelope: %w", err)
	}
	if env.ErrorCode != 0 {
		return nil, &APIError{Code: env.ErrorCode, Message: env.ErrorMessage}
	}

	data := bytes.TrimSpace(env.Data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return jsontext.Value("null"), nil
	}

	// If data is a JSON string, it is either encrypted ciphertext or double-encoded JSON.
	if data[0] == '"' {
		var strPayload string
		if err := json.Unmarshal(data, &strPayload); err != nil {
			return nil, fmt.Errorf("decode wire string data: %w", err)
		}
		if decryptFn != nil && strPayload != "" && !looksLikeJSON(strPayload) {
			decrypted, err := decryptFn(strPayload)
			if err != nil {
				return nil, fmt.Errorf("decrypt wire data: %w", err)
			}
			inner := bytes.TrimSpace(decrypted)
			// Some Zalo endpoints wrap an inner {error_code, error_message, data} inside encrypted data.
			if hasEnvelopeFields(inner) {
				var innerEnv APIEnvelope
				if err := json.Unmarshal(inner, &innerEnv); err == nil {
					if innerEnv.ErrorCode != 0 {
						return nil, &APIError{Code: innerEnv.ErrorCode, Message: innerEnv.ErrorMessage}
					}
					if len(innerEnv.Data) > 0 && !bytes.Equal(bytes.TrimSpace(innerEnv.Data), []byte("null")) {
						return unwrapStringOrValue(innerEnv.Data)
					}
					return jsontext.Value(inner), nil
				}
			}
			return jsontext.Value(inner), nil
		}
		if looksLikeJSON(strPayload) {
			return jsontext.Value(strPayload), nil
		}
		return jsontext.Value(data), nil
	}

	return jsontext.Value(data), nil
}

func unwrapStringOrValue(val jsontext.Value) (jsontext.Value, error) {
	trimmed := bytes.TrimSpace(val)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil && looksLikeJSON(s) {
			return jsontext.Value(s), nil
		}
	}
	return val, nil
}

func hasEnvelopeFields(raw []byte) bool {
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	var probe struct {
		ErrorCode *int `json:"error_code"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	return probe.ErrorCode != nil
}

func looksLikeJSON(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")
}

// ServerInfo is the normalized server info extracted from getServerInfo.
type ServerInfo struct {
	SPMTN              string              `json:"sp_mtn"`
	BKT                string              `json:"bkt"`
	ZpwWS              []string            `json:"zpw_ws,omitempty"`
	ServiceMapV3       map[string][]string `json:"zpw_service_map_v3,omitempty"`
	PingIntervalMs     int                 `json:"ping_interval_ms,omitempty"`
	KeepAliveSec       int                 `json:"keepalive_sec,omitempty"`
	CloseAndRetryCodes []int               `json:"close_and_retry_codes,omitempty"`
	Settings           map[string]any      `json:"settings"`
}

type drConfigWire struct {
	SupportMaintenance FlexibleString `json:"supportMaintenance"`
	BucketID           FlexibleString `json:"bucketId"`
}

// serverInfoWire quarantines the server-side "setttings" (3 t's) spelling quirk.
type serverInfoWire struct {
	SPMTN        FlexibleString            `json:"sp_mtn"`
	BKT          FlexibleString            `json:"bkt"`
	DRConfig     *drConfigWire             `json:"dr_config"`
	ZpwWS        []string                  `json:"zpw_ws"`
	ServiceMapV3 map[string]jsontext.Value `json:"zpw_service_map_v3"`
	Settings     map[string]any            `json:"settings"`
	Setttings    map[string]any            `json:"setttings"`
}

func parseServiceMapV3(raw map[string]jsontext.Value) map[string][]string {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string][]string, len(raw))
	for k, v := range raw {
		trimmed := bytes.TrimSpace(v)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		switch trimmed[0] {
		case '[':
			var arr []string
			if err := json.Unmarshal(trimmed, &arr); err == nil && len(arr) > 0 {
				out[k] = arr
			}
		case '"':
			var s string
			if err := json.Unmarshal(trimmed, &s); err == nil && s != "" {
				out[k] = []string{s}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ParseServerInfo decodes getServerInfo JSON and normalizes setttings -> Settings
// and dr_config.{supportMaintenance,bucketId} -> {SPMTN,BKT}.
func ParseServerInfo(raw []byte) (ServerInfo, error) {
	var w serverInfoWire
	if err := json.Unmarshal(raw, &w); err != nil {
		return ServerInfo{}, fmt.Errorf("parse server info: %w", err)
	}
	settings := w.Settings
	if len(settings) == 0 && len(w.Setttings) > 0 {
		settings = w.Setttings
	}
	if settings == nil {
		settings = map[string]any{}
	}
	spMtn := string(w.SPMTN)
	bkt := string(w.BKT)
	if w.DRConfig != nil {
		if spMtn == "" {
			spMtn = string(w.DRConfig.SupportMaintenance)
		}
		if bkt == "" {
			bkt = string(w.DRConfig.BucketID)
		}
	}
	pingIntervalMs, keepAliveSec, retryCodes := extractServerTimingSettings(settings)
	return ServerInfo{
		SPMTN:              spMtn,
		BKT:                bkt,
		ZpwWS:              w.ZpwWS,
		ServiceMapV3:       parseServiceMapV3(w.ServiceMapV3),
		PingIntervalMs:     pingIntervalMs,
		KeepAliveSec:       keepAliveSec,
		CloseAndRetryCodes: retryCodes,
		Settings:           settings,
	}, nil
}

func extractServerTimingSettings(settings map[string]any) (pingIntervalMs, keepAliveSec int, closeAndRetryCodes []int) {
	if len(settings) == 0 {
		return 0, 0, nil
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return 0, 0, nil
	}
	var parsed struct {
		Features struct {
			Socket struct {
				PingInterval       int   `json:"ping_interval"`
				CloseAndRetryCodes []int `json:"close_and_retry_codes"`
			} `json:"socket"`
			KeepAlive struct {
				KeepAliveDuration int `json:"keepalive_duration"`
			} `json:"keepalive"`
		} `json:"features"`
		KeepAlive struct {
			KeepAliveDuration int `json:"keepalive_duration"`
		} `json:"keepalive"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, 0, nil
	}
	ka := parsed.KeepAlive.KeepAliveDuration
	if ka <= 0 {
		ka = parsed.Features.KeepAlive.KeepAliveDuration
	}
	return parsed.Features.Socket.PingInterval, ka, parsed.Features.Socket.CloseAndRetryCodes
}

// LoginInfo holds normalized session metadata returned by getLoginInfo.
type LoginInfo struct {
	UID           string              `json:"uid"`
	ZpwEnk        string              `json:"zpw_enk"`
	ViewerKey     string              `json:"viewer_key"`
	ZpwWS         []string            `json:"zpw_ws"`
	ServiceMapV3  map[string][]string `json:"zpw_service_map_v3"`
	Send2MeID     string              `json:"send2me_id"`
	SecretKeyRaw  string              `json:"-"`
	RawExtrasJSON jsontext.Value      `json:"-"`
}

type loginInfoWire struct {
	UID          FlexibleString            `json:"uid"`
	ZpwEnk       string                    `json:"zpw_enk"`
	SecretKey    string                    `json:"secretKey"`
	ViewerKey    string                    `json:"viewerkey"`
	ViewerKeyCap string                    `json:"viewerKey"`
	ZpwWS        []string                  `json:"zpw_ws"`
	ServiceMapV3 map[string]jsontext.Value `json:"zpw_service_map_v3"`
	Send2MeID    FlexibleString            `json:"send2me_id"`
}

// ParseLoginInfo decodes getLoginInfo JSON and normalizes field name variants.
func ParseLoginInfo(raw []byte) (LoginInfo, error) {
	var w loginInfoWire
	if err := json.Unmarshal(raw, &w); err != nil {
		return LoginInfo{}, fmt.Errorf("parse login info: %w", err)
	}
	enk := w.ZpwEnk
	if enk == "" {
		enk = w.SecretKey
	}
	vk := w.ViewerKey
	if vk == "" {
		vk = w.ViewerKeyCap
	}
	return LoginInfo{
		UID:           string(w.UID),
		ZpwEnk:        enk,
		ViewerKey:     vk,
		ZpwWS:         w.ZpwWS,
		ServiceMapV3:  parseServiceMapV3(w.ServiceMapV3),
		Send2MeID:     string(w.Send2MeID),
		SecretKeyRaw:  enk,
		RawExtrasJSON: jsontext.Value(raw),
	}, nil
}

// FlexibleString unmarshals JSON strings, numbers, or null into a string.
type FlexibleString string

// UnmarshalJSONFrom decodes JSON string or number values using encoding/json/v2.
func (f *FlexibleString) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		*f = ""
	case '"':
		*f = FlexibleString(tok.String())
	case '0':
		*f = FlexibleString(tok.String())
	default:
		return fmt.Errorf("unexpected JSON token %v for FlexibleString", tok.Kind())
	}
	return nil
}

// FlexibleInt64 unmarshals JSON integers or numeric strings into int64.
type FlexibleInt64 int64

// UnmarshalJSONFrom decodes JSON numbers or quoted numbers using encoding/json/v2.
func (f *FlexibleInt64) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		*f = 0
	case '0':
		v, err := tok.Int()
		if err != nil {
			return fmt.Errorf("parse FlexibleInt64 token: %w", err)
		}
		*f = FlexibleInt64(v)
	case '"':
		s := strings.TrimSpace(tok.String())
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("parse FlexibleInt64 %q: %w", s, err)
		}
		*f = FlexibleInt64(v)
	default:
		return fmt.Errorf("unexpected JSON token %v for FlexibleInt64", tok.Kind())
	}
	return nil
}

// WSFrameEnvelope represents the JSON wrapper inside a Zalo WebSocket frame body.
type WSFrameEnvelope struct {
	ErrorCode    int            `json:"error_code"`
	ErrorMessage string         `json:"error_message"`
	Encrypt      int            `json:"encrypt"`
	Key          string         `json:"key"`
	Data         jsontext.Value `json:"data"`
}

// WSCipherKeyBody represents the 1/1 cipherKey handshake frame payload.
type WSCipherKeyBody struct {
	Key string `json:"key"`
}

// WSContentWire captures incoming decrypted 501/521/551/601/602/610 event batches.
type WSContentWire struct {
	Msgs        []WSMessageWire  `json:"msgs"`
	GroupMsgs   []WSMessageWire  `json:"groupMsgs"`
	Actions     []WSActionWire   `json:"actions"`
	Receipts    []WSReceiptWire  `json:"receipts"`
	Delivereds  []WSReceiptWire  `json:"delivereds"`
	Seens       []WSReceiptWire  `json:"seens"`
	GroupSeens  []WSReceiptWire  `json:"groupSeens"`
	Reactions   []WSReactionWire `json:"reactions"`
	Reacts      []WSReactionWire `json:"reacts"`
	ReactGroups []WSReactionWire `json:"reactGroups"`
	Typing      *WSTypingWire    `json:"typing"`
	GroupTyping *WSTypingWire    `json:"gtyping"`
	Notice      *WSNoticeWire    `json:"notice"`
}

// UnmarshalWSContent decodes a decrypted WebSocket JSON payload into WSContentWire,
// supporting both Zalo's standard {"error_code":0,"data":{...}} wrapper and flat payloads,
// and normalizing live wire aliases (reacts/reactGroups, delivereds/seens/groupSeens,
// and cmd 602 typing actions).
func UnmarshalWSContent(raw []byte) (WSContentWire, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return WSContentWire{}, nil
	}

	payload := trimmed
	var wrapper struct {
		Data jsontext.Value `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &wrapper); err == nil {
		inner := bytes.TrimSpace(wrapper.Data)
		if len(inner) > 0 && inner[0] == '{' {
			payload = inner
		}
	}

	var c WSContentWire
	if err := json.Unmarshal(payload, &c); err != nil {
		return WSContentWire{}, err
	}

	// Normalize live receipt aliases (delivereds/seens/groupSeens -> Receipts).
	for _, r := range c.Delivereds {
		if r.Status == 0 {
			r.Status = 1
		}
		c.Receipts = append(c.Receipts, r)
	}
	for _, r := range c.Seens {
		r.Status = 2
		c.Receipts = append(c.Receipts, r)
	}
	for _, r := range c.GroupSeens {
		r.Status = 2
		c.Receipts = append(c.Receipts, r)
	}

	// Normalize live reaction aliases (reacts/reactGroups -> Reactions).
	c.Reactions = append(c.Reactions, c.Reacts...)
	c.Reactions = append(c.Reactions, c.ReactGroups...)

	// Normalize cmd 602 typing actions: {"actions":[{"act_type":"typing","act":"typing"|"gtyping","data":"..."}]}.
	for _, act := range c.Actions {
		if act.ActType != "typing" {
			continue
		}
		rawTyping := strings.TrimSpace(act.Data)
		if rawTyping == "" {
			continue
		}
		if !strings.HasPrefix(rawTyping, "{") {
			rawTyping = "{" + rawTyping + "}"
		}
		var tw WSTypingWire
		if err := json.Unmarshal([]byte(rawTyping), &tw); err != nil {
			continue
		}
		if act.Act == "gtyping" || tw.GroupID != "" {
			tw.IsGroup = true
			c.GroupTyping = &tw
		} else {
			c.Typing = &tw
		}
	}

	return c, nil
}

// WSMessageWire models a wire-level Personal Zalo message object.
type WSMessageWire struct {
	MsgID     FlexibleString `json:"msgId"`
	CliMsgID  FlexibleString `json:"cliMsgId"`
	ActionID  FlexibleString `json:"actionId"`
	UIDFrom   FlexibleString `json:"uidFrom"`
	IDTo      FlexibleString `json:"idTo"`
	DName     string         `json:"dName"`
	MsgType   string         `json:"msgType"`
	Content   jsontext.Value `json:"content"`
	Mentions  jsontext.Value `json:"mentions"`
	Quote     jsontext.Value `json:"quote"`
	TS        FlexibleInt64  `json:"ts"`
	Cmd       int            `json:"cmd"`
	St        int            `json:"st"`
	ParamsExt jsontext.Value `json:"paramsExt"`
	Notify    string         `json:"notify"`
	TTL       int            `json:"ttl"`
}

// WSActionWire models undo, typing (cmd 602), or message-action payloads.
type WSActionWire struct {
	ActionType string         `json:"actionType"`
	ActType    string         `json:"act_type"`
	Act        string         `json:"act"`
	Data       string         `json:"data"`
	MsgID      FlexibleString `json:"msgId"`
	CliMsgID   FlexibleString `json:"cliMsgId"`
	UIDFrom    FlexibleString `json:"uidFrom"`
	IDTo       FlexibleString `json:"idTo"`
	TS         FlexibleInt64  `json:"ts"`
}

// WSReceiptWire models delivered/seen receipt events (502/522).
type WSReceiptWire struct {
	MsgID   FlexibleString `json:"msgId"`
	UIDFrom FlexibleString `json:"uidFrom"`
	IDTo    FlexibleString `json:"idTo"`
	GroupID FlexibleString `json:"groupId"`
	Status  int            `json:"status"`
	TS      FlexibleInt64  `json:"ts"`
}

// WSReactionWire models reaction events (610/611/612).
type WSReactionWire struct {
	MsgID    FlexibleString `json:"msgId"`
	CliMsgID FlexibleString `json:"cliMsgId"`
	UIDFrom  FlexibleString `json:"uidFrom"`
	IDTo     FlexibleString `json:"idTo"`
	GroupID  FlexibleString `json:"groupId"`
	Icon     string         `json:"rIcon"`
	RType    int            `json:"rType"`
	TS       FlexibleInt64  `json:"ts"`
}

// WSTypingWire models typing/gtyping events (602).
type WSTypingWire struct {
	UID     FlexibleString `json:"uid"`
	IDTo    FlexibleString `json:"idTo"`
	GroupID FlexibleString `json:"gid"`
	TS      FlexibleInt64  `json:"ts"`
	IsGroup bool           `json:"isGroup"`
}

// WSNoticeWire models system/group/friend notices (601).
type WSNoticeWire struct {
	Type    int            `json:"type"`
	UID     FlexibleString `json:"uid"`
	GroupID FlexibleString `json:"groupId"`
	Topic   string         `json:"topic"`
	TS      FlexibleInt64  `json:"ts"`
}
