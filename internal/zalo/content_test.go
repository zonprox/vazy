package zalo

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"vazy/internal/logging"
	"vazy/internal/zalo/antiban"
	"vazy/internal/zalo/api"
	"vazy/internal/zalo/auth"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

func TestParseWireContentRichMediaAndPlainText(t *testing.T) {
	t.Parallel()

	// Exact Zalo photo JSON payload reported in production (captionless photo with nested params).
	rawPhoto := `{"title":"","description":"","href":"https://photo-stal-11.zdn.vn/gr/8b6c85fe6966c4389d77/1WUpul05sMtvbMo8DvAVWk4eUUuR9WccMz7C3tQbTtZLOszyAcQQQK50zkyrZHTiqCU.jpg","thumb":"https://photo-stal-11.zdn.vn/gr/8b6c85fe6966c4389d77/1WUpul05sMtvbMo8DvAVWk4eUUuR9WccMz7C3tQbTtZLOszyAcQQQK50zkyrZHTiqCU.jpg","childnumber":0,"action":"","params":"{\"width\":459,\"height\":459,\"is_group_layout\":0,\"contentId\":\"d4a96a4e4b113e273b0fec0905edcf44\",\"is_original\":0}","type":""}`

	text, atts := ParseWireContent("", []byte(rawPhoto))
	if text != "" {
		t.Fatalf("expected empty text for captionless photo, got %q", text)
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}
	if atts[0].Type != "image" || atts[0].Width != 459 || atts[0].Height != 459 {
		t.Fatalf("unexpected attachment: %+v", atts[0])
	}
	if preview := FormatContentPreview(text, atts); preview != "[Photo]" {
		t.Fatalf("FormatContentPreview = %q, want [Photo]", preview)
	}

	// Double-encoded JSON string form (as stored/forwarded by Sync v2 or Cloud History).
	quotedPhoto := `"` + `{\"title\":\"Check photo\",\"description\":\"\",\"href\":\"https://photo-stal-11.zdn.vn/gr/test.jpg\",\"thumb\":\"https://photo-stal-11.zdn.vn/gr/test.jpg\",\"params\":\"{\\\"width\\\":640,\\\"height\\\":480}\"}` + `"`
	text2, atts2 := ParseWireContent("text", []byte(quotedPhoto))
	if text2 != "Check photo" || len(atts2) != 1 || atts2[0].Type != "image" || atts2[0].Width != 640 {
		t.Fatalf("quoted photo parse failed: text=%q atts=%+v", text2, atts2)
	}

	// Plain text and arbitrary non-Zalo JSON typed by a human must be preserved verbatim.
	plain, plainAtts := ParseWireContent("webchat", []byte(`"Xin chào anh!"`))
	if plain != "Xin chào anh!" || len(plainAtts) != 0 {
		t.Fatalf("plain text mismatch: %q %+v", plain, plainAtts)
	}
	userJSON, userAtts := ParseWireContent("webchat", []byte(`{"status":502,"error":"upstream timeout"}`))
	if userJSON != `{"status":502,"error":"upstream timeout"}` || len(userAtts) != 0 {
		t.Fatalf("arbitrary user JSON should be preserved, got %q %+v", userJSON, userAtts)
	}
}

func makeSyntheticPreKeySignalB64(counter uint8) string {
	ratchetKey := append([]byte{0x05}, make([]byte, 32)...)
	ratchetKey[1] = 0x11
	ratchetKey[32] = counter + 1

	innerBody := protowire.AppendTag(nil, 1, protowire.BytesType)
	innerBody = protowire.AppendBytes(innerBody, ratchetKey)
	innerBody = protowire.AppendTag(innerBody, 2, protowire.VarintType)
	innerBody = protowire.AppendVarint(innerBody, uint64(counter))
	innerBody = protowire.AppendTag(innerBody, 3, protowire.VarintType)
	innerBody = protowire.AppendVarint(innerBody, 0)
	innerBody = protowire.AppendTag(innerBody, 4, protowire.BytesType)
	innerBody = protowire.AppendBytes(innerBody, make([]byte, 32))
	innerMsg := append([]byte{0x33}, innerBody...)
	innerMsg = append(innerMsg, make([]byte, 8)...) // 8B MAC

	baseKey := append([]byte{0x05}, make([]byte, 32)...)
	baseKey[1] = 0x22
	identityKey := append([]byte{0x05}, make([]byte, 32)...)
	identityKey[1] = 0x33

	preBody := protowire.AppendTag(nil, 5, protowire.VarintType)
	preBody = protowire.AppendVarint(preBody, 1701)
	preBody = protowire.AppendTag(preBody, 1, protowire.VarintType)
	preBody = protowire.AppendVarint(preBody, 42)
	preBody = protowire.AppendTag(preBody, 6, protowire.VarintType)
	preBody = protowire.AppendVarint(preBody, 7)
	preBody = protowire.AppendTag(preBody, 2, protowire.BytesType)
	preBody = protowire.AppendBytes(preBody, baseKey)
	preBody = protowire.AppendTag(preBody, 3, protowire.BytesType)
	preBody = protowire.AppendBytes(preBody, identityKey)
	preBody = protowire.AppendTag(preBody, 4, protowire.BytesType)
	preBody = protowire.AppendBytes(preBody, innerMsg)

	frame := append([]byte{0x03, 0x33}, preBody...)
	return base64.StdEncoding.EncodeToString(frame)
}

func TestIsEncryptedE2EEPayloadAndParseWireContentFull(t *testing.T) {
	t.Parallel()

	// 1. Signal PreKeySignalMessage (0x03 0x33, "AzM...") envelope.
	samplePreKey := makeSyntheticPreKeySignalB64(80)
	if !IsEncryptedE2EEPayload(samplePreKey) {
		t.Fatalf("expected 0x03 0x33 PreKeySignalMessage to be detected as E2EE")
	}
	if text, atts, enc := ParseWireContentFull("webchat", []byte(`"`+samplePreKey+`"`)); !enc || text != "" || len(atts) != 0 {
		t.Fatalf("ParseWireContentFull(samplePreKey) = (%q, %+v, %v), want empty encrypted", text, atts, enc)
	}

	// Bare Signal PreKeySignalMessage without leading 0x03 Zalo envelope byte.
	rawPreKeyBytes, err := base64.StdEncoding.DecodeString(samplePreKey)
	if err != nil {
		t.Fatalf("decode samplePreKey: %v", err)
	}
	if !IsEncryptedE2EEPayload(base64.StdEncoding.EncodeToString(rawPreKeyBytes[1:])) {
		t.Fatalf("expected bare 0x33 PreKeySignalMessage to be detected as E2EE")
	}
	// Legacy 0x01 wrapped PreKeySignalMessage.
	legacyPreKey := append([]byte{0x01}, rawPreKeyBytes[1:]...)
	if !IsEncryptedE2EEPayload(base64.StdEncoding.EncodeToString(legacyPreKey)) {
		t.Fatalf("expected 0x01-wrapped PreKeySignalMessage to be detected as E2EE")
	}

	// 2. Real Zalo Signal WhisperMessage v3.3 payload (0x02 0x33 "AjM...").
	whisper := "AjMKIQUAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAhAAGAAiIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAMjM0NTY3ODk="
	if !IsEncryptedE2EEPayload(whisper) {
		t.Fatalf("expected WhisperMessage payload to be detected as E2EE")
	}
	text, atts, enc := ParseWireContentFull("webchat", []byte(`"`+whisper+`"`))
	if !enc || text != "" || len(atts) != 0 {
		t.Fatalf("ParseWireContentFull(whisper) = (%q, %+v, %v), want empty encrypted", text, atts, enc)
	}

	// Standard Signal WhisperMessage v3.3 without Zalo 0x02 envelope byte.
	stdWhisper := "MwohBQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACEAAYACIgAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAyMzQ1Njc4OQ=="
	if !IsEncryptedE2EEPayload(stdWhisper) {
		t.Fatalf("expected standard WhisperMessage payload to be detected as E2EE")
	}

	// 3. Group E2EE Signal SenderKeyMessage (0x04 0x33 + protobuf + 64B Ed25519 signature).
	skBody := protowire.AppendTag(nil, 1, protowire.VarintType)
	skBody = protowire.AppendVarint(skBody, 42)
	skBody = protowire.AppendTag(skBody, 2, protowire.VarintType)
	skBody = protowire.AppendVarint(skBody, 7)
	skBody = protowire.AppendTag(skBody, 3, protowire.BytesType)
	skBody = protowire.AppendBytes(skBody, make([]byte, 32))
	skFrame := append([]byte{0x04, 0x33}, skBody...)
	skFrame = append(skFrame, make([]byte, 64)...)
	if !IsEncryptedE2EEPayload(base64.StdEncoding.EncodeToString(skFrame)) {
		t.Fatalf("expected Group E2EE SenderKeyMessage (0x04 0x33) to be detected as E2EE")
	}

	// 4. Group E2EE Signal SenderKeyDistributionMessage (0x05 0x33 + protobuf with 32B chainKey + 33B Curve25519 key).
	sigKey := append([]byte{0x05}, make([]byte, 32)...)
	skdBody := protowire.AppendTag(nil, 1, protowire.VarintType)
	skdBody = protowire.AppendVarint(skdBody, 42)
	skdBody = protowire.AppendTag(skdBody, 2, protowire.VarintType)
	skdBody = protowire.AppendVarint(skdBody, 0)
	skdBody = protowire.AppendTag(skdBody, 3, protowire.BytesType)
	skdBody = protowire.AppendBytes(skdBody, make([]byte, 32))
	skdBody = protowire.AppendTag(skdBody, 4, protowire.BytesType)
	skdBody = protowire.AppendBytes(skdBody, sigKey)
	skdFrame := append([]byte{0x05, 0x33}, skdBody...)
	if !IsEncryptedE2EEPayload(base64.StdEncoding.EncodeToString(skdFrame)) {
		t.Fatalf("expected Group E2EE SenderKeyDistributionMessage (0x05 0x33) to be detected as E2EE")
	}

	// 5. Explicit msg_type variants (both e2e and e2ee).
	for _, mt := range []string{"e2e", "e2ee", "chat.e2e", "chat.e2ee", "group.e2e", "chat_e2e", "chat.encrypted"} {
		text2, atts2, enc2 := ParseWireContentFull(mt, []byte("opaque"))
		if !enc2 || text2 != "" || len(atts2) != 0 {
			t.Fatalf("ParseWireContentFull(%q) = (%q, %+v, %v)", mt, text2, atts2, enc2)
		}
	}

	// 6. SanitizeQuoteText handles E2EE ciphertext, raw media JSON, and normal text.
	if qt, qEnc := SanitizeQuoteText(samplePreKey); !qEnc || qt != "" {
		t.Fatalf("SanitizeQuoteText(samplePreKey) = (%q, %v), want empty encrypted", qt, qEnc)
	}
	if qt, qEnc := SanitizeQuoteText(`{"title":"","href":"https://photo-stal-11.zdn.vn/gr/a.jpg","thumb":"https://photo-stal-11.zdn.vn/gr/a.jpg"}`); qEnc || qt != "[Photo]" {
		t.Fatalf("SanitizeQuoteText(photo JSON) = (%q, %v), want ([Photo], false)", qt, qEnc)
	}
	if qt, qEnc := SanitizeQuoteText("Normal quoted text"); qEnc || qt != "Normal quoted text" {
		t.Fatalf("SanitizeQuoteText(plain) = (%q, %v)", qt, qEnc)
	}

	// 7. False-positive checks: normal text, long URLs, long Base64 strings, corrupt 0x03 0x33 junk.
	corruptPrefix := append([]byte{0x03, 0x33}, []byte("not-a-valid-signal-protobuf-payload-at-all-1234567890")...)
	nonEncrypted := []string{
		"Hello world!",
		"Xin chào anh, đây là một tin nhắn rất dài bằng tiếng Việt để kiểm tra không nhận nhầm.",
		"https://photo-stal-11.zdn.vn/gr/8b6c85fe6966c4389d77/1WUpul05sMtvbMo8DvAVWk4eUUuR9WccMz7C3tQbTtZLOszyAcQQQK50zkyrZHTiqCU.jpg",
		"VGhpcyBpcyBhIHJlZ3VsYXIgYmFzZTY0IHN0cmluZyB0aGF0IGlzIGxvbmcgZW5vdWdoIGJ1dCBub3QgU2lnbmFsIGVuY3J5cHRlZCBkYXRhLg==",
		base64.StdEncoding.EncodeToString(corruptPrefix),
		"short",
	}
	for _, sample := range nonEncrypted {
		if IsEncryptedE2EEPayload(sample) {
			t.Fatalf("false positive E2EE detection for %q", sample)
		}
	}
}

func TestParseControlMessageAndStringifiedMediaNumbers(t *testing.T) {
	t.Parallel()

	// 1. Exact production chat.delete JSON array reported by user (raw and JSON-quoted).
	const prodDelete = `[{"type":1,"uidFrom":2058717719056980795,"uidTo":7554929055311308145,"clientDelMsgId":1797836404366,"globalDelMsgId":8622203184302}]`
	ctrl, ok := ParseControlMessage("chat.delete", []byte(prodDelete))
	if !ok || ctrl.Kind != ControlKindDelete || len(ctrl.DeleteTargets) != 1 {
		t.Fatalf("ParseControlMessage(prodDelete) = (%+v, %v)", ctrl, ok)
	}
	if ctrl.DeleteTargets[0].GlobalMsgID != "8622203184302" || ctrl.DeleteTargets[0].CliMsgID != "1797836404366" {
		t.Fatalf("unexpected delete target: %+v", ctrl.DeleteTargets[0])
	}
	// Also detected when msgType is missing/generic (e.g. Sync v2 or legacy DB rows).
	if !IsControlMessage("webchat", prodDelete) || !IsControlMessage("", `"`+`[{\"type\":1,\"uidFrom\":2058717719056980795,\"uidTo\":7554929055311308145,\"clientDelMsgId\":1797836404366,\"globalDelMsgId\":8622203184302}]`+`"`) {
		t.Fatal("expected prodDelete (raw and quoted) to be detected as control message regardless of msgType")
	}
	if text, atts, enc := ParseWireContentFull("webchat", []byte(prodDelete)); text != "" || len(atts) != 0 || enc {
		t.Fatalf("ParseWireContentFull(prodDelete) must clear text, got (%q, %+v, %v)", text, atts, enc)
	}
	if qt, qEnc := SanitizeQuoteText(prodDelete); qt != "" || qEnc {
		t.Fatalf("SanitizeQuoteText(prodDelete) = (%q, %v), want empty", qt, qEnc)
	}

	// 2. Delete-for-me with actionType=0 and globalDelMsgId=0.
	const delOnlyMe = `[{"actionType":0,"uidFrom":830005684324635308,"destId":765971557610534537,"globalDelMsgId":0,"uidTo":765971557610534537,"clientDelMsgId":1729569936744,"type":3}]`
	ctrl2, ok2 := ParseControlMessage("chat.delete", []byte(delOnlyMe))
	if !ok2 || ctrl2.Kind != ControlKindDelete || len(ctrl2.DeleteTargets) != 1 || ctrl2.DeleteTargets[0].GlobalMsgID != "" || ctrl2.DeleteTargets[0].CliMsgID != "1729569936744" {
		t.Fatalf("unexpected delOnlyMe parse: (%+v, %v)", ctrl2, ok2)
	}

	// 3. chat.undo and inline chat.reaction control packets.
	if ctrlUndo, ok := ParseControlMessage("webchat", []byte(`{"deleteMsg":0,"globalMsgId":"555","cliMsgId":"666"}`)); !ok || ctrlUndo.Kind != ControlKindUndo || ctrlUndo.UndoMsgID != "555" || ctrlUndo.UndoCliMsgID != "666" {
		t.Fatalf("unexpected undo parse: (%+v, %v)", ctrlUndo, ok)
	}
	if ctrlReact, ok := ParseControlMessage("webchat", []byte(`{"rMsg":[{"gMsgID":"777","cMsgID":"888"}],"rIcon":"/-heart","rType":5}`)); !ok || ctrlReact.Kind != ControlKindReaction || ctrlReact.ReactIcon != "/-heart" || len(ctrlReact.ReactTargets) != 1 {
		t.Fatalf("unexpected reaction parse: (%+v, %v)", ctrlReact, ok)
	}

	// 4. Stringified numeric fields in Zalo media & sticker JSON must NOT fail json.Unmarshal.
	strNumFile := `{"title":"report.pdf","href":"https://f10-zpg-r.zdn.vn/file/report.pdf","params":"{\"fileSize\":\"1048576\",\"width\":\"640\",\"height\":\"480\"}","childnumber":"0","fileSize":"1048576"}`
	ftext, fatts := ParseWireContent("share.file", []byte(strNumFile))
	if ftext != "" || len(fatts) != 1 || fatts[0].Type != "file" || fatts[0].FileSize != 1048576 || fatts[0].FileName != "report.pdf" {
		t.Fatalf("stringified-number file parse failed: text=%q atts=%+v", ftext, fatts)
	}
	strSticker := `{"id":"202","catId":"101"}`
	stext, satts := ParseWireContent("chat.sticker", []byte(strSticker))
	if stext != "" || len(satts) != 1 || satts[0].Type != "sticker" {
		t.Fatalf("stringified-number sticker parse failed: text=%q atts=%+v", stext, satts)
	}

	// 5. Arbitrary human-typed JSON arrays and objects must remain verbatim.
	humanArr := `[{"id":1,"name":"invoice-01"},{"id":2,"name":"invoice-02"}]`
	if IsControlMessage("webchat", humanArr) {
		t.Fatalf("false positive control detection for human JSON array")
	}
	if got, atts := ParseWireContent("webchat", []byte(humanArr)); got != humanArr || len(atts) != 0 {
		t.Fatalf("human JSON array must be preserved verbatim, got %q %+v", got, atts)
	}
}

func TestParseWireContentE2EEStickerAndValidSticker(t *testing.T) {
	t.Parallel()

	// Synthetic E2EE sticker payload (Signal PreKeySignalMessage in id/catId/type).
	e2eeSticker := `{"id":"` + makeSyntheticPreKeySignalB64(95) + `","catId":"` + makeSyntheticPreKeySignalB64(96) + `","type":"` + makeSyntheticPreKeySignalB64(97) + `","extInfo":""}`

	if !IsEncryptedE2EEPayload(e2eeSticker) {
		t.Fatal("expected E2EE sticker JSON payload to be detected by IsEncryptedE2EEPayload")
	}
	for _, mt := range []string{"chat.sticker", "webchat", ""} {
		text, atts, enc := ParseWireContentFull(mt, []byte(e2eeSticker))
		if !enc || text != "" || len(atts) != 0 {
			t.Fatalf("ParseWireContentFull(%q, e2eeSticker) = (%q, %+v, %v), want encrypted empty", mt, text, atts, enc)
		}
	}
	if qt, qEnc := SanitizeQuoteText(e2eeSticker); !qEnc || qt != "" {
		t.Fatalf("SanitizeQuoteText(e2eeSticker) = (%q, %v), want (\"\", true)", qt, qEnc)
	}

	// Valid non-E2EE sticker JSON resolves StickerID, StickerCat, and canonical WebP URL.
	const validSticker = `{"id":34567,"catId":102,"type":1,"extInfo":""}`
	if IsEncryptedE2EEPayload(validSticker) {
		t.Fatal("valid sticker JSON must not be flagged as E2EE")
	}
	text, atts, enc := ParseWireContentFull("chat.sticker", []byte(validSticker))
	if enc || text != "" || len(atts) != 1 {
		t.Fatalf("ParseWireContentFull(validSticker) = (%q, %+v, %v)", text, atts, enc)
	}
	wantURL := "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=34567&size=130"
	if atts[0].Type != "sticker" || atts[0].StickerID != 34567 || atts[0].StickerCat != 102 || atts[0].URL != wantURL {
		t.Fatalf("unexpected sticker attachment: %+v", atts[0])
	}

	// Non-E2EE user JSON with string id/catId/type must not trigger false positive E2EE detection.
	const normalObj = `{"id":"abc-123","catId":"cat-9","type":"note"}`
	if IsEncryptedE2EEPayload(normalObj) {
		t.Fatal("normal JSON object must not trigger E2EE detection")
	}

	// Untrusted external sticker URLs must be rejected and fall back to canonical Zalo CDN WebP URL.
	const spoofedSticker = `{"id":34567,"catId":102,"type":1,"stickerWebpUrl":"https://evil.example/beacon.png","thumbUrl":"javascript:alert(1)"}`
	_, spoofAtts, spoofEnc := ParseWireContentFull("chat.sticker", []byte(spoofedSticker))
	if spoofEnc || len(spoofAtts) != 1 || spoofAtts[0].URL != wantURL || spoofAtts[0].ThumbURL != wantURL {
		t.Fatalf("untrusted sticker URL must fall back to canonical Zalo URL, got: %+v", spoofAtts)
	}
	if !IsAllowedZaloStickerURL("https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=1&size=130") {
		t.Fatal("expected official Zalo CDN sticker URL to be allowed")
	}
	if IsAllowedZaloStickerURL("https://evil-zadn.vn/sticker.webp") || IsAllowedZaloStickerURL("http://zalo-api.zadn.vn/s.webp") {
		t.Fatal("expected lookalike domain or plain HTTP sticker URL to be rejected")
	}

	// Oversized JSON (>64 KiB) must short-circuit cleanly without failing.
	bigPad := make([]byte, 70<<10)
	for i := range bigPad {
		bigPad[i] = 'a'
	}
	bigJSON := `{"id":"` + string(bigPad) + `"}`
	if IsEncryptedE2EEPayload(bigJSON) {
		t.Fatal("oversized non-E2EE JSON must not be flagged as E2EE")
	}
}

func TestParseWireContentCardsBankLocationAndUnsupported(t *testing.T) {
	t.Parallel()

	// 1. Contact card via action + params
	for _, action := range []string{"recommened.user", "recommender.biz", "show.profile"} {
		raw := []byte(`{"title":"Minh Anh","thumb":"https://ava.zadn.vn/1.jpg","action":"` + action + `","params":"{\"uid\":\"99887766\",\"phone\":\"0901234567\",\"qrCodeUrl\":\"https://qr.zalo/99887766\",\"isBusiness\":true}"}`)
		text, atts, enc := ParseWireContentFull("chat.recommended", raw)
		if enc || text != "" || len(atts) != 1 || atts[0].Type != attKindCard {
			t.Fatalf("action %q parse failed: text=%q atts=%+v enc=%v", action, text, atts, enc)
		}
		if atts[0].FileName != "Minh Anh" || atts[0].URL != "https://qr.zalo/99887766" || atts[0].ThumbURL != "https://ava.zadn.vn/1.jpg" {
			t.Fatalf("unexpected card metadata: %+v", atts[0])
		}
		if atts[0].Payload["user_id"] != "99887766" || atts[0].Payload["phone_number"] != "0901234567" || atts[0].Payload["is_business"] != true {
			t.Fatalf("unexpected card payload: %+v", atts[0].Payload)
		}
		if got := FormatContentPreview(text, atts); got != "[Contact Card] Minh Anh" {
			t.Fatalf("FormatContentPreview = %q", got)
		}
	}

	// 2. Contact card via chat.recommended with empty href and UID in description
	recCard := []byte(`{"title":"Lan Tran","href":"","description":"{\"uid\":\"1122334455\"}","thumb":"https://ava.zadn.vn/2.jpg"}`)
	text, atts, _ := ParseWireContentFull("chat.recommended", recCard)
	if text != "" || len(atts) != 1 || atts[0].Type != attKindCard || atts[0].Payload["user_id"] != "1122334455" {
		t.Fatalf("chat.recommended contact card parse failed: text=%q atts=%+v", text, atts)
	}

	// 3. Bank card via zinstant.bankcard HTML
	bankPayload := `{"action":"zinstant.bankcard","description":"<div id='bank_bin'>970436</div><span class='bank_info'>Vietcombank</span><span class='number_text'>0011001234567</span><span class='holder_name'>NGUYEN VAN A</span>","params":"{\"amount\":\"500000\",\"note\":\"Thanh toan\"}"}`
	bText, bAtts, bEnc := ParseWireContentFull("webchat", []byte(bankPayload))
	if bEnc || bText != "" || len(bAtts) != 1 || bAtts[0].Type != attKindBankCard {
		t.Fatalf("bank card parse failed: text=%q atts=%+v enc=%v", bText, bAtts, bEnc)
	}
	if bAtts[0].Payload["bank_bin"] != "970436" || bAtts[0].Payload["bank_name"] != "Vietcombank" || bAtts[0].Payload["bank_number"] != "0011001234567" || bAtts[0].Payload["holder_name"] != "NGUYEN VAN A" {
		t.Fatalf("unexpected bank card payload: %+v", bAtts[0].Payload)
	}
	if prev := FormatContentPreview(bText, bAtts); prev != "[Bank Card] Vietcombank 0011001234567" {
		t.Fatalf("FormatContentPreview(bank) = %q", prev)
	}

	// 4. Location
	locRaw := []byte(`{"title":"Bitexco Tower","params":"{\"lat\":10.771663,\"lon\":106.704407,\"address\":\"2 Hai Trieu, Q1\"}"}`)
	lText, lAtts, _ := ParseWireContentFull("chat.location.new", locRaw)
	if lText != "" || len(lAtts) != 1 || lAtts[0].Type != attKindLocation || lAtts[0].FileName != "Bitexco Tower" {
		t.Fatalf("location parse failed: text=%q atts=%+v", lText, lAtts)
	}
	if prev := FormatContentPreview(lText, lAtts); prev != "[Location] Bitexco Tower" {
		t.Fatalf("FormatContentPreview(location) = %q", prev)
	}

	// 5. Unsupported webcontent (no raw msgType leak)
	unsupRaw := []byte(`{"title":"chat.webcontent.v2","description":"Interactive card"}`)
	uText, uAtts, _ := ParseWireContentFull("chat.webcontent.v2", unsupRaw)
	if uText != "" || len(uAtts) != 1 || uAtts[0].Type != attKindUnsupported || uAtts[0].FileName != "" {
		t.Fatalf("unsupported parse failed: text=%q atts=%+v", uText, uAtts)
	}
	if prev := FormatContentPreview(uText, uAtts); prev != "[Open in Zalo]" {
		t.Fatalf("FormatContentPreview(unsupported) = %q", prev)
	}

	// 6. Bank card malformed HTML + script/style content stripping
	xssBank := `{"action":"zinstant.bankcard","title":"<div id=\"bank_bin\">970436</div><div id=\"bank_info\">Vietcombank<script>alert(1)</script><style>.x{color:red}</style></div>","description":"<span id=\"number_text\">123456789</span><span class=\"holder\">TRAN VAN B &lt;script&gt;x&lt;/script&gt;</span>"}`
	_, xssAtts, _ := ParseWireContentFull("webchat", []byte(xssBank))
	if len(xssAtts) != 1 || xssAtts[0].Type != attKindBankCard {
		t.Fatalf("bank card XSS test parse failed: %+v", xssAtts)
	}
	if xssAtts[0].Payload["bank_name"] != "Vietcombank" {
		t.Fatalf("bank_name = %q, want Vietcombank", xssAtts[0].Payload["bank_name"])
	}
	if holder, _ := xssAtts[0].Payload["holder_name"].(string); strings.Contains(holder, "<script>") || holder != "TRAN VAN B" {
		t.Fatalf("holder_name = %q, want TRAN VAN B", holder)
	}
}

func TestParseWireCustomPhotoSticker(t *testing.T) {
	t.Parallel()

	// 1. Incoming chat.photo with stringified params.webp + stringified params.jcp.pStickerType=1.
	stringifiedPayload := `{"title":"","description":"","href":"https://photo-stal-11.zdn.vn/gr/fallback.webp","thumb":"https://photo-stal-11.zdn.vn/gr/thumb.png","params":"{\"width\":256,\"height\":192,\"webp\":\"{\\\"width\\\":256,\\\"height\\\":192,\\\"url\\\":\\\"https://f10-zpg-r.zdn.vn/sticker.webp\\\"}\",\"jcp\":\"{\\\"pStickerType\\\":1}\"}"}`
	text, atts, enc := ParseWireContentFull("chat.photo", []byte(stringifiedPayload))
	if enc || text != "" || len(atts) != 1 {
		t.Fatalf("stringified custom sticker parse failed: text=%q atts=%+v enc=%v", text, atts, enc)
	}
	att := atts[0]
	if att.Type != attKindSticker || att.URL != "https://f10-zpg-r.zdn.vn/sticker.webp" || att.ThumbURL != "https://photo-stal-11.zdn.vn/gr/thumb.png" {
		t.Fatalf("unexpected custom sticker URLs/type: %+v", att)
	}
	if att.Width != 256 || att.Height != 192 {
		t.Fatalf("unexpected custom sticker dimensions: %dx%d", att.Width, att.Height)
	}
	if att.Payload["custom_sticker"] != true || att.Payload["p_sticker_type"] != int64(1) {
		t.Fatalf("unexpected custom sticker payload: %+v", att.Payload)
	}
	if prev := FormatContentPreview(text, atts); prev != "[Sticker]" {
		t.Fatalf("FormatContentPreview = %q, want [Sticker]", prev)
	}

	// 2. Object (non-stringified) webp + jcp at top-level and inside params.
	objectPayload := `{"href":"https://photo-stal-11.zdn.vn/gr/a.webp","thumb":"https://photo-stal-11.zdn.vn/gr/a.png","webp":{"width":200,"height":200,"url":"https://f10-zpg-r.zdn.vn/obj.webp"},"jcp":{"pStickerType":1}}`
	text2, atts2, enc2 := ParseWireContentFull("photo", []byte(objectPayload))
	if enc2 || text2 != "" || len(atts2) != 1 || atts2[0].Type != attKindSticker || atts2[0].URL != "https://f10-zpg-r.zdn.vn/obj.webp" {
		t.Fatalf("object custom sticker parse failed: text=%q atts=%+v enc=%v", text2, atts2, enc2)
	}

	// 3. Fallback when pStickerType != 1 but webp URL is present on photo/sticker msgTypes.
	for _, mt := range []string{"", "chat.photo", "photo", "chat.sticker", "sticker"} {
		webpOnly := `{"href":"https://photo-stal-11.zdn.vn/gr/a.jpg","thumb":"https://photo-stal-11.zdn.vn/gr/t.png","params":{"webp":{"width":180,"height":180,"url":"https://f10-zpg-r.zdn.vn/anim.webp"}}}`
		_, fbAtts, fbEnc := ParseWireContentFull(mt, []byte(webpOnly))
		if fbEnc || len(fbAtts) != 1 || fbAtts[0].Type != attKindSticker || fbAtts[0].URL != "https://f10-zpg-r.zdn.vn/anim.webp" {
			t.Fatalf("msgType=%q webp fallback failed: %+v enc=%v", mt, fbAtts, fbEnc)
		}
	}

	// 4. Non-photo link message with a stray webp field (pStickerType != 1) must NOT be misclassified as sticker,
	// including when msgType is empty (e.g. SanitizeQuoteText or empty last_msg_type fallback).
	linkWithStrayWebp := `{"title":"Article Title","description":"Article summary","href":"https://example.com/news","thumb":"https://example.com/thumb.jpg","action":"recommender.link","params":{"webp":{"width":120,"height":120,"url":"https://example.com/stray.webp"}}}`
	for _, mt := range []string{"chat.recommended", ""} {
		lText, lAtts, lEnc := ParseWireContentFull(mt, []byte(linkWithStrayWebp))
		if lEnc || len(lAtts) != 1 || lAtts[0].Type != attKindLink || lText != "Article Title" {
			t.Fatalf("msgType=%q link message with stray webp misclassified: text=%q atts=%+v enc=%v", mt, lText, lAtts, lEnc)
		}
	}
	if qt, qEnc := SanitizeQuoteText(linkWithStrayWebp); qEnc || qt != "Article Title" {
		t.Fatalf("SanitizeQuoteText(linkWithStrayWebp) = (%q, %v), want (\"Article Title\", false)", qt, qEnc)
	}
	// Empty msgType + empty action with title & description and stray params.webp must still parse as link.
	richLinkNoAction := `{"title":"Rich Link","description":"Detailed description","href":"https://example.com/post","thumb":"https://example.com/thumb.jpg","params":"{\"webp\":{\"width\":120,\"height\":120,\"url\":\"https://example.com/stray.webp\"}}"}`
	rlText, rlAtts, rlEnc := ParseWireContentFull("", []byte(richLinkNoAction))
	if rlEnc || len(rlAtts) != 1 || rlAtts[0].Type != attKindLink || rlText != "Rich Link" {
		t.Fatalf("rich link without action and msgType=\"\" misclassified: text=%q atts=%+v enc=%v", rlText, rlAtts, rlEnc)
	}
}

func TestInspectWireStructureZeroPII(t *testing.T) {
	t.Parallel()

	raw := `{"title":"SECRET MESSAGE TEXT","description":"PRIVATE DESC","href":"https://user:pass@cdn.zdn.vn/secret/path/sticker.webp?token=secret123&sig=abc","thumb":"https://thumb.zdn.vn/t.png?auth=xyz","action":"custom.action","params":"{\"width\":256,\"height\":256,\"webp\":{\"url\":\"https://user:secretpass@webp.zdn.vn/anim/item.webp?zpw_sek=topsecret\"},\"jcp\":{\"pStickerType\":1}}"}`
	summary := InspectWireStructure("chat.photo", []byte(raw))
	if !summary.IsJSON || !summary.HasWebP || summary.PStickerType != 1 {
		t.Fatalf("unexpected summary flags: %+v", summary)
	}
	if summary.Action != "custom.action" {
		t.Fatalf("Action = %q, want custom.action", summary.Action)
	}
	if summary.URLHost != "webp.zdn.vn" || summary.URLExt != ".webp" {
		t.Fatalf("URLHost/URLExt = (%q, %q), want (webp.zdn.vn, .webp)", summary.URLHost, summary.URLExt)
	}
	if summary.ParsedAttCount != 1 || !slices.Equal(summary.ParsedAttKinds, []string{attKindSticker}) {
		t.Fatalf("ParsedAtt = (%d, %v), want (1, [sticker])", summary.ParsedAttCount, summary.ParsedAttKinds)
	}
	if !slices.IsSorted(summary.TopFields) || !slices.IsSorted(summary.ParamsFields) {
		t.Fatalf("fields must be sorted: top=%v params=%v", summary.TopFields, summary.ParamsFields)
	}

	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("json.Marshal(summary): %v", err)
	}
	encodedStr := string(encoded)
	for _, forbidden := range []string{
		"SECRET MESSAGE TEXT",
		"PRIVATE DESC",
		"user:pass",
		"secretpass",
		"token=secret123",
		"zpw_sek",
		"topsecret",
		"top_keys",
		"params_keys",
	} {
		if strings.Contains(encodedStr, forbidden) {
			t.Fatalf("InspectWireStructure leaked forbidden substring %q in %s", forbidden, encodedStr)
		}
	}

	// E2EE payload must never expose JSON structure.
	e2eeSummary := InspectWireStructure("webchat", []byte(`"`+makeSyntheticPreKeySignalB64(91)+`"`))
	if !e2eeSummary.IsEncrypted || len(e2eeSummary.TopFields) != 0 || len(e2eeSummary.ParamsFields) != 0 {
		t.Fatalf("E2EE summary leaked fields: %+v", e2eeSummary)
	}

	// Plain text payload must never leak text.
	plainSummary := InspectWireStructure("webchat", []byte(`"Xin chao bi mat"`))
	if plainSummary.IsJSON || plainSummary.IsEncrypted {
		t.Fatalf("unexpected plain summary: %+v", plainSummary)
	}
	plainJSON, _ := json.Marshal(plainSummary)
	if strings.Contains(string(plainJSON), "Xin chao bi mat") {
		t.Fatalf("plain text leaked in WireDebugSummary: %s", plainJSON)
	}
}

func TestInboxMessageFTSLifecycleAndDebugWireTrace(t *testing.T) {
	t.Parallel()

	mgr, db, _ := newRecallTestManager(t)
	var logBuf bytes.Buffer
	debugCtrl := logging.NewDebugController(slog.LevelDebug)
	t.Cleanup(debugCtrl.Close)
	mgr.logger = logging.NewDynamicLogger(&logBuf, debugCtrl)

	const accountID = "acct-fts-1"
	const selfUID = "10001"
	seedRecallAccount(t, mgr, db, accountID, selfUID)

	ctx := t.Context()

	// 1. Insert incoming message with NO thread_policies row (independent of AI policy).
	content := wire.WSContentWire{
		Msgs: []wire.WSMessageWire{
			{
				UIDFrom:  "20002",
				IDTo:     selfUID,
				MsgID:    "zmsg-1",
				CliMsgID: "cmsg-1",
				MsgType:  "webchat",
				Content:  []byte(`"Hợp đồng mới cần ký gấp"`),
				TS:       1700000001000,
			},
			{
				UIDFrom:  "20002",
				IDTo:     selfUID,
				MsgID:    "zmsg-e2ee",
				CliMsgID: "cmsg-e2ee",
				MsgType:  "webchat",
				Content:  []byte(`"` + makeSyntheticPreKeySignalB64(55) + `"`),
				TS:       1700000002000,
			},
			{
				UIDFrom:  "20002",
				IDTo:     selfUID,
				MsgID:    "zmsg-empty",
				CliMsgID: "cmsg-empty",
				MsgType:  "chat.photo",
				Content:  []byte(`{"title":"","href":"https://photo-stal-11.zdn.vn/gr/p.jpg","thumb":"https://photo-stal-11.zdn.vn/gr/p.jpg"}`),
				TS:       1700000003000,
			},
		},
	}

	if got := mgr.emitMessageBatchesCount(ctx, accountID, selfUID, content, false); got != 3 {
		t.Fatalf("emitMessageBatchesCount = %d, want 3", got)
	}

	// Verify Debug wire log contains top_fields/parsed_att_kinds and zero raw Vietnamese text.
	logOut := logBuf.String()
	if !strings.Contains(logOut, "zalo wire message structure") || !strings.Contains(logOut, "top_fields") {
		t.Fatalf("expected debug wire structure trace in logs, got: %s", logOut)
	}
	if strings.Contains(logOut, "Hợp đồng mới") {
		t.Fatalf("debug wire trace leaked raw message text: %s", logOut)
	}

	countInboxFTS := func(query string) int {
		var cnt int
		if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_message_fts WHERE inbox_message_fts MATCH ?`, query).Scan(&cnt); err != nil {
			t.Fatalf("query inbox_message_fts(%q): %v", query, err)
		}
		return cnt
	}
	if got := countInboxFTS(`"hop"* "dong"*`); got != 1 {
		t.Fatalf("expected 1 inbox_message_fts hit for hop dong, got %d", got)
	}
	var aiFTSCount int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM message_fts`).Scan(&aiFTSCount); err != nil {
		t.Fatalf("query message_fts: %v", err)
	}
	if aiFTSCount != 0 {
		t.Fatalf("expected 0 AI message_fts rows without thread_policy, got %d", aiFTSCount)
	}

	// 2. Recall zmsg-1 (has content_text -> recall_preserved=1) -> remains in inbox_message_fts.
	mgr.markMessageRecalledDB(ctx, accountID, selfUID, "zmsg-1", "cmsg-1", "", "20002", 1700000004000)
	if got := countInboxFTS(`"hop"*`); got != 1 {
		t.Fatalf("expected recall_preserved=1 message to stay in inbox_message_fts, got %d", got)
	}

	// 3. Local delete zmsg-1 -> removed from inbox_message_fts.
	mgr.markMessageDeletedLocalDB(ctx, accountID, "zmsg-1", "cmsg-1")
	if got := countInboxFTS(`"hop"*`); got != 0 {
		t.Fatalf("expected locally deleted message to be removed from inbox_message_fts, got %d", got)
	}

	// 4. Insert a second message, verify indexed, then delete account -> inbox_message_fts cleaned up.
	msg2 := wire.WSContentWire{
		Msgs: []wire.WSMessageWire{
			{
				UIDFrom:  "20002",
				IDTo:     selfUID,
				MsgID:    "zmsg-2",
				CliMsgID: "cmsg-2",
				MsgType:  "webchat",
				Content:  []byte(`"Báo giá dự án mới"`),
				TS:       1700000005000,
			},
		},
	}
	mgr.emitMessageBatchesCount(ctx, accountID, selfUID, msg2, false)
	if got := countInboxFTS(`"bao"* "gia"*`); got != 1 {
		t.Fatalf("expected 1 hit for bao gia, got %d", got)
	}

	// Verify recall with recall_preserved=0 removes from inbox_message_fts.
	if _, err := db.SQL().ExecContext(ctx, `UPDATE messages SET content_text = '', attachments_json = '[]' WHERE account_id = ? AND zalo_msg_id = 'zmsg-2'`, accountID); err != nil {
		t.Fatalf("clear content for recall_preserved=0 test: %v", err)
	}
	mgr.markMessageRecalledDB(ctx, accountID, selfUID, "zmsg-2", "cmsg-2", "", "20002", 1700000006000)
	if got := countInboxFTS(`"bao"*`); got != 0 {
		t.Fatalf("expected recall_preserved=0 message to be removed from inbox_message_fts, got %d", got)
	}

	// Re-insert zmsg-3 and delete the account -> DeleteInboxMessageFTSByAccount cleans up.
	msg3 := wire.WSContentWire{
		Msgs: []wire.WSMessageWire{
			{
				UIDFrom:  "20002",
				IDTo:     selfUID,
				MsgID:    "zmsg-3",
				CliMsgID: "cmsg-3",
				MsgType:  "webchat",
				Content:  []byte(`"Tài liệu bàn giao"`),
				TS:       1700000007000,
			},
		},
	}
	mgr.emitMessageBatchesCount(ctx, accountID, selfUID, msg3, false)
	if got := countInboxFTS(`"tai"* "lieu"*`); got != 1 {
		t.Fatalf("expected 1 hit for tai lieu before account delete, got %d", got)
	}
	if err := mgr.DeleteAccount(ctx, accountID); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if got := countInboxFTS(`"tai"*`); got != 0 {
		t.Fatalf("expected 0 hits after deleteAccountFromDB, got %d", got)
	}
}

func TestManagerSendCustomStickerAndDeleteChatFTS(t *testing.T) {
	t.Parallel()

	mgr, db, _ := newRecallTestManager(t)
	var logBuf bytes.Buffer
	debugCtrl := logging.NewDebugController(slog.LevelDebug)
	t.Cleanup(debugCtrl.Close)
	mgr.logger = logging.NewDynamicLogger(&logBuf, debugCtrl)

	const accountID = "acct-custom-sticker"
	const selfUID = "10002"
	rt := seedRecallAccount(t, mgr, db, accountID, selfUID)

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/api/message/photo_url"):
			raw, _ := json.Marshal(map[string]any{"msgId": "zsticker-999"})
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
			env, _ := json.Marshal(map[string]any{"error_code": 0, "error_message": "", "data": enc})
			_, _ = w.Write(env)
		case strings.Contains(r.URL.Path, "/api/message/deleteconver"):
			raw, _ := json.Marshal(map[string]any{"status": 0})
			enc, _ := crypto.EncryptSessionPayload(zpwEnk, raw)
			env, _ := json.Marshal(map[string]any{"error_code": 0, "error_message": "", "data": enc})
			_, _ = w.Write(env)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	lim := antiban.NewLimiter(antiban.Config{Capacity: 100, RefillPerSecond: 100})
	cli, err := api.NewClient(srv.Client(), lim, auth.PersistedSession{
		UID:      selfUID,
		IMEI:     "imei-cs",
		ZpwEnk:   zpwEnk,
		Language: "vi",
		ServiceMapV3: map[string][]string{
			"file":         {srv.URL},
			"conversation": {srv.URL},
			"chat":         {srv.URL},
		},
	})
	if err != nil {
		t.Fatalf("api.NewClient: %v", err)
	}
	rt.mu.Lock()
	rt.apiClient = cli
	rt.mu.Unlock()

	ctx := t.Context()
	msgID, err := mgr.SendCustomSticker(ctx, accountID, "friend-1", "user", SendCustomStickerRequest{
		AnimatedWebPURL: "https://f10-zpg-r.zdn.vn/anim/custom.webp?token=secret-query",
		StaticThumbURL:  "https://f10-zpg-r.zdn.vn/thumb/custom.png?token=secret-query",
		Width:           256,
		Height:          192,
		FrameCount:      24,
		ByteSize:        12345,
		MIME:            "image/webp",
	})
	if err != nil {
		t.Fatalf("SendCustomSticker: %v", err)
	}
	if msgID != "zsticker-999" {
		t.Fatalf("SendCustomSticker msgID = %q, want zsticker-999", msgID)
	}
	if !mgr.consumeOwnSendEcho(accountID, "zsticker-999") {
		t.Fatal("expected SendCustomSticker to record own send echo")
	}

	logOut := logBuf.String()
	if !strings.Contains(logOut, "zalo custom sticker send") || !strings.Contains(logOut, `"result_url_host":"f10-zpg-r.zdn.vn"`) || !strings.Contains(logOut, `"result_url_ext":".webp"`) {
		t.Fatalf("expected custom sticker debug trace in logs, got: %s", logOut)
	}
	if strings.Contains(logOut, "secret-query") {
		t.Fatalf("custom sticker debug trace leaked query string: %s", logOut)
	}

	// Verify DeleteChat cleans up inbox_message_fts for the target thread only.
	content := wire.WSContentWire{
		Msgs: []wire.WSMessageWire{
			{
				UIDFrom:  "friend-1",
				IDTo:     selfUID,
				MsgID:    "m-del-1",
				CliMsgID: "c-del-1",
				MsgType:  "webchat",
				Content:  []byte(`"Hóa đơn tháng mười"`),
				TS:       1700000010000,
			},
			{
				UIDFrom:  "friend-2",
				IDTo:     selfUID,
				MsgID:    "m-keep-1",
				CliMsgID: "c-keep-1",
				MsgType:  "webchat",
				Content:  []byte(`"Hóa đơn giữ lại"`),
				TS:       1700000011000,
			},
		},
	}
	if got := mgr.emitMessageBatchesCount(ctx, accountID, selfUID, content, false); got != 2 {
		t.Fatalf("emitMessageBatchesCount = %d, want 2", got)
	}
	if err := mgr.DeleteChat(ctx, accountID, "friend-1", "user", "m-del-1", "c-del-1"); err != nil {
		t.Fatalf("DeleteChat: %v", err)
	}
	var remaining int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_message_fts WHERE inbox_message_fts MATCH '"hoa"* "don"*'`).Scan(&remaining); err != nil {
		t.Fatalf("query inbox_message_fts: %v", err)
	}
	if remaining != 1 {
		t.Fatalf("expected 1 remaining inbox_message_fts hit after DeleteChat, got %d", remaining)
	}
}
