package zalo

import (
	"encoding/base64"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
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
