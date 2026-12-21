package wire

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"testing"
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
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != -69 {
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
