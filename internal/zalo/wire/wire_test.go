package wire

import (
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"slices"
	"testing"

	"vazy/internal/zalo/crypto"
)

func TestWSFrameLittleEndianGoldenBytes(t *testing.T) {
	t.Parallel()

	// cmd = 501 (0x01F5) -> Little-Endian bytes [0xF5, 0x01], subCmd = 0x02
	// Proves cmd does NOT overwrite subCmd at byte [3].
	frame := WSFrame{
		Version: 1,
		Cmd:     CmdUserMsg, // 501 = 0x01F5
		SubCmd:  2,
		Body:    []byte(`{"ok":true}`),
	}
	encoded := EncodeWSFrame(frame)

	wantHeader := []byte{0x01, 0xF5, 0x01, 0x02}
	if !bytes.Equal(encoded[:WSHeaderLen], wantHeader) {
		t.Fatalf("encoded header = %x, want %x", encoded[:WSHeaderLen], wantHeader)
	}

	decoded, err := DecodeWSFrame(encoded)
	if err != nil {
		t.Fatalf("DecodeWSFrame failed: %v", err)
	}
	if decoded.Version != 1 || decoded.Cmd != 501 || decoded.SubCmd != 2 || string(decoded.Body) != `{"ok":true}` {
		t.Fatalf("decoded frame mismatch: %+v", decoded)
	}

	// cmd = 3000 (0x0BB8) DuplicateConnection -> [0x01, 0xB8, 0x0B, 0x00]
	dup := EncodeWSFrame(WSFrame{Version: 1, Cmd: CmdDuplicateConn, SubCmd: 0})
	if !bytes.Equal(dup[:WSHeaderLen], []byte{0x01, 0xB8, 0x0B, 0x00}) {
		t.Fatalf("duplicate conn header = %x, want 01b80b00", dup[:WSHeaderLen])
	}

	if _, err := DecodeWSFrame([]byte{0x01, 0x02, 0x03}); !errors.Is(err, ErrInvalidWSFrame) {
		t.Fatalf("expected ErrInvalidWSFrame for short frame, got %v", err)
	}
}

func TestUnwrapEnvelopeDoubleJSONAndDecrypt(t *testing.T) {
	t.Parallel()

	// 1. Double-encoded JSON string inside data
	doubleJSON := []byte(`{"error_code":0,"error_message":"","data":"{\"uid\":\"12345\"}"}`)
	val, err := UnwrapEnvelope(doubleJSON, nil)
	if err != nil {
		t.Fatalf("UnwrapEnvelope doubleJSON failed: %v", err)
	}
	var obj struct {
		UID string `json:"uid"`
	}
	if err := json.Unmarshal(val, &obj); err != nil || obj.UID != "12345" {
		t.Fatalf("got (%+v, %v), want uid=12345", obj, err)
	}

	// 2. Encrypted inner envelope {error_code, error_message, data}
	encrypted := []byte(`{"error_code":0,"error_message":"","data":"CIPHERTEXT"}`)
	val2, err := UnwrapEnvelope(encrypted, func(s string) ([]byte, error) {
		if s != "CIPHERTEXT" {
			t.Fatalf("unexpected ciphertext %q", s)
		}
		return []byte(`{"error_code":0,"error_message":"","data":{"msgId":98765}}`), nil
	})
	if err != nil {
		t.Fatalf("UnwrapEnvelope encrypted failed: %v", err)
	}
	var msg struct {
		MsgID FlexibleString `json:"msgId"`
	}
	if err := json.Unmarshal(val2, &msg); err != nil || msg.MsgID != "98765" {
		t.Fatalf("got (%+v, %v), want msgId=98765", msg, err)
	}

	// 3. Inner non-zero error code fails with *APIError
	_, err = UnwrapEnvelope(encrypted, func(string) ([]byte, error) {
		return []byte(`{"error_code":-69,"error_message":"no more messages","data":null}`), nil
	})
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok || apiErr.Code != -69 {
		t.Fatalf("expected APIError -69, got %v", err)
	}
}

func TestParseServerInfoQuarantinesSetttingsTypo(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"sp_mtn":"1","bkt":"7","setttings":{"enable_sync_v2":true}}`)
	info, err := ParseServerInfo(raw)
	if err != nil {
		t.Fatalf("ParseServerInfo failed: %v", err)
	}
	if info.SPMTN != "1" || info.BKT != "7" {
		t.Fatalf("unexpected sp_mtn/bkt: %+v", info)
	}
	if v, ok := info.Settings["enable_sync_v2"].(bool); !ok || !v {
		t.Fatalf("expected normalized Settings[enable_sync_v2]=true, got %+v", info.Settings)
	}
}

func TestParseLoginInfoMixedServiceMapV3(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
		"uid": 998877,
		"zpw_enk": "enk-abc",
		"zpw_ws": ["wss://ws1.chat.zalo.me/ws"],
		"zpw_service_map_v3": {
			"chat": ["https://tt-chat4-wpa.chat.zalo.me"],
			"profile": "https://tt-profile-wpa.chat.zalo.me",
			"feature_flag": true,
			"nested_meta": {"version": 3}
		}
	}`)
	info, err := ParseLoginInfo(raw)
	if err != nil {
		t.Fatalf("ParseLoginInfo mixed service map failed: %v", err)
	}
	if info.UID != "998877" || info.ZpwEnk != "enk-abc" {
		t.Fatalf("unexpected LoginInfo: %+v", info)
	}
	if got := info.ServiceMapV3["chat"]; len(got) != 1 || got[0] != "https://tt-chat4-wpa.chat.zalo.me" {
		t.Fatalf("chat service map = %v", got)
	}
	if got := info.ServiceMapV3["profile"]; len(got) != 1 || got[0] != "https://tt-profile-wpa.chat.zalo.me" {
		t.Fatalf("profile service map = %v", got)
	}
}

func TestParseServerAndLoginExtendedFields(t *testing.T) {
	t.Parallel()

	srvRaw := []byte(`{
		"sp_mtn": "1",
		"bkt": "9",
		"extra_ver": {"catalog": 7, "quick_msg": 3},
		"setttings": {
			"features": {
				"sharefile": {
					"chunk_size_file": 1048576,
					"max_size_file": 104857600,
					"max_size_photo": 20971520,
					"max_size_video": 52428800,
					"concurrent_count_file": 2
				}
			}
		}
	}`)
	srvInfo, err := ParseServerInfo(srvRaw)
	if err != nil {
		t.Fatalf("ParseServerInfo: %v", err)
	}
	if srvInfo.SharefileSettings.ChunkSizeFile != 1048576 || srvInfo.SharefileSettings.ConcurrentFileCount != 2 ||
		srvInfo.SharefileSettings.MaxSizeFile != 104857600 || srvInfo.SharefileSettings.MaxSizePhoto != 20971520 ||
		srvInfo.SharefileSettings.MaxSizeVideo != 52428800 {
		t.Fatalf("unexpected SharefileSettings: %+v", srvInfo.SharefileSettings)
	}
	if srvInfo.ExtraVer["catalog"] != 7 || srvInfo.ExtraVer["quick_msg"] != 3 {
		t.Fatalf("unexpected ServerInfo.ExtraVer: %+v", srvInfo.ExtraVer)
	}

	loginRaw := []byte(`{
		"uid": 100200,
		"zpw_enk": "enk-1",
		"send2me_id": "cloud-100200",
		"language": "vi",
		"extra_ver": {"phonebook": 11}
	}`)
	loginInfo, err := ParseLoginInfo(loginRaw)
	if err != nil {
		t.Fatalf("ParseLoginInfo: %v", err)
	}
	if loginInfo.Send2MeID != "cloud-100200" || loginInfo.Language != "vi" || loginInfo.ExtraVer["phonebook"] != 11 {
		t.Fatalf("unexpected LoginInfo extended fields: %+v", loginInfo)
	}
}

func TestUnmarshalWSContentUndoExtendedMsgReactionsUnreadCleared(t *testing.T) {
	t.Parallel()

	// 1. 501/521/551 carrying both extended WSMessageWire and chat.undo actions
	mixedRaw := []byte(`{
		"data": {
			"msgs": [{
				"msgId": "m-1",
				"cliMsgId": "c-1",
				"realMsgId": "rm-1",
				"uidFrom": "u1",
				"idTo": "u2",
				"msgType": "webchat",
				"content": "Xin chào",
				"ts": 1700000001000,
				"at": 1700000001234,
				"cmd": 501,
				"st": 1,
				"status": 2,
				"subType": 3,
				"propertyExt": {"color": 1},
				"ttl": 60000
			}],
			"actions": [
				{"actionType": "chat.undo", "msgId": "m-old", "cliMsgId": "c-old", "uidFrom": "u1", "idTo": "u2", "ts": 1700000002000},
				{"act_type": "undo", "data": "{\"msgId\":\"m-old2\",\"cliMsgId\":\"c-old2\",\"uidFrom\":\"u3\",\"idTo\":\"g1\",\"ts\":1700000003000}"}
			]
		}
	}`)
	c, err := UnmarshalWSContent(mixedRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent mixed: %v", err)
	}
	if !c.HasMessages() || len(c.Msgs) != 1 {
		t.Fatalf("expected 1 msg, got %+v", c.Msgs)
	}
	m := c.Msgs[0]
	if m.RealMsgID != "rm-1" || m.At != 1700000001234 || m.Status != 2 || m.SubType != 3 || m.TTL != 60000 || len(m.PropertyExt) == 0 {
		t.Fatalf("unexpected extended WSMessageWire fields: %+v", m)
	}
	undos := c.UndoActions()
	if len(undos) != 2 || undos[0].MsgID != "m-old" || undos[1].MsgID != "m-old2" || undos[1].IDTo != "g1" {
		t.Fatalf("unexpected UndoActions: %+v", undos)
	}

	// 2. 612 live reaction (both nested content JSON and flat fields)
	react612Raw := []byte(`{
		"reacts": [{"msgId": "act-1", "uidFrom": "u1", "idTo": "u2", "content": "{\"rMsg\":[{\"gMsgID\":\"m1\",\"cMsgID\":\"c1\",\"msgType\":1}],\"rIcon\":\"/-heart\",\"rType\":5,\"source\":6}", "ts": 100}],
		"reactGroups": [{"msgId": "act-2", "uidFrom": "u3", "idTo": "g1", "content": "{\"rMsg\":[{\"gMsgID\":\"gm1\",\"cMsgID\":\"gc1\",\"msgType\":1}],\"rIcon\":\"/-strong\",\"rType\":3,\"source\":6}", "ts": 101}]
	}`)
	rc, err := UnmarshalWSContent(react612Raw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent 612: %v", err)
	}
	if len(rc.Reactions) != 2 || rc.Reactions[0].Icon != "/-heart" || rc.Reactions[0].MsgID != "m1" || rc.Reactions[1].GroupID != "g1" || rc.Reactions[1].MsgID != "gm1" {
		t.Fatalf("unexpected 612 reactions: %+v", rc.Reactions)
	}

	// 2b. Live deleteMsg recall embedded inside msgs[]
	delMsgRaw := []byte(`{
		"data": {
			"msgs": [
				{"msgId": "m-keep", "uidFrom": "u1", "idTo": "u2", "content": "hello", "ts": 200},
				{"msgId": "m-del-ev", "uidFrom": "u1", "idTo": "u2", "content": {"deleteMsg": 1, "globalMsgId": "m-target", "cliMsgId": "c-target"}, "ts": 201}
			]
		}
	}`)
	dc, err := UnmarshalWSContent(delMsgRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent deleteMsg: %v", err)
	}
	if len(dc.Msgs) != 1 || dc.Msgs[0].MsgID != "m-keep" {
		t.Fatalf("expected deleteMsg stripped from Msgs, got %+v", dc.Msgs)
	}
	if len(dc.UndoActions()) != 1 || dc.UndoActions()[0].MsgID != "m-target" || dc.UndoActions()[0].CliMsgID != "c-target" {
		t.Fatalf("expected extracted deleteMsg undo action, got %+v", dc.UndoActions())
	}

	// 2b-ii. chat.delete JSON array (raw, quoted string, delete-for-me with globalDelMsgId=0, and control-only pagination cursor)
	chatDeleteRaw := []byte(`{
		"data": {
			"msgs": [
				{"msgId": "m-keep-arr", "uidFrom": "u1", "idTo": "u2", "msgType": "webchat", "content": "[{\"id\":1,\"name\":\"ok\"}]", "ts": 200},
				{"msgId": "m-del-1", "uidFrom": "0", "idTo": "7554929055311308145", "msgType": "chat.delete", "content": [{"type":1,"uidFrom":2058717719056980795,"uidTo":7554929055311308145,"clientDelMsgId":1797836404366,"globalDelMsgId":8622203184302}], "ts": 201},
				{"msgId": "m-del-2", "uidFrom": "0", "idTo": "765971557610534537", "msgType": "webchat", "content": "[{\"actionType\":0,\"uidFrom\":830005684324635308,\"destId\":765971557610534537,\"globalDelMsgId\":0,\"uidTo\":765971557610534537,\"clientDelMsgId\":1729569936744,\"type\":3}]", "ts": 202},
				{"msgId": "m-react-inline", "uidFrom": "u1", "idTo": "u2", "msgType": "chat.reaction", "content": "{\"rMsg\":[{\"gMsgID\":\"m-r1\",\"cMsgID\":\"c-r1\"}],\"rIcon\":\"/-heart\",\"rType\":5}", "ts": 203}
			]
		}
	}`)
	cd, err := UnmarshalWSContent(chatDeleteRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent chat.delete: %v", err)
	}
	if len(cd.Msgs) != 1 || cd.Msgs[0].MsgID != "m-keep-arr" {
		t.Fatalf("expected only arbitrary human JSON array kept in Msgs, got %+v", cd.Msgs)
	}
	if len(cd.Deletes) != 2 {
		t.Fatalf("expected 2 extracted chat.delete targets, got %+v", cd.Deletes)
	}
	if cd.Deletes[0].GlobalDelMsgID != "8622203184302" || cd.Deletes[0].ClientDelMsgID != "1797836404366" {
		t.Fatalf("unexpected first delete target: %+v", cd.Deletes[0])
	}
	if cd.Deletes[1].GlobalDelMsgID != "" || cd.Deletes[1].ClientDelMsgID != "1729569936744" || cd.Deletes[1].ActionType == nil || *cd.Deletes[1].ActionType != 0 {
		t.Fatalf("unexpected second delete target: %+v", cd.Deletes[1])
	}
	if len(cd.Reactions) != 1 || cd.Reactions[0].MsgID != "m-r1" || cd.Reactions[0].Icon != "/-heart" {
		t.Fatalf("expected inline chat.reaction extracted, got %+v", cd.Reactions)
	}

	// Control-only old_messages page preserves OldestRawUserMsgID for pagination.
	ctrlOnlyRaw := []byte(`{"data":{"msgs":[{"msgId":"m-only-ctrl","uidFrom":"0","idTo":"u2","msgType":"chat.delete","content":[{"type":1,"clientDelMsgId":111,"globalDelMsgId":222}],"ts":150}]}}`)
	co, err := UnmarshalWSContent(ctrlOnlyRaw)
	if err != nil || co.HasMessages() || !co.HasDeletes() || co.OldestRawUserMsgID != "m-only-ctrl" {
		t.Fatalf("control-only page mismatch: err=%v co=%+v", err, co)
	}

	// 2c. cmd 601 file_done & transfer_sync2 controls
	ctrlRaw := []byte(`{
		"controls": [
			{"content": {"act_type": "file_done", "fileId": "f-99", "data": {"url": "https://cdn/file.pdf"}}},
			{"content": {"act_type": "transfer_sync2", "act": "chunk_ready", "data": "{\"cursor\":\"c1\"}"}}
		]
	}`)
	cc, err := UnmarshalWSContent(ctrlRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent controls: %v", err)
	}
	if len(cc.Controls) != 2 || cc.Controls[0].EventCategory != "upload_attachment" || cc.Controls[0].FileURL != "https://cdn/file.pdf" || cc.Controls[1].EventCategory != "sync_event" {
		t.Fatalf("unexpected cmd 601 controls: %+v", cc.Controls)
	}

	// 3. 504/524 unread_cleared
	ucRaw := []byte(`{"error_code":0,"data":{"threadId":"u99","ts":1700000005000}}`)
	uc, err := UnmarshalWSContent(ucRaw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent 504: %v", err)
	}
	if len(uc.UnreadCleared) != 1 || uc.UnreadCleared[0].ThreadID != "u99" || uc.UnreadCleared[0].TS != 1700000005000 {
		t.Fatalf("unexpected UnreadCleared: %+v", uc.UnreadCleared)
	}
}

func TestUnmarshalWSContentCmd601ControlsAndAllSubTypes(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
		"controls": [
			{"content": "{\"act_type\":\"file\",\"data\":\"{\\\"clientFileId\\\":\\\"cf-77\\\",\\\"fileId\\\":\\\"f-88\\\",\\\"fileUrl\\\":\\\"https://cdn.zalo.me/doc.pdf\\\"}\"}"},
			{"content": {"act_type": "group", "act": "join", "data": {"groupId": "g1", "actorUid": "u1", "targetUids": ["u2", "u3"], "ts": 500}}},
			{"content": {"act_type": "friend", "act": "seen_friend_req", "data": {"uid": "u5", "ts": 501}}},
			{"content": {"act_type": "sync_event", "act": "sync", "data": {"ts": 502}}}
		]
	}`)
	c, err := UnmarshalWSContent(raw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent 601: %v", err)
	}
	if len(c.Controls) != 4 {
		t.Fatalf("got %d controls, want 4", len(c.Controls))
	}
	if c.Controls[0].EventCategory != "upload_attachment" || c.Controls[0].ClientFileID != "cf-77" || c.Controls[0].FileID != "f-88" || c.Controls[0].FileURL != "https://cdn.zalo.me/doc.pdf" {
		t.Fatalf("control[0] upload_attachment mismatch: %+v", c.Controls[0])
	}
	if c.Controls[1].EventCategory != "group_event" || c.Controls[1].SubType != "join" || c.Controls[1].GroupID != "g1" || len(c.Controls[1].TargetUIDs) != 2 {
		t.Fatalf("control[1] group_event mismatch: %+v", c.Controls[1])
	}
	if c.Controls[2].EventCategory != "friend_event" || c.Controls[2].SubType != "seen_friend_req" || c.Controls[2].TargetUID != "u5" {
		t.Fatalf("control[2] friend_event mismatch: %+v", c.Controls[2])
	}
	if c.Controls[3].EventCategory != "sync_event" {
		t.Fatalf("control[3] sync_event mismatch: %+v", c.Controls[3])
	}

	// Verify all 21 group_event sub-types and 13 friend_event sub-types normalize deterministically.
	groupSubTypes := []string{
		"join", "leave", "remove_member", "add_admin", "remove_admin", "new_link",
		"update_setting", "update", "update_avatar", "join_request", "pin_topic",
		"update_topic", "remove_topic", "board_poll", "remind_topic", "accept_remind",
		"reject_remind", "block_member", "unblock_member", "disperse", "unknown",
	}
	for _, st := range groupSubTypes {
		if got := NormalizeGroupEventSubType(st, 0); got != st {
			t.Errorf("NormalizeGroupEventSubType(%q) = %q", st, got)
		}
	}
	friendSubTypes := []string{
		"add", "remove", "request", "undo_request", "reject_request", "seen_friend_req",
		"block", "unblock", "block_call", "unblock_call", "pin_unpin", "pin_create", "alias",
	}
	for _, st := range friendSubTypes {
		if got := NormalizeFriendEventSubType(st, 0); got != st {
			t.Errorf("NormalizeFriendEventSubType(%q) = %q", st, got)
		}
	}
}

func TestWSEncryptModes0To3GoldenVectors(t *testing.T) {
	t.Parallel()

	key := []byte("0123456789abcdef0123456789abcdef")
	keyB64 := base64.StdEncoding.EncodeToString(key)
	plain := []byte(`{"msgs":[{"msgId":"gv-1","content":"ok"}]}`)

	// Mode 0: raw UTF-8 JSON
	out0, err := crypto.DecryptWSFrame(keyB64, 0, string(plain))
	if err != nil || !bytes.Equal(out0, plain) {
		t.Fatalf("mode 0 failed: out=%q err=%v", out0, err)
	}

	// Mode 1: Base64 + zlib
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(plain)
	_ = zw.Close()
	out1, err := crypto.DecryptWSFrame(keyB64, 1, base64.StdEncoding.EncodeToString(zbuf.Bytes()))
	if err != nil || !bytes.Equal(out1, plain) {
		t.Fatalf("mode 1 failed: out=%q err=%v", out1, err)
	}

	// Mode 2: 16B nonce + 16B AAD AES-GCM + zlib
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCMWithNonceSize(block, 16)
	nonce := []byte("0123456789abcdef")
	aad := []byte("fedcba9876543210")
	ct2 := gcm.Seal(nil, nonce, zbuf.Bytes(), aad) // #nosec G407 -- deterministic test nonce
	raw2 := append(append(append([]byte(nil), nonce...), aad...), ct2...)
	out2, err := crypto.DecryptWSFrame(keyB64, 2, base64.StdEncoding.EncodeToString(raw2))
	if err != nil || !bytes.Equal(out2, plain) {
		t.Fatalf("mode 2 failed: out=%q err=%v", out2, err)
	}

	// Mode 3: 16B nonce + 16B AAD AES-GCM
	ct3 := gcm.Seal(nil, nonce, plain, aad) // #nosec G407 -- deterministic test nonce
	raw3 := append(append(append([]byte(nil), nonce...), aad...), ct3...)
	out3, err := crypto.DecryptWSFrame(keyB64, 3, base64.StdEncoding.EncodeToString(raw3))
	if err != nil || !bytes.Equal(out3, plain) {
		t.Fatalf("mode 3 failed: out=%q err=%v", out3, err)
	}
}

func TestUnmarshalWSContentCmd601FriendEvents(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
		"controls": [
			{"content": {"act_type": "fr", "act": "req_v2", "data": "{\"toUid\":\"uid-self\",\"fromUid\":\"stranger-9\",\"src\":30,\"message\":\"Xin chao\"}", "ts": 1001}},
			{"content": {"act_type": "fr", "act": "undo_req", "data": {"fromUid": "stranger-9", "toUid": "uid-self"}, "ts": 1002}},
			{"content": {"act_type": "fr", "act": "reject", "data": {"fromUid": "stranger-9", "toUid": "uid-self"}, "ts": 1003}},
			{"content": {"act_type": "fr", "act": "seen_fr_req", "data": ["u1", "u2"], "ts": 1004}},
			{"content": {"act_type": "fr", "act": "add", "data": "\"u9\"", "ts": 1005}}
		]
	}`)
	c, err := UnmarshalWSContent(raw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent: %v", err)
	}
	if len(c.Controls) != 5 {
		t.Fatalf("got %d controls, want 5", len(c.Controls))
	}

	req := c.Controls[0]
	if req.EventCategory != "friend_event" || req.SubType != FriendSubTypeRequest || req.ActorUID != "stranger-9" || req.TargetUID != "uid-self" || !req.RawData.IsValid() {
		t.Fatalf("req_v2 control mismatch: %+v", req)
	}
	undo := c.Controls[1]
	if undo.EventCategory != "friend_event" || undo.SubType != FriendSubTypeUndoRequest || undo.ActorUID != "stranger-9" || undo.TargetUID != "uid-self" {
		t.Fatalf("undo_req control mismatch: %+v", undo)
	}
	rej := c.Controls[2]
	if rej.EventCategory != "friend_event" || rej.SubType != FriendSubTypeRejectRequest || rej.ActorUID != "stranger-9" || rej.TargetUID != "uid-self" {
		t.Fatalf("reject control mismatch: %+v", rej)
	}
	seen := c.Controls[3]
	if seen.EventCategory != "friend_event" || seen.SubType != FriendSubTypeSeenFriendReq || !slices.Equal(seen.TargetUIDs, []string{"u1", "u2"}) {
		t.Fatalf("seen_fr_req control mismatch: %+v", seen)
	}
	add := c.Controls[4]
	if add.EventCategory != "friend_event" || add.SubType != FriendSubTypeAdd || add.TargetUID != "u9" || !add.RawData.IsValid() {
		t.Fatalf("add control mismatch: %+v", add)
	}
}

func TestParseLoginInfoZpwKTAndAuthEndTS(t *testing.T) {
	t.Parallel()

	// Normal seconds in settings.authen.end_ts
	rawSec := []byte(`{
		"uid": "101",
		"zpw_enk": "enk-sec",
		"zpw_kt": "kt-token-1",
		"settings": {"authen": {"end_ts": 1760000000}}
	}`)
	infoSec, err := ParseLoginInfo(rawSec)
	if err != nil {
		t.Fatalf("ParseLoginInfo sec: %v", err)
	}
	if infoSec.ZpwKT != "kt-token-1" || infoSec.AuthEndTS != 1760000000 {
		t.Fatalf("unexpected LoginInfo sec: %+v", infoSec)
	}

	// Typo "setttings" and millisecond timestamp (> 1e12) normalized to seconds
	rawMs := []byte(`{
		"uid": "102",
		"zpw_enk": "enk-ms",
		"zpw_kt": "kt-token-2",
		"setttings": {"authen": {"end_ts": 1760001234000}}
	}`)
	infoMs, err := ParseLoginInfo(rawMs)
	if err != nil {
		t.Fatalf("ParseLoginInfo ms: %v", err)
	}
	if infoMs.ZpwKT != "kt-token-2" || infoMs.AuthEndTS != 1760001234 {
		t.Fatalf("unexpected LoginInfo ms: %+v", infoMs)
	}
}

func TestWSControlWireExtendedGroupAndDeleteControls(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
		"controls": [
			{"content": {"act_type": "group", "act": "transfer_owner", "data": {"groupId": "g10", "sourceId": "owner-1", "updateMembers": [{"id": "member-2", "dName": "Minh"}], "ts": 100}}},
			{"content": {"act_type": "group", "subType": 2, "data": {"groupId": "g10", "actorUid": "u5", "silent": 1, "ts": 101}}},
			{"content": {"act_type": "group", "act": "new_pin_topic", "data": {"groupId": "g10"}}},
			{"content": {"act_type": "group", "act": "update_pin_topic", "data": {"groupId": "g10"}}},
			{"content": {"act_type": "group", "act": "reorder_pin_topic", "data": {"groupId": "g10"}}},
			{"content": {"act_type": "group", "act": "unpin_topic", "data": {"groupId": "g10"}}},
			{"content": {"act_type": "group", "act": "update_board", "data": {"groupId": "g10"}}},
			{"content": {"act_type": "group", "act": "remove_board", "data": {"groupId": "g10"}}},
			{"content": {"act_type": "del_msg", "data": [{"globalDelMsgId": "9001", "clientDelMsgId": "8001", "destId": "u2", "uidFrom": "u1"}]}}
		]
	}`)
	c, err := UnmarshalWSContent(raw)
	if err != nil {
		t.Fatalf("UnmarshalWSContent: %v", err)
	}
	if len(c.Controls) != 9 {
		t.Fatalf("got %d controls, want 9", len(c.Controls))
	}

	c0 := c.Controls[0]
	if c0.EventCategory != "group_event" || c0.SubType != GroupSubTypeChangeOwner || c0.ActorUID != "owner-1" || c0.SourceID != "owner-1" || c0.TargetNames["member-2"] != "Minh" {
		t.Fatalf("change_owner control mismatch: %+v", c0)
	}

	c1 := c.Controls[1]
	if c1.SubType != GroupSubTypeLeave || c1.SubTypeRaw != "2" || c1.SubTypeCode != 2 || !c1.Silent {
		t.Fatalf("numeric silent leave control mismatch: %+v", c1)
	}

	wantSubTypes := []string{
		GroupSubTypePinTopic,
		GroupSubTypePinTopic,
		GroupSubTypePinTopic,
		GroupSubTypeRemoveTopic,
		GroupSubTypeUpdateTopic,
		GroupSubTypeRemoveTopic,
	}
	for i, want := range wantSubTypes {
		if got := c.Controls[2+i].SubType; got != want {
			t.Errorf("control[%d].SubType = %q, want %q", 2+i, got, want)
		}
	}

	cDel := c.Controls[8]
	if cDel.EventCategory != "delete_msg" || len(cDel.Deletes) != 1 || cDel.Deletes[0].GlobalDelMsgID != "9001" || cDel.Deletes[0].ClientDelMsgID != "8001" {
		t.Fatalf("del_msg control mismatch: %+v", cDel)
	}
}
