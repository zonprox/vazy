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

// SharefileSettings holds server-advertised file/media upload limits and chunk sizing.
type SharefileSettings struct {
	ChunkSizeFile       int64 `json:"chunk_size_file,omitempty"`
	MaxSizeFile         int64 `json:"max_size_file,omitempty"`
	MaxSizePhoto        int64 `json:"max_size_photo,omitempty"`
	MaxSizeVideo        int64 `json:"max_size_video,omitempty"`
	ConcurrentFileCount int   `json:"concurrent_file_count,omitempty"`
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
	SharefileSettings  SharefileSettings   `json:"sharefile_settings,omitzero"`
	ExtraVer           map[string]int64    `json:"extra_ver,omitempty"`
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
	ExtraVer     map[string]FlexibleInt64  `json:"extra_ver"`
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

func parseExtraVerMap(raw map[string]FlexibleInt64) map[string]int64 {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]int64, len(raw))
	for k, v := range raw {
		out[k] = int64(v)
	}
	return out
}

// ParseServerInfo decodes getServerInfo JSON and normalizes setttings -> Settings,
// dr_config.{supportMaintenance,bucketId} -> {SPMTN,BKT}, SharefileSettings, and ExtraVer.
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
	pingIntervalMs, keepAliveSec, retryCodes, sharefile, settingsExtraVer := extractServerFeatureSettings(settings)
	extraVer := parseExtraVerMap(w.ExtraVer)
	if len(extraVer) == 0 && len(settingsExtraVer) > 0 {
		extraVer = settingsExtraVer
	}
	return ServerInfo{
		SPMTN:              spMtn,
		BKT:                bkt,
		ZpwWS:              w.ZpwWS,
		ServiceMapV3:       parseServiceMapV3(w.ServiceMapV3),
		PingIntervalMs:     pingIntervalMs,
		KeepAliveSec:       keepAliveSec,
		CloseAndRetryCodes: retryCodes,
		SharefileSettings:  sharefile,
		ExtraVer:           extraVer,
		Settings:           settings,
	}, nil
}

func extractServerFeatureSettings(settings map[string]any) (
	pingIntervalMs, keepAliveSec int,
	closeAndRetryCodes []int,
	sharefile SharefileSettings,
	extraVer map[string]int64,
) {
	if len(settings) == 0 {
		return 0, 0, nil, SharefileSettings{}, nil
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return 0, 0, nil, SharefileSettings{}, nil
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
			Sharefile struct {
				ChunkSizeFile       FlexibleInt64 `json:"chunk_size_file"`
				BigFileChunkSize    FlexibleInt64 `json:"big_file_chunk_size"`
				MaxSizeFile         FlexibleInt64 `json:"max_size_file"`
				MaxSizePhoto        FlexibleInt64 `json:"max_size_photo"`
				MaxSizeVideo        FlexibleInt64 `json:"max_size_video"`
				ConcurrentFileCount FlexibleInt64 `json:"concurrent_file_count"`
				ConcurrentCountFile FlexibleInt64 `json:"concurrent_count_file"`
			} `json:"sharefile"`
		} `json:"features"`
		KeepAlive struct {
			KeepAliveDuration int `json:"keepalive_duration"`
		} `json:"keepalive"`
		ExtraVer map[string]FlexibleInt64 `json:"extra_ver"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, 0, nil, SharefileSettings{}, nil
	}
	ka := parsed.KeepAlive.KeepAliveDuration
	if ka <= 0 {
		ka = parsed.Features.KeepAlive.KeepAliveDuration
	}
	chunkSize := int64(parsed.Features.Sharefile.ChunkSizeFile)
	if chunkSize <= 0 {
		chunkSize = int64(parsed.Features.Sharefile.BigFileChunkSize)
	}
	concurrentCount := int(parsed.Features.Sharefile.ConcurrentFileCount)
	if concurrentCount <= 0 {
		concurrentCount = int(parsed.Features.Sharefile.ConcurrentCountFile)
	}
	sf := SharefileSettings{
		ChunkSizeFile:       chunkSize,
		MaxSizeFile:         int64(parsed.Features.Sharefile.MaxSizeFile),
		MaxSizePhoto:        int64(parsed.Features.Sharefile.MaxSizePhoto),
		MaxSizeVideo:        int64(parsed.Features.Sharefile.MaxSizeVideo),
		ConcurrentFileCount: concurrentCount,
	}
	return parsed.Features.Socket.PingInterval, ka, parsed.Features.Socket.CloseAndRetryCodes, sf, parseExtraVerMap(parsed.ExtraVer)
}

// LoginInfo holds normalized session metadata returned by getLoginInfo.
type LoginInfo struct {
	UID           string              `json:"uid"`
	ZpwEnk        string              `json:"zpw_enk"`
	ZpwKT         string              `json:"zpw_kt,omitempty"`
	AuthEndTS     int64               `json:"auth_end_ts,omitempty"`
	ViewerKey     string              `json:"viewer_key"`
	ZpwWS         []string            `json:"zpw_ws"`
	ServiceMapV3  map[string][]string `json:"zpw_service_map_v3"`
	Send2MeID     string              `json:"send2me_id"`
	Language      string              `json:"language,omitempty"`
	ExtraVer      map[string]int64    `json:"extra_ver,omitempty"`
	SecretKeyRaw  string              `json:"-"`
	RawExtrasJSON jsontext.Value      `json:"-"`
}

type loginInfoWire struct {
	UID          FlexibleString            `json:"uid"`
	ZpwEnk       string                    `json:"zpw_enk"`
	SecretKey    string                    `json:"secretKey"`
	ZpwKT        string                    `json:"zpw_kt"`
	ViewerKey    string                    `json:"viewerkey"`
	ViewerKeyCap string                    `json:"viewerKey"`
	ZpwWS        []string                  `json:"zpw_ws"`
	ServiceMapV3 map[string]jsontext.Value `json:"zpw_service_map_v3"`
	Send2MeID    FlexibleString            `json:"send2me_id"`
	Language     string                    `json:"language"`
	ExtraVer     map[string]FlexibleInt64  `json:"extra_ver"`
	Settings     jsontext.Value            `json:"settings"`
	Setttings    jsontext.Value            `json:"setttings"`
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
	authEndTS := extractAuthEndTS(w.Settings)
	if authEndTS == 0 {
		authEndTS = extractAuthEndTS(w.Setttings)
	}
	return LoginInfo{
		UID:           string(w.UID),
		ZpwEnk:        enk,
		ZpwKT:         strings.TrimSpace(w.ZpwKT),
		AuthEndTS:     authEndTS,
		ViewerKey:     vk,
		ZpwWS:         w.ZpwWS,
		ServiceMapV3:  parseServiceMapV3(w.ServiceMapV3),
		Send2MeID:     string(w.Send2MeID),
		Language:      strings.TrimSpace(w.Language),
		ExtraVer:      parseExtraVerMap(w.ExtraVer),
		SecretKeyRaw:  enk,
		RawExtrasJSON: jsontext.Value(raw),
	}, nil
}

func extractAuthEndTS(settingsRaw jsontext.Value) int64 {
	trimmed := bytes.TrimSpace(settingsRaw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return 0
	}
	var parsed struct {
		Authen struct {
			EndTS FlexibleInt64 `json:"end_ts"`
		} `json:"authen"`
	}
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return 0
	}
	endTS := int64(parsed.Authen.EndTS)
	if endTS > 1_000_000_000_000 {
		endTS /= 1000
	}
	if endTS < 0 {
		return 0
	}
	return endTS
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

// FlexibleBool unmarshals JSON booleans, 0/1 numbers, or "true"/"false"/"1"/"0" strings into bool.
type FlexibleBool bool

// UnmarshalJSONFrom decodes JSON boolean, numeric, or string values using encoding/json/v2.
func (f *FlexibleBool) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	switch tok.Kind() {
	case 'n':
		*f = false
	case 't':
		*f = true
	case 'f':
		*f = false
	case '0':
		v, err := tok.Int()
		if err != nil {
			fVal, fErr := strconv.ParseFloat(tok.String(), 64)
			if fErr != nil {
				return fmt.Errorf("parse FlexibleBool token: %w", err)
			}
			*f = fVal != 0
			return nil
		}
		*f = v != 0
	case '"':
		s := strings.TrimSpace(tok.String())
		if s == "" {
			*f = false
			return nil
		}
		switch strings.ToLower(s) {
		case "true", "1", "yes":
			*f = true
		case "false", "0", "no":
			*f = false
		default:
			return fmt.Errorf("parse FlexibleBool %q: invalid boolean string", s)
		}
	default:
		return fmt.Errorf("unexpected JSON token %v for FlexibleBool", tok.Kind())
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

// WSContentWire captures incoming decrypted 501/502/504/510/511/521/522/524/551/601/602/610/611/612 event batches.
type WSContentWire struct {
	Msgs                []WSMessageWire       `json:"msgs"`
	GroupMsgs           []WSMessageWire       `json:"groupMsgs"`
	Actions             []WSActionWire        `json:"actions"`
	Deletes             []WSDeleteWire        `json:"deletes,omitempty"`
	Controls            []WSControlWire       `json:"controls"`
	Receipts            []WSReceiptWire       `json:"receipts"`
	Delivereds          []WSReceiptWire       `json:"delivereds"`
	Seens               []WSReceiptWire       `json:"seens"`
	GroupSeens          []WSReceiptWire       `json:"groupSeens"`
	Reactions           []WSReactionWire      `json:"reactions"`
	Reacts              []WSReactionWire      `json:"reacts"`
	ReactGroups         []WSReactionWire      `json:"reactGroups"`
	UnreadCleared       []WSUnreadClearedWire `json:"unreadCleared,omitempty"`
	Typing              *WSTypingWire         `json:"typing"`
	GroupTyping         *WSTypingWire         `json:"gtyping"`
	Notice              *WSNoticeWire         `json:"notice"`
	OldestRawUserMsgID  string                `json:"-"`
	OldestRawGroupMsgID string                `json:"-"`
}

// HasMessages reports whether the frame carries 1-1 or group chat messages.
func (c WSContentWire) HasMessages() bool {
	return len(c.Msgs) > 0 || len(c.GroupMsgs) > 0
}

// HasDeletes reports whether the frame carries extracted chat.delete targets.
func (c WSContentWire) HasDeletes() bool {
	return len(c.Deletes) > 0
}

// HasControlActivity reports whether the frame carries any control actions (undo, delete, reaction).
func (c WSContentWire) HasControlActivity() bool {
	return len(c.Actions) > 0 || len(c.Deletes) > 0 || len(c.Reactions) > 0
}

// UndoActions returns all actions representing chat.undo / act_type=="undo".
func (c WSContentWire) UndoActions() []WSActionWire {
	var out []WSActionWire
	for _, a := range c.Actions {
		if a.IsUndo() {
			out = append(out, a)
		}
	}
	return out
}

// UnmarshalWSContent decodes a decrypted WebSocket JSON payload into WSContentWire,
// supporting both Zalo's standard {"error_code":0,"data":{...}} wrapper and flat payloads,
// and normalizing live wire aliases (reacts/reactGroups, delivereds/seens/groupSeens,
// cmd 501/521/551 undo actions, cmd 504/524 unread_cleared, cmd 601 controls, and cmd 602 typing actions).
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
	for i := range c.ReactGroups {
		if c.ReactGroups[i].GroupID == "" && c.ReactGroups[i].IDTo != "" {
			c.ReactGroups[i].GroupID = c.ReactGroups[i].IDTo
		}
		c.Reactions = append(c.Reactions, c.ReactGroups[i])
	}

	// Preserve oldest raw wire msgIds before stripping control packets so
	// historical old_messages pagination never stalls on control-only pages.
	c.OldestRawUserMsgID = oldestRawWireMsgID(c.Msgs)
	c.OldestRawGroupMsgID = oldestRawWireMsgID(c.GroupMsgs)

	// Extract control packets carried inside msgs[] / groupMsgs[] (chat.delete arrays,
	// chat.undo / deleteMsg objects, and inline chat.reaction packets) so they update
	// message state without leaking raw JSON into chat threads.
	c.Msgs, c.Actions, c.Deletes, c.Reactions = splitControlMessages(c.Msgs, false, c.Actions, c.Deletes, c.Reactions)
	c.GroupMsgs, c.Actions, c.Deletes, c.Reactions = splitControlMessages(c.GroupMsgs, true, c.Actions, c.Deletes, c.Reactions)

	// Normalize actions (cmd 602 typing actions and cmd 501/521/551 undo payloads).
	for i := range c.Actions {
		act := &c.Actions[i]
		if act.IsUndo() {
			act.populateUndoFromData()
			continue
		}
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

	// Normalize cmd 504/524 unread_cleared fields when present at top-level or convs[].
	var ucProbe struct {
		ThreadID FlexibleString        `json:"threadId"`
		ID       FlexibleString        `json:"id"`
		IDTo     FlexibleString        `json:"idTo"`
		GroupID  FlexibleString        `json:"gid"`
		Grid     FlexibleString        `json:"grid"`
		UID      FlexibleString        `json:"uid"`
		TS       FlexibleInt64         `json:"ts"`
		Convs    []WSUnreadClearedWire `json:"convs"`
	}
	if err := json.Unmarshal(payload, &ucProbe); err == nil {
		if len(ucProbe.Convs) > 0 {
			c.UnreadCleared = append(c.UnreadCleared, ucProbe.Convs...)
		}
		tid := ucProbe.ThreadID
		if tid == "" {
			tid = ucProbe.GroupID
		}
		if tid == "" {
			tid = ucProbe.Grid
		}
		if tid == "" {
			tid = ucProbe.IDTo
		}
		if tid == "" {
			tid = ucProbe.ID
		}
		if tid == "" {
			tid = ucProbe.UID
		}
		if tid != "" && len(c.UnreadCleared) == 0 && !c.HasMessages() && len(c.Actions) == 0 && len(c.Controls) == 0 {
			c.UnreadCleared = append(c.UnreadCleared, WSUnreadClearedWire{
				ThreadID: tid,
				GroupID:  firstNonEmptyFlex(ucProbe.GroupID, ucProbe.Grid),
				TS:       ucProbe.TS,
			})
		}
	}

	return c, nil
}

func firstNonEmptyFlex(a, b FlexibleString) FlexibleString {
	if a != "" {
		return a
	}
	return b
}

// WSMessageWire models a wire-level Personal Zalo message object.
type WSMessageWire struct {
	MsgID       FlexibleString `json:"msgId"`
	CliMsgID    FlexibleString `json:"cliMsgId"`
	ActionID    FlexibleString `json:"actionId"`
	RealMsgID   FlexibleString `json:"realMsgId"`
	UIDFrom     FlexibleString `json:"uidFrom"`
	IDTo        FlexibleString `json:"idTo"`
	DName       string         `json:"dName"`
	MsgType     string         `json:"msgType"`
	Content     jsontext.Value `json:"content"`
	Mentions    jsontext.Value `json:"mentions"`
	Quote       jsontext.Value `json:"quote"`
	TS          FlexibleInt64  `json:"ts"`
	At          FlexibleInt64  `json:"at"`
	Cmd         int            `json:"cmd"`
	St          int            `json:"st"`
	Status      int            `json:"status"`
	SubType     int            `json:"subType"`
	ParamsExt   jsontext.Value `json:"paramsExt"`
	PropertyExt jsontext.Value `json:"propertyExt"`
	Notify      string         `json:"notify"`
	TTL         int            `json:"ttl"`
}

// WSActionWire models undo, typing (cmd 602), or message-action payloads.
type WSActionWire struct {
	ActionType string         `json:"actionType"`
	ActType    string         `json:"act_type"`
	Act        string         `json:"act"`
	Data       string         `json:"data"`
	MsgID      FlexibleString `json:"msgId"`
	CliMsgID   FlexibleString `json:"cliMsgId"`
	RealMsgID  FlexibleString `json:"realMsgId"`
	UIDFrom    FlexibleString `json:"uidFrom"`
	IDTo       FlexibleString `json:"idTo"`
	TS         FlexibleInt64  `json:"ts"`
}

type wsActionWireAlias struct {
	ActionType string         `json:"actionType"`
	ActType    string         `json:"act_type"`
	Act        string         `json:"act"`
	Data       jsontext.Value `json:"data"`
	MsgID      FlexibleString `json:"msgId"`
	CliMsgID   FlexibleString `json:"cliMsgId"`
	RealMsgID  FlexibleString `json:"realMsgId"`
	UIDFrom    FlexibleString `json:"uidFrom"`
	IDTo       FlexibleString `json:"idTo"`
	TS         FlexibleInt64  `json:"ts"`
}

// UnmarshalJSONFrom decodes WSActionWire accepting both string-encoded and object data fields.
func (a *WSActionWire) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var raw jsontext.Value
	if err := json.UnmarshalDecode(dec, &raw); err != nil {
		return err
	}
	var alias wsActionWireAlias
	if err := json.Unmarshal(raw, &alias); err != nil {
		return err
	}
	a.ActionType = alias.ActionType
	a.ActType = alias.ActType
	a.Act = alias.Act
	a.MsgID = alias.MsgID
	a.CliMsgID = alias.CliMsgID
	a.RealMsgID = alias.RealMsgID
	a.UIDFrom = alias.UIDFrom
	a.IDTo = alias.IDTo
	a.TS = alias.TS

	trimmed := bytes.TrimSpace(alias.Data)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if trimmed[0] == '"' {
			var s string
			if err := json.Unmarshal(trimmed, &s); err == nil {
				a.Data = s
			}
		} else {
			a.Data = string(trimmed)
		}
	}
	return nil
}

const actionTypeChatUndo = "chat.undo"

// IsUndo reports whether this action represents a message recall/undo (chat.undo or act_type == "undo").
func (a WSActionWire) IsUndo() bool {
	return a.ActionType == actionTypeChatUndo || a.ActType == "undo"
}

func (a *WSActionWire) populateUndoFromData() {
	raw := strings.TrimSpace(a.Data)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return
	}
	var inner struct {
		MsgID     FlexibleString `json:"msgId"`
		CliMsgID  FlexibleString `json:"cliMsgId"`
		RealMsgID FlexibleString `json:"realMsgId"`
		UIDFrom   FlexibleString `json:"uidFrom"`
		IDTo      FlexibleString `json:"idTo"`
		TS        FlexibleInt64  `json:"ts"`
	}
	if err := json.Unmarshal([]byte(raw), &inner); err == nil {
		if a.MsgID == "" {
			a.MsgID = inner.MsgID
		}
		if a.CliMsgID == "" {
			a.CliMsgID = inner.CliMsgID
		}
		if a.RealMsgID == "" {
			a.RealMsgID = inner.RealMsgID
		}
		if a.UIDFrom == "" {
			a.UIDFrom = inner.UIDFrom
		}
		if a.IDTo == "" {
			a.IDTo = inner.IDTo
		}
		if a.TS == 0 {
			a.TS = inner.TS
		}
	}
	if parsed, ok := ParseUndoPayload([]byte(raw)); ok {
		if parsed.GlobalMsgID != "" {
			a.MsgID = FlexibleString(parsed.GlobalMsgID)
		}
		if parsed.CliMsgID != "" {
			a.CliMsgID = FlexibleString(parsed.CliMsgID)
		}
		if parsed.RealMsgID != "" {
			a.RealMsgID = FlexibleString(parsed.RealMsgID)
		}
		if a.UIDFrom == "" && parsed.UIDFrom != "" {
			a.UIDFrom = FlexibleString(parsed.UIDFrom)
		}
		if a.IDTo == "" && parsed.IDTo != "" {
			a.IDTo = FlexibleString(parsed.IDTo)
		}
	}
}

// WSUnreadClearedWire models cmd 504/524 unread-cleared notifications.
type WSUnreadClearedWire struct {
	ThreadID FlexibleString `json:"threadId"`
	ID       FlexibleString `json:"id"`
	GroupID  FlexibleString `json:"gid"`
	TS       FlexibleInt64  `json:"ts"`
}

// WSControlWire models a typed entry inside cmd 601 controls[].
type WSControlWire struct {
	EventCategory string            `json:"event_category"` // "upload_attachment" | "group_event" | "friend_event" | "sync_event" | "delete_msg" | "unknown"
	ActType       string            `json:"act_type"`
	Act           string            `json:"act"`
	SubType       string            `json:"sub_type"`
	SubTypeRaw    FlexibleString    `json:"sub_type_raw,omitempty"`
	SubTypeCode   int               `json:"sub_type_code,omitempty"`
	ClientFileID  FlexibleString    `json:"client_file_id,omitempty"`
	FileID        FlexibleString    `json:"file_id,omitempty"`
	FileURL       string            `json:"file_url,omitempty"`
	GroupID       FlexibleString    `json:"group_id,omitempty"`
	ActorUID      FlexibleString    `json:"actor_uid,omitempty"`
	SourceID      FlexibleString    `json:"source_id,omitempty"`
	TargetUID     FlexibleString    `json:"target_uid,omitempty"`
	TargetUIDs    []string          `json:"target_uids,omitempty"`
	TargetNames   map[string]string `json:"target_names,omitempty"`
	Silent        bool              `json:"silent,omitempty"`
	Deletes       []WSDeleteWire    `json:"deletes,omitempty"`
	TS            FlexibleInt64     `json:"ts,omitempty"`
	RawContent    jsontext.Value    `json:"raw_content,omitempty"`
	RawData       jsontext.Value    `json:"raw_data,omitempty"`
}

// UnmarshalJSONFrom decodes cmd 601 controls[] items where content and content.data
// may each be either a JSON object or a JSON-encoded string.
func (w *WSControlWire) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var raw jsontext.Value
	if err := json.UnmarshalDecode(dec, &raw); err != nil {
		return err
	}
	var outer struct {
		Content jsontext.Value `json:"content"`
	}
	contentBytes := bytes.TrimSpace(raw)
	if err := json.Unmarshal(raw, &outer); err == nil && len(bytes.TrimSpace(outer.Content)) > 0 {
		cTrim := bytes.TrimSpace(outer.Content)
		switch cTrim[0] {
		case '"':
			var s string
			if err := json.Unmarshal(cTrim, &s); err == nil && looksLikeJSON(s) {
				contentBytes = []byte(s)
			}
		case '{':
			contentBytes = cTrim
		}
	}

	var ctrl struct {
		ActType      string           `json:"act_type"`
		Act          string           `json:"act"`
		SubType      FlexibleString   `json:"subType"`
		SubTypeSnake FlexibleString   `json:"sub_type"`
		Type         int              `json:"type"`
		FileID       FlexibleString   `json:"fileId"`
		ClientFileID FlexibleString   `json:"clientFileId"`
		FileURL      string           `json:"fileUrl"`
		URL          string           `json:"url"`
		HDUrl        string           `json:"hdUrl"`
		NormalUrl    string           `json:"normalUrl"`
		GroupID      FlexibleString   `json:"groupId"`
		Grid         FlexibleString   `json:"grid"`
		GID          FlexibleString   `json:"gid"`
		ActorUID     FlexibleString   `json:"actorUid"`
		SourceID     FlexibleString   `json:"sourceId"`
		UIDFrom      FlexibleString   `json:"uidFrom"`
		FromUID      FlexibleString   `json:"fromUid"`
		TargetUID    FlexibleString   `json:"targetUid"`
		UID          FlexibleString   `json:"uid"`
		ToUID        FlexibleString   `json:"toUid"`
		TargetUIDs   []FlexibleString `json:"targetUids"`
		MemberUIDs   []FlexibleString `json:"memberIds"`
		Silent       FlexibleBool     `json:"silent"`
		TS           FlexibleInt64    `json:"ts"`
		Data         jsontext.Value   `json:"data"`
	}
	if err := json.Unmarshal(contentBytes, &ctrl); err != nil {
		return fmt.Errorf("decode WSControlWire content: %w", err)
	}

	dataBytes := unwrapJSONStringOrObject(ctrl.Data)
	var dataObj struct {
		FileID        FlexibleString   `json:"fileId"`
		FileIDSnake   FlexibleString   `json:"file_id"`
		ClientFileID  FlexibleString   `json:"clientFileId"`
		ClientIDSnake FlexibleString   `json:"client_file_id"`
		FileURL       string           `json:"fileUrl"`
		URL           string           `json:"url"`
		HDUrl         string           `json:"hdUrl"`
		NormalUrl     string           `json:"normalUrl"`
		GroupID       FlexibleString   `json:"groupId"`
		Grid          FlexibleString   `json:"grid"`
		GID           FlexibleString   `json:"gid"`
		ActorUID      FlexibleString   `json:"actorUid"`
		CreatorID     FlexibleString   `json:"creatorId"`
		SourceID      FlexibleString   `json:"sourceId"`
		UIDFrom       FlexibleString   `json:"uidFrom"`
		FromUID       FlexibleString   `json:"fromUid"`
		TargetUID     FlexibleString   `json:"targetUid"`
		UID           FlexibleString   `json:"uid"`
		ToUID         FlexibleString   `json:"toUid"`
		TargetUIDs    []FlexibleString `json:"targetUids"`
		UpdateMembers []struct {
			ID    FlexibleString `json:"id"`
			DName string         `json:"dName"`
		} `json:"updateMembers"`
		Members []FlexibleString `json:"members"`
		SubType FlexibleString   `json:"subType"`
		Act     string           `json:"act"`
		Type    int              `json:"type"`
		Silent  FlexibleBool     `json:"silent"`
		TS      FlexibleInt64    `json:"ts"`
	}
	var dataArr []FlexibleString
	var dataScalarUID FlexibleString
	if len(dataBytes) > 0 {
		switch dataBytes[0] {
		case '{':
			_ = json.Unmarshal(dataBytes, &dataObj)
		case '[':
			_ = json.Unmarshal(dataBytes, &dataArr)
		default:
			if scalar := strings.TrimSpace(string(dataBytes)); scalar != "" && !strings.EqualFold(scalar, "null") {
				dataScalarUID = FlexibleString(scalar)
			}
		}
	}

	w.ActType = strings.TrimSpace(ctrl.ActType)
	w.Act = firstNonEmptyStr(ctrl.Act, dataObj.Act)
	w.RawContent = jsontext.Value(contentBytes)
	if len(dataBytes) > 0 {
		if jsontext.Value(dataBytes).IsValid() {
			w.RawData = jsontext.Value(dataBytes)
		} else if encoded, mErr := json.Marshal(string(dataBytes)); mErr == nil {
			w.RawData = jsontext.Value(encoded)
		}
	}

	w.ClientFileID = firstNonEmptyFlex(ctrl.ClientFileID, firstNonEmptyFlex(dataObj.ClientFileID, dataObj.ClientIDSnake))
	w.FileID = firstNonEmptyFlex(ctrl.FileID, firstNonEmptyFlex(dataObj.FileID, dataObj.FileIDSnake))
	w.FileURL = firstNonEmptyStr(ctrl.FileURL, ctrl.URL, ctrl.HDUrl, ctrl.NormalUrl, dataObj.FileURL, dataObj.URL, dataObj.HDUrl, dataObj.NormalUrl)
	w.GroupID = firstNonEmptyFlex(ctrl.GroupID, firstNonEmptyFlex(ctrl.Grid, firstNonEmptyFlex(ctrl.GID, firstNonEmptyFlex(dataObj.GroupID, firstNonEmptyFlex(dataObj.Grid, dataObj.GID)))))
	w.SourceID = firstNonEmptyFlex(ctrl.SourceID, dataObj.SourceID)
	w.ActorUID = firstNonEmptyFlex(ctrl.ActorUID, firstNonEmptyFlex(ctrl.UIDFrom, firstNonEmptyFlex(ctrl.FromUID, firstNonEmptyFlex(dataObj.ActorUID, firstNonEmptyFlex(dataObj.CreatorID, firstNonEmptyFlex(dataObj.UIDFrom, firstNonEmptyFlex(dataObj.FromUID, w.SourceID)))))))
	w.TargetUID = firstNonEmptyFlex(ctrl.TargetUID, firstNonEmptyFlex(ctrl.UID, firstNonEmptyFlex(ctrl.ToUID, firstNonEmptyFlex(dataObj.TargetUID, firstNonEmptyFlex(dataObj.UID, firstNonEmptyFlex(dataObj.ToUID, dataScalarUID))))))

	ts := ctrl.TS
	if ts == 0 {
		ts = dataObj.TS
	}
	w.TS = ts

	for _, u := range ctrl.TargetUIDs {
		if u != "" {
			w.TargetUIDs = append(w.TargetUIDs, string(u))
		}
	}
	for _, u := range ctrl.MemberUIDs {
		if u != "" {
			w.TargetUIDs = append(w.TargetUIDs, string(u))
		}
	}
	for _, u := range dataObj.TargetUIDs {
		if u != "" {
			w.TargetUIDs = append(w.TargetUIDs, string(u))
		}
	}
	for _, u := range dataObj.Members {
		if u != "" {
			w.TargetUIDs = append(w.TargetUIDs, string(u))
		}
	}
	for _, um := range dataObj.UpdateMembers {
		if um.ID != "" {
			idStr := string(um.ID)
			w.TargetUIDs = append(w.TargetUIDs, idStr)
			if name := strings.TrimSpace(um.DName); name != "" {
				if w.TargetNames == nil {
					w.TargetNames = make(map[string]string)
				}
				w.TargetNames[idStr] = name
			}
		}
	}
	for _, u := range dataArr {
		if u != "" {
			w.TargetUIDs = append(w.TargetUIDs, string(u))
		}
	}

	rawSub := firstNonEmptyStr(string(ctrl.SubType), string(ctrl.SubTypeSnake), string(dataObj.SubType), w.Act)
	w.SubTypeRaw = FlexibleString(rawSub)
	typeCode := ctrl.Type
	if typeCode == 0 {
		typeCode = dataObj.Type
	}
	if parsedCode, convErr := strconv.Atoi(strings.TrimSpace(rawSub)); convErr == nil {
		w.SubTypeCode = parsedCode
		if typeCode == 0 {
			typeCode = parsedCode
		}
	} else if typeCode != 0 {
		w.SubTypeCode = typeCode
	}
	w.EventCategory, w.SubType = classifyControlEvent(w.ActType, rawSub, typeCode, w.GroupID != "")
	w.Silent = bool(ctrl.Silent) || bool(dataObj.Silent) || strings.EqualFold(rawSub, "silent_leave")
	if w.EventCategory == eventCategoryDeleteMsg {
		w.Deletes = extractControlDeletes(dataBytes, w.GroupID, w.ActorUID, w.TargetUID, w.TS)
	}

	return nil
}

func unwrapJSONStringOrObject(raw jsontext.Value) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	cur := trimmed
	for range 2 {
		if len(cur) == 0 || cur[0] != '"' {
			break
		}
		var s string
		if err := json.Unmarshal(cur, &s); err != nil {
			break
		}
		next := bytes.TrimSpace([]byte(s))
		if len(next) == 0 {
			return nil
		}
		cur = next
		if looksLikeJSON(string(cur)) {
			break
		}
	}
	return cur
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

const (
	eventCategoryUploadAttachment = "upload_attachment"
	eventCategoryFriendEvent      = "friend_event"
	eventCategoryGroupEvent       = "group_event"
	eventCategorySyncEvent        = "sync_event"
	eventCategoryDeleteMsg        = "delete_msg"
	eventCategoryUnknown          = "unknown"

	GroupSubTypeJoin          = "join"
	GroupSubTypeLeave         = "leave"
	GroupSubTypeRemoveMember  = "remove_member"
	GroupSubTypeAddAdmin      = "add_admin"
	GroupSubTypeRemoveAdmin   = "remove_admin"
	GroupSubTypeChangeOwner   = "change_owner"
	GroupSubTypeNewLink       = "new_link"
	GroupSubTypeUpdateSetting = "update_setting"
	GroupSubTypeUpdate        = "update"
	GroupSubTypeUpdateAvatar  = "update_avatar"
	GroupSubTypeJoinRequest   = "join_request"
	GroupSubTypePinTopic      = "pin_topic"
	GroupSubTypeUpdateTopic   = "update_topic"
	GroupSubTypeRemoveTopic   = "remove_topic"
	GroupSubTypeBoardPoll     = "board_poll"
	GroupSubTypeRemindTopic   = "remind_topic"
	GroupSubTypeAcceptRemind  = "accept_remind"
	GroupSubTypeRejectRemind  = "reject_remind"
	GroupSubTypeBlockMember   = "block_member"
	GroupSubTypeUnblockMember = "unblock_member"
	GroupSubTypeDisperse      = "disperse"
	GroupSubTypeUnknown       = "unknown"

	FriendSubTypeAdd           = "add"
	FriendSubTypeRemove        = "remove"
	FriendSubTypeRequest       = "request"
	FriendSubTypeUndoRequest   = "undo_request"
	FriendSubTypeRejectRequest = "reject_request"
	FriendSubTypeSeenFriendReq = "seen_friend_req"
	FriendSubTypeBlock         = "block"
	FriendSubTypeUnblock       = "unblock"
	FriendSubTypeBlockCall     = "block_call"
	FriendSubTypeUnblockCall   = "unblock_call"
	FriendSubTypePinUnpin      = "pin_unpin"
	FriendSubTypePinCreate     = "pin_create"
	FriendSubTypeAlias         = "alias"
)

var groupEventAliasMap = map[string]string{
	GroupSubTypeJoin:          GroupSubTypeJoin,
	"group_join":              GroupSubTypeJoin,
	"add_member":              GroupSubTypeJoin,
	GroupSubTypeLeave:         GroupSubTypeLeave,
	"group_leave":             GroupSubTypeLeave,
	"silent_leave":            GroupSubTypeLeave,
	GroupSubTypeRemoveMember:  GroupSubTypeRemoveMember,
	"kick":                    GroupSubTypeRemoveMember,
	"kick_member":             GroupSubTypeRemoveMember,
	GroupSubTypeAddAdmin:      GroupSubTypeAddAdmin,
	"add_deputy":              GroupSubTypeAddAdmin,
	GroupSubTypeRemoveAdmin:   GroupSubTypeRemoveAdmin,
	"remove_deputy":           GroupSubTypeRemoveAdmin,
	GroupSubTypeChangeOwner:   GroupSubTypeChangeOwner,
	"transfer_owner":          GroupSubTypeChangeOwner,
	GroupSubTypeNewLink:       GroupSubTypeNewLink,
	"reset_link":              GroupSubTypeNewLink,
	GroupSubTypeUpdateSetting: GroupSubTypeUpdateSetting,
	"setting":                 GroupSubTypeUpdateSetting,
	"update_group_setting":    GroupSubTypeUpdateSetting,
	GroupSubTypeUpdate:        GroupSubTypeUpdate,
	"update_group":            GroupSubTypeUpdate,
	GroupSubTypeUpdateAvatar:  GroupSubTypeUpdateAvatar,
	"change_avatar":           GroupSubTypeUpdateAvatar,
	GroupSubTypeJoinRequest:   GroupSubTypeJoinRequest,
	"pending_member":          GroupSubTypeJoinRequest,
	GroupSubTypePinTopic:      GroupSubTypePinTopic,
	"pin_msg":                 GroupSubTypePinTopic,
	"new_pin_topic":           GroupSubTypePinTopic,
	"update_pin_topic":        GroupSubTypePinTopic,
	"reorder_pin_topic":       GroupSubTypePinTopic,
	GroupSubTypeUpdateTopic:   GroupSubTypeUpdateTopic,
	"edit_topic":              GroupSubTypeUpdateTopic,
	"update_board":            GroupSubTypeUpdateTopic,
	GroupSubTypeRemoveTopic:   GroupSubTypeRemoveTopic,
	"delete_topic":            GroupSubTypeRemoveTopic,
	"unpin_topic":             GroupSubTypeRemoveTopic,
	"remove_board":            GroupSubTypeRemoveTopic,
	GroupSubTypeBoardPoll:     GroupSubTypeBoardPoll,
	"poll":                    GroupSubTypeBoardPoll,
	GroupSubTypeRemindTopic:   GroupSubTypeRemindTopic,
	"remind":                  GroupSubTypeRemindTopic,
	GroupSubTypeAcceptRemind:  GroupSubTypeAcceptRemind,
	GroupSubTypeRejectRemind:  GroupSubTypeRejectRemind,
	GroupSubTypeBlockMember:   GroupSubTypeBlockMember,
	FriendSubTypeBlock:        GroupSubTypeBlockMember,
	GroupSubTypeUnblockMember: GroupSubTypeUnblockMember,
	FriendSubTypeUnblock:      GroupSubTypeUnblockMember,
	GroupSubTypeDisperse:      GroupSubTypeDisperse,
	"disperse_group":          GroupSubTypeDisperse,
}

var groupEventCodeMap = map[int]string{
	1:  GroupSubTypeJoin,
	2:  GroupSubTypeLeave,
	3:  GroupSubTypeRemoveMember,
	4:  GroupSubTypeNewLink,
	5:  GroupSubTypeAddAdmin,
	6:  GroupSubTypeRemoveAdmin,
	7:  GroupSubTypeUpdateSetting,
	8:  GroupSubTypeUpdate,
	9:  GroupSubTypeUpdateAvatar,
	10: GroupSubTypeJoinRequest,
	11: GroupSubTypePinTopic,
	12: GroupSubTypeUpdateTopic,
	13: GroupSubTypeRemoveTopic,
	14: GroupSubTypeBoardPoll,
	15: GroupSubTypeRemindTopic,
	16: GroupSubTypeAcceptRemind,
	17: GroupSubTypeRejectRemind,
	18: GroupSubTypeBlockMember,
	19: GroupSubTypeUnblockMember,
	20: GroupSubTypeDisperse,
}

var friendEventAliasMap = map[string]string{
	FriendSubTypeAdd:           FriendSubTypeAdd,
	"friend_add":               FriendSubTypeAdd,
	FriendSubTypeRemove:        FriendSubTypeRemove,
	"friend_remove":            FriendSubTypeRemove,
	"unfriend":                 FriendSubTypeRemove,
	FriendSubTypeRequest:       FriendSubTypeRequest,
	"friend_request":           FriendSubTypeRequest,
	"req_v2":                   FriendSubTypeRequest,
	FriendSubTypeUndoRequest:   FriendSubTypeUndoRequest,
	"undo_friend_request":      FriendSubTypeUndoRequest,
	"undo_req":                 FriendSubTypeUndoRequest,
	FriendSubTypeRejectRequest: FriendSubTypeRejectRequest,
	"reject_friend_request":    FriendSubTypeRejectRequest,
	"reject":                   FriendSubTypeRejectRequest,
	FriendSubTypeSeenFriendReq: FriendSubTypeSeenFriendReq,
	"seen_request":             FriendSubTypeSeenFriendReq,
	"seen_fr_req":              FriendSubTypeSeenFriendReq,
	FriendSubTypeBlock:         FriendSubTypeBlock,
	"block_user":               FriendSubTypeBlock,
	FriendSubTypeUnblock:       FriendSubTypeUnblock,
	"unblock_user":             FriendSubTypeUnblock,
	FriendSubTypeBlockCall:     FriendSubTypeBlockCall,
	FriendSubTypeUnblockCall:   FriendSubTypeUnblockCall,
	FriendSubTypePinUnpin:      FriendSubTypePinUnpin,
	"unpin":                    FriendSubTypePinUnpin,
	FriendSubTypePinCreate:     FriendSubTypePinCreate,
	"pin":                      FriendSubTypePinCreate,
	FriendSubTypeAlias:         FriendSubTypeAlias,
	"change_alias":             FriendSubTypeAlias,
}

var friendEventCodeMap = map[int]string{
	1:  FriendSubTypeAdd,
	2:  FriendSubTypeRemove,
	3:  FriendSubTypeRequest,
	4:  FriendSubTypeUndoRequest,
	5:  FriendSubTypeRejectRequest,
	6:  FriendSubTypeSeenFriendReq,
	7:  FriendSubTypeBlock,
	8:  FriendSubTypeUnblock,
	9:  FriendSubTypeBlockCall,
	10: FriendSubTypeUnblockCall,
	11: FriendSubTypePinUnpin,
	12: FriendSubTypePinCreate,
	13: FriendSubTypeAlias,
}

func classifyControlEvent(actType, rawSub string, typeCode int, hasGroupID bool) (category, subType string) {
	lowActType := strings.ToLower(strings.TrimSpace(actType))
	lowSub := strings.ToLower(strings.TrimSpace(rawSub))
	if lowActType == "del_msg" || lowActType == eventCategoryDeleteMsg || lowSub == "del_msg" || lowSub == eventCategoryDeleteMsg {
		return eventCategoryDeleteMsg, eventCategoryDeleteMsg
	}
	switch lowActType {
	case "file", "file_done":
		return eventCategoryUploadAttachment, "file"
	case "sync", eventCategorySyncEvent, "sync_action", "transfer_sync2":
		return eventCategorySyncEvent, firstNonEmptyStr(rawSub, "sync")
	case "friend", eventCategoryFriendEvent, "fr":
		return eventCategoryFriendEvent, NormalizeFriendEventSubType(rawSub, typeCode)
	case "group", eventCategoryGroupEvent, "gr", "group_setting":
		return eventCategoryGroupEvent, NormalizeGroupEventSubType(rawSub, typeCode)
	}
	if hasGroupID {
		return eventCategoryGroupEvent, NormalizeGroupEventSubType(rawSub, typeCode)
	}
	if isKnownFriendSubType(rawSub) {
		return eventCategoryFriendEvent, NormalizeFriendEventSubType(rawSub, typeCode)
	}
	if isKnownGroupSubType(rawSub) {
		return eventCategoryGroupEvent, NormalizeGroupEventSubType(rawSub, typeCode)
	}
	return eventCategoryUnknown, rawSub
}

type rawControlDeleteItem struct {
	GlobalDelMsgID *FlexibleString `json:"globalDelMsgId"`
	ClientDelMsgID *FlexibleString `json:"clientDelMsgId"`
	GlobalMsgID    *FlexibleString `json:"globalMsgId"`
	MsgID          *FlexibleString `json:"msgId"`
	CliMsgID       *FlexibleString `json:"cliMsgId"`
	ClientMsgID    *FlexibleString `json:"clientMsgId"`
	UIDFrom        FlexibleString  `json:"uidFrom"`
	FromUID        FlexibleString  `json:"fromUid"`
	UIDTo          FlexibleString  `json:"uidTo"`
	IDTo           FlexibleString  `json:"idTo"`
	DestID         FlexibleString  `json:"destId"`
	GroupID        FlexibleString  `json:"groupId"`
	Grid           FlexibleString  `json:"grid"`
	GID            FlexibleString  `json:"gid"`
	ActionType     *int            `json:"actionType"`
	Type           FlexibleInt64   `json:"type"`
	TS             FlexibleInt64   `json:"ts"`
}

func (r rawControlDeleteItem) toWSDelete(ctrlGroupID, ctrlActorUID, ctrlTargetUID FlexibleString, ctrlTS FlexibleInt64) (WSDeleteWire, bool) {
	var globalID, cliID FlexibleString
	for _, cand := range []*FlexibleString{r.GlobalDelMsgID, r.GlobalMsgID, r.MsgID} {
		if cand != nil {
			if norm := normalizeNonZeroFlex(*cand); norm != "" {
				globalID = norm
				break
			}
		}
	}
	for _, cand := range []*FlexibleString{r.ClientDelMsgID, r.CliMsgID, r.ClientMsgID} {
		if cand != nil {
			if norm := normalizeNonZeroFlex(*cand); norm != "" {
				cliID = norm
				break
			}
		}
	}
	if globalID == "" && cliID == "" {
		return WSDeleteWire{}, false
	}
	grp := firstNonEmptyFlex(normalizeNonZeroFlex(r.GroupID), firstNonEmptyFlex(normalizeNonZeroFlex(r.Grid), firstNonEmptyFlex(normalizeNonZeroFlex(r.GID), ctrlGroupID)))
	dest := firstNonEmptyFlex(normalizeNonZeroFlex(r.DestID), firstNonEmptyFlex(normalizeNonZeroFlex(r.UIDTo), firstNonEmptyFlex(normalizeNonZeroFlex(r.IDTo), firstNonEmptyFlex(grp, ctrlTargetUID))))
	ts := r.TS
	if ts == 0 {
		ts = ctrlTS
	}
	return WSDeleteWire{
		GlobalDelMsgID: globalID,
		ClientDelMsgID: cliID,
		UIDFrom:        firstNonEmptyFlex(normalizeNonZeroFlex(r.UIDFrom), firstNonEmptyFlex(normalizeNonZeroFlex(r.FromUID), ctrlActorUID)),
		UIDTo:          firstNonEmptyFlex(normalizeNonZeroFlex(r.UIDTo), dest),
		DestID:         dest,
		ActionType:     r.ActionType,
		Type:           int(r.Type),
		IsGroup:        grp != "",
		TS:             ts,
	}, true
}

func extractControlDeletes(dataBytes []byte, ctrlGroupID, ctrlActorUID, ctrlTargetUID FlexibleString, ctrlTS FlexibleInt64) []WSDeleteWire {
	trimmed := bytes.TrimSpace(dataBytes)
	if len(trimmed) == 0 {
		return nil
	}
	var out []WSDeleteWire
	switch trimmed[0] {
	case '[':
		var items []rawControlDeleteItem
		if json.Unmarshal(trimmed, &items) == nil {
			for _, it := range items {
				if d, ok := it.toWSDelete(ctrlGroupID, ctrlActorUID, ctrlTargetUID, ctrlTS); ok {
					out = append(out, d)
				}
			}
		}
	case '{':
		var item rawControlDeleteItem
		if json.Unmarshal(trimmed, &item) == nil {
			if d, ok := item.toWSDelete(ctrlGroupID, ctrlActorUID, ctrlTargetUID, ctrlTS); ok {
				out = append(out, d)
			}
		}
		var wrapper struct {
			MsgDelIDs []rawControlDeleteItem `json:"msgDelIds"`
			Msgs      []rawControlDeleteItem `json:"msgs"`
			Items     []rawControlDeleteItem `json:"items"`
		}
		if json.Unmarshal(trimmed, &wrapper) == nil {
			for _, list := range [][]rawControlDeleteItem{wrapper.MsgDelIDs, wrapper.Msgs, wrapper.Items} {
				for _, it := range list {
					if d, ok := it.toWSDelete(ctrlGroupID, ctrlActorUID, ctrlTargetUID, ctrlTS); ok {
						out = append(out, d)
					}
				}
			}
		}
	}
	return out
}

// NormalizeGroupEventSubType maps Zalo cmd 601 group event names/codes to the 21 canonical sub-types.
func NormalizeGroupEventSubType(raw string, typeCode int) string {
	if mapped, ok := groupEventAliasMap[strings.ToLower(strings.TrimSpace(raw))]; ok {
		return mapped
	}
	if mapped, ok := groupEventCodeMap[typeCode]; ok {
		return mapped
	}
	return eventCategoryUnknown
}

// NormalizeFriendEventSubType maps Zalo cmd 601 friend event names/codes to the 13 canonical sub-types.
func NormalizeFriendEventSubType(raw string, typeCode int) string {
	if mapped, ok := friendEventAliasMap[strings.ToLower(strings.TrimSpace(raw))]; ok {
		return mapped
	}
	if mapped, ok := friendEventCodeMap[typeCode]; ok {
		return mapped
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func isKnownGroupSubType(s string) bool {
	return NormalizeGroupEventSubType(s, 0) != eventCategoryUnknown
}

func isKnownFriendSubType(s string) bool {
	_, ok := friendEventAliasMap[strings.ToLower(strings.TrimSpace(s))]
	return ok
}

// WSReceiptWire models delivered/seen receipt events (502/522),
// including DeliveredMessage/SeenMessage fields (deliveredUids, seenUids, realMsgId, mSTs).
type WSReceiptWire struct {
	MsgID         FlexibleString   `json:"msgId"`
	RealMsgID     FlexibleString   `json:"realMsgId"`
	UIDFrom       FlexibleString   `json:"uidFrom"`
	IDTo          FlexibleString   `json:"idTo"`
	GroupID       FlexibleString   `json:"groupId"`
	Status        int              `json:"status"`
	Seen          int              `json:"seen"`
	DeliveredUIDs []FlexibleString `json:"deliveredUids"`
	SeenUIDs      []FlexibleString `json:"seenUids"`
	TS            FlexibleInt64    `json:"ts"`
	MSTs          FlexibleInt64    `json:"mSTs"`
}

// WSReactionWire models reaction events (610/611/612).
// Live Zalo frames nest {rMsg:[{gMsgID,cMsgID,msgType}], rIcon, rType, source} inside a
// JSON-encoded "content" string (Zalo reaction wire format); UnmarshalJSONFrom supports both
// nested live content and flat top-level fields.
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

type wsReactionWireRaw struct {
	MsgID    FlexibleString `json:"msgId"`
	CliMsgID FlexibleString `json:"cliMsgId"`
	UIDFrom  FlexibleString `json:"uidFrom"`
	IDTo     FlexibleString `json:"idTo"`
	GroupID  FlexibleString `json:"groupId"`
	Icon     string         `json:"rIcon"`
	RType    int            `json:"rType"`
	TS       FlexibleInt64  `json:"ts"`
	Content  jsontext.Value `json:"content"`
}

// UnmarshalJSONFrom decodes WSReactionWire, unpacking live nested JSON content when present.
func (r *WSReactionWire) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var raw wsReactionWireRaw
	if err := json.UnmarshalDecode(dec, &raw); err != nil {
		return err
	}
	r.MsgID = raw.MsgID
	r.CliMsgID = raw.CliMsgID
	r.UIDFrom = raw.UIDFrom
	r.IDTo = raw.IDTo
	r.GroupID = raw.GroupID
	r.Icon = raw.Icon
	r.RType = raw.RType
	r.TS = raw.TS

	contentBytes := unwrapJSONStringOrObject(raw.Content)
	if len(contentBytes) == 0 || contentBytes[0] != '{' {
		return nil
	}
	var nested struct {
		RMsg []struct {
			GMsgID FlexibleString `json:"gMsgID"`
			CMsgID FlexibleString `json:"cMsgID"`
		} `json:"rMsg"`
		RIcon string `json:"rIcon"`
		RType *int   `json:"rType"`
	}
	if json.Unmarshal(contentBytes, &nested) == nil {
		if r.Icon == "" && nested.RIcon != "" {
			r.Icon = nested.RIcon
		}
		if nested.RType != nil && (r.RType == 0 || raw.Icon == "") {
			r.RType = *nested.RType
		}
		if len(nested.RMsg) > 0 {
			if nested.RMsg[0].GMsgID != "" {
				r.MsgID = nested.RMsg[0].GMsgID
			}
			if nested.RMsg[0].CMsgID != "" {
				r.CliMsgID = nested.RMsg[0].CMsgID
			}
		}
	}
	return nil
}

// WSDeleteWire models a single message-deletion target extracted from a Zalo
// chat.delete control packet (content JSON array/object carrying clientDelMsgId / globalDelMsgId).
type WSDeleteWire struct {
	GlobalDelMsgID FlexibleString `json:"globalDelMsgId"`
	ClientDelMsgID FlexibleString `json:"clientDelMsgId"`
	UIDFrom        FlexibleString `json:"uidFrom"`
	UIDTo          FlexibleString `json:"uidTo"`
	DestID         FlexibleString `json:"destId"`
	ActionType     *int           `json:"actionType,omitempty"`
	Type           int            `json:"type,omitempty"`
	IsGroup        bool           `json:"isGroup,omitempty"`
	TS             FlexibleInt64  `json:"ts,omitempty"`
}

func oldestRawWireMsgID(msgs []WSMessageWire) string {
	var (
		oldestTS int64
		oldestID string
	)
	for _, msg := range msgs {
		id := strings.TrimSpace(string(msg.MsgID))
		if id == "" {
			continue
		}
		ts := int64(msg.TS)
		if oldestID == "" || (ts > 0 && (oldestTS == 0 || ts < oldestTS)) {
			oldestID = id
			oldestTS = ts
		}
	}
	return oldestID
}

func normalizeNonZeroFlex(v FlexibleString) FlexibleString {
	s := strings.TrimSpace(string(v))
	if s == "" || s == "0" {
		return ""
	}
	return FlexibleString(s)
}

func splitControlMessages(
	msgs []WSMessageWire,
	isGroup bool,
	actions []WSActionWire,
	deletes []WSDeleteWire,
	reactions []WSReactionWire,
) ([]WSMessageWire, []WSActionWire, []WSDeleteWire, []WSReactionWire) {
	if len(msgs) == 0 {
		return msgs, actions, deletes, reactions
	}
	kept := msgs[:0]
	for _, msg := range msgs {
		if delItems, ok := extractDeleteMsgTargets(msg, isGroup); ok {
			deletes = append(deletes, delItems...)
			continue
		}
		if undoAct, ok := extractDeleteMsgUndo(msg); ok {
			actions = append(actions, undoAct)
			continue
		}
		if reactItems, ok := extractInlineReactions(msg, isGroup); ok {
			reactions = append(reactions, reactItems...)
			continue
		}
		kept = append(kept, msg)
	}
	return kept, actions, deletes, reactions
}

type rawDeleteWireItem struct {
	GlobalDelMsgID *FlexibleString `json:"globalDelMsgId"`
	ClientDelMsgID *FlexibleString `json:"clientDelMsgId"`
	UIDFrom        FlexibleString  `json:"uidFrom"`
	UIDTo          FlexibleString  `json:"uidTo"`
	DestID         FlexibleString  `json:"destId"`
	ActionType     *int            `json:"actionType"`
	Type           FlexibleInt64   `json:"type"`
}

func (r rawDeleteWireItem) hasDeleteKey() bool {
	return r.GlobalDelMsgID != nil || r.ClientDelMsgID != nil
}

func (r rawDeleteWireItem) toWSDelete(msg WSMessageWire, isGroup bool) (WSDeleteWire, bool) {
	var globalID, cliID FlexibleString
	if r.GlobalDelMsgID != nil {
		globalID = normalizeNonZeroFlex(*r.GlobalDelMsgID)
	}
	if r.ClientDelMsgID != nil {
		cliID = normalizeNonZeroFlex(*r.ClientDelMsgID)
	}
	if globalID == "" && cliID == "" {
		return WSDeleteWire{}, false
	}
	return WSDeleteWire{
		GlobalDelMsgID: globalID,
		ClientDelMsgID: cliID,
		UIDFrom:        firstNonEmptyFlex(normalizeNonZeroFlex(r.UIDFrom), msg.UIDFrom),
		UIDTo:          firstNonEmptyFlex(normalizeNonZeroFlex(r.UIDTo), msg.IDTo),
		DestID:         firstNonEmptyFlex(normalizeNonZeroFlex(r.DestID), firstNonEmptyFlex(normalizeNonZeroFlex(r.UIDTo), msg.IDTo)),
		ActionType:     r.ActionType,
		Type:           int(r.Type),
		IsGroup:        isGroup,
		TS:             msg.TS,
	}, true
}

func extractDeleteMsgTargets(msg WSMessageWire, isGroup bool) ([]WSDeleteWire, bool) {
	mt := strings.ToLower(strings.TrimSpace(msg.MsgType))
	isExplicitDelete := mt == "chat.delete" || mt == "chat.del"

	contentBytes := unwrapJSONStringOrObject(msg.Content)
	if len(contentBytes) == 0 {
		return nil, isExplicitDelete
	}

	switch contentBytes[0] {
	case '[':
		var items []rawDeleteWireItem
		if err := json.Unmarshal(contentBytes, &items); err != nil {
			return nil, isExplicitDelete
		}
		if len(items) == 0 {
			return nil, isExplicitDelete
		}
		allHaveKey := true
		var out []WSDeleteWire
		for _, it := range items {
			if !it.hasDeleteKey() {
				allHaveKey = false
				continue
			}
			if d, ok := it.toWSDelete(msg, isGroup); ok {
				out = append(out, d)
			}
		}
		if isExplicitDelete || allHaveKey {
			return out, true
		}
		return nil, false
	case '{':
		var item rawDeleteWireItem
		if err := json.Unmarshal(contentBytes, &item); err != nil {
			return nil, isExplicitDelete
		}
		if !isExplicitDelete && !item.hasDeleteKey() {
			return nil, false
		}
		if d, ok := item.toWSDelete(msg, isGroup); ok {
			return []WSDeleteWire{d}, true
		}
		return nil, true
	default:
		return nil, isExplicitDelete
	}
}

// UndoPayloadFields holds normalized target identifiers extracted from a Zalo undo/deleteMsg payload.
type UndoPayloadFields struct {
	HasDeleteMsg bool
	GlobalMsgID  string
	CliMsgID     string
	RealMsgID    string
	UIDFrom      string
	IDTo         string
}

type undoTargetWire struct {
	GlobalMsgID FlexibleString `json:"globalMsgId"`
	CliMsgID    FlexibleString `json:"cliMsgId"`
	RealMsgID   FlexibleString `json:"realMsgId"`
	UIDFrom     FlexibleString `json:"uidFrom"`
	SrcID       FlexibleString `json:"srcId"`
	IDTo        FlexibleString `json:"idTo"`
	DestID      FlexibleString `json:"destId"`
}

// ParseUndoPayload extracts and unwraps deleteMsg (object, JSON string, or array)
// alongside top-level globalMsgId/cliMsgId/realMsgId/uidFrom/srcId/idTo/destId fields.
func ParseUndoPayload(raw []byte) (UndoPayloadFields, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return UndoPayloadFields{}, false
	}
	var probe struct {
		DeleteMsg   jsontext.Value `json:"deleteMsg"`
		GlobalMsgID FlexibleString `json:"globalMsgId"`
		CliMsgID    FlexibleString `json:"cliMsgId"`
		RealMsgID   FlexibleString `json:"realMsgId"`
		UIDFrom     FlexibleString `json:"uidFrom"`
		SrcID       FlexibleString `json:"srcId"`
		IDTo        FlexibleString `json:"idTo"`
		DestID      FlexibleString `json:"destId"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return UndoPayloadFields{}, false
	}
	delTrim := bytes.TrimSpace(probe.DeleteMsg)
	hasDeleteMsg := len(delTrim) > 0 &&
		!bytes.Equal(delTrim, []byte("null")) &&
		!bytes.Equal(delTrim, []byte("false")) &&
		!bytes.Equal(delTrim, []byte("0")) &&
		!bytes.Equal(delTrim, []byte(`"0"`)) &&
		!bytes.Equal(delTrim, []byte(`""`))

	var inner undoTargetWire
	if hasDeleteMsg {
		unwrappedDel := unwrapJSONStringOrObject(probe.DeleteMsg)
		if len(unwrappedDel) > 0 {
			switch unwrappedDel[0] {
			case '{':
				_ = json.Unmarshal(unwrappedDel, &inner)
			case '[':
				var arr []undoTargetWire
				if err := json.Unmarshal(unwrappedDel, &arr); err == nil && len(arr) > 0 {
					inner = arr[0]
				}
			}
		}
	}

	globalID := string(firstNonEmptyFlex(normalizeNonZeroFlex(inner.GlobalMsgID), normalizeNonZeroFlex(probe.GlobalMsgID)))
	cliID := string(firstNonEmptyFlex(normalizeNonZeroFlex(inner.CliMsgID), normalizeNonZeroFlex(probe.CliMsgID)))
	realID := string(firstNonEmptyFlex(normalizeNonZeroFlex(inner.RealMsgID), normalizeNonZeroFlex(probe.RealMsgID)))
	uidFrom := string(firstNonEmptyFlex(
		firstNonEmptyFlex(normalizeNonZeroFlex(inner.UIDFrom), normalizeNonZeroFlex(inner.SrcID)),
		firstNonEmptyFlex(normalizeNonZeroFlex(probe.UIDFrom), normalizeNonZeroFlex(probe.SrcID)),
	))
	if uidFrom == "" && (inner.UIDFrom == "0" || probe.UIDFrom == "0") {
		uidFrom = "0"
	}
	idTo := string(firstNonEmptyFlex(
		firstNonEmptyFlex(normalizeNonZeroFlex(inner.IDTo), normalizeNonZeroFlex(inner.DestID)),
		firstNonEmptyFlex(normalizeNonZeroFlex(probe.IDTo), normalizeNonZeroFlex(probe.DestID)),
	))

	return UndoPayloadFields{
		HasDeleteMsg: hasDeleteMsg,
		GlobalMsgID:  globalID,
		CliMsgID:     cliID,
		RealMsgID:    realID,
		UIDFrom:      uidFrom,
		IDTo:         idTo,
	}, true
}

func extractDeleteMsgUndo(msg WSMessageWire) (WSActionWire, bool) {
	isExplicitUndo := strings.EqualFold(strings.TrimSpace(msg.MsgType), actionTypeChatUndo)
	contentBytes := unwrapJSONStringOrObject(msg.Content)
	if len(contentBytes) == 0 || contentBytes[0] != '{' {
		if !isExplicitUndo {
			return WSActionWire{}, false
		}
		return WSActionWire{
			ActionType: actionTypeChatUndo,
			MsgID:      normalizeNonZeroFlex(msg.MsgID),
			CliMsgID:   normalizeNonZeroFlex(msg.CliMsgID),
			RealMsgID:  normalizeNonZeroFlex(msg.RealMsgID),
			UIDFrom:    msg.UIDFrom,
			IDTo:       msg.IDTo,
			TS:         msg.TS,
		}, true
	}
	parsed, ok := ParseUndoPayload(contentBytes)
	if !ok {
		if !isExplicitUndo {
			return WSActionWire{}, false
		}
		return WSActionWire{
			ActionType: actionTypeChatUndo,
			MsgID:      normalizeNonZeroFlex(msg.MsgID),
			CliMsgID:   normalizeNonZeroFlex(msg.CliMsgID),
			RealMsgID:  normalizeNonZeroFlex(msg.RealMsgID),
			UIDFrom:    msg.UIDFrom,
			IDTo:       msg.IDTo,
			TS:         msg.TS,
		}, true
	}
	if !parsed.HasDeleteMsg && !isExplicitUndo {
		return WSActionWire{}, false
	}

	targetMsgID := FlexibleString(parsed.GlobalMsgID)
	targetCliID := FlexibleString(parsed.CliMsgID)
	targetRealID := FlexibleString(parsed.RealMsgID)
	// Never match the control wrapper's own msg.MsgID when an inner/top-level target ID exists.
	if targetMsgID == "" && targetCliID == "" && targetRealID == "" {
		targetMsgID = normalizeNonZeroFlex(msg.MsgID)
		targetCliID = normalizeNonZeroFlex(msg.CliMsgID)
		targetRealID = normalizeNonZeroFlex(msg.RealMsgID)
	}

	uidFrom := FlexibleString(parsed.UIDFrom)
	if uidFrom == "" {
		uidFrom = msg.UIDFrom
	}
	idTo := FlexibleString(parsed.IDTo)
	if idTo == "" {
		idTo = msg.IDTo
	}

	return WSActionWire{
		ActionType: actionTypeChatUndo,
		MsgID:      targetMsgID,
		CliMsgID:   targetCliID,
		RealMsgID:  targetRealID,
		UIDFrom:    uidFrom,
		IDTo:       idTo,
		TS:         msg.TS,
	}, true
}

func extractInlineReactions(msg WSMessageWire, isGroup bool) ([]WSReactionWire, bool) {
	isExplicitReact := strings.EqualFold(strings.TrimSpace(msg.MsgType), "chat.reaction")
	contentBytes := unwrapJSONStringOrObject(msg.Content)
	if len(contentBytes) == 0 || contentBytes[0] != '{' {
		return nil, isExplicitReact
	}
	var nested struct {
		RMsg []struct {
			GMsgID FlexibleString `json:"gMsgID"`
			CMsgID FlexibleString `json:"cMsgID"`
		} `json:"rMsg"`
		RIcon string `json:"rIcon"`
		RType *int   `json:"rType"`
	}
	if err := json.Unmarshal(contentBytes, &nested); err != nil {
		return nil, isExplicitReact
	}
	hasReactShape := len(nested.RMsg) > 0 && (nested.RIcon != "" || nested.RType != nil)
	if !hasReactShape && !isExplicitReact {
		return nil, false
	}
	rType := 0
	if nested.RType != nil {
		rType = *nested.RType
	}
	groupID := FlexibleString("")
	if isGroup {
		groupID = msg.IDTo
	}
	out := make([]WSReactionWire, 0, len(nested.RMsg))
	for _, rm := range nested.RMsg {
		gID := normalizeNonZeroFlex(rm.GMsgID)
		cID := normalizeNonZeroFlex(rm.CMsgID)
		if gID == "" && cID == "" {
			continue
		}
		out = append(out, WSReactionWire{
			MsgID:    gID,
			CliMsgID: cID,
			UIDFrom:  msg.UIDFrom,
			IDTo:     msg.IDTo,
			GroupID:  groupID,
			Icon:     nested.RIcon,
			RType:    rType,
			TS:       msg.TS,
		})
	}
	return out, true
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
