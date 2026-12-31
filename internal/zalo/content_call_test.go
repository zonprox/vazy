package zalo

import (
	"testing"
)

func TestParseWireContentCallSendBubbleMessageAndDirection(t *testing.T) {
	t.Parallel()

	t.Run("sendBubbleMessage with incoming caller and duration", func(t *testing.T) {
		raw := []byte(`{"title":"sendBubbleMessage","description":"","action":"msginfo.actionlist","params":"{\"callid\":\"c-100\",\"duration\":95,\"callType\":2,\"callerId\":\"partner-9\",\"calleeId\":\"self-1\"}"}`)
		text, atts, enc := ParseWireContentFull("call.video", raw)
		if enc {
			t.Fatal("call bubble must not be classified as encrypted")
		}
		if text != "" {
			t.Fatalf("text = %q, want empty (never raw sendBubbleMessage)", text)
		}
		if len(atts) != 1 || atts[0].Type != attKindCall {
			t.Fatalf("attachments = %+v, want 1 call attachment", atts)
		}
		isSelf, dir, ok := ResolveCallDirectionAndSelf(atts, "self-1", "0")
		if !ok || isSelf || dir != "incoming" {
			t.Fatalf("ResolveCallDirectionAndSelf = (%v, %q, %v), want (false, incoming, true)", isSelf, dir, ok)
		}
		if atts[0].Payload["call_type"] != "video" || atts[0].Payload["call_status"] != "completed" || atts[0].Payload["duration_sec"] != int64(95) {
			t.Fatalf("unexpected call payload: %+v", atts[0].Payload)
		}
		if preview := FormatContentPreview(text, atts); preview != "[Call]" {
			t.Fatalf("preview = %q, want [Call]", preview)
		}
	})

	t.Run("sendBubbleMessage with uidFrom 0 and no caller stays neutral non-self", func(t *testing.T) {
		raw := []byte(`{"title":"sendBubbleMessage","params":"{\"callid\":\"c-200\",\"duration\":0,\"reason\":2}"}`)
		text, atts, enc := ParseWireContentFull("webchat", raw)
		if enc || text != "" || len(atts) != 1 || atts[0].Type != attKindCall {
			t.Fatalf("ParseWireContentFull = (%q, %+v, %v), want empty text + call attachment", text, atts, enc)
		}
		isSelf, dir, ok := ResolveCallDirectionAndSelf(atts, "self-1", "0")
		if !ok || isSelf || dir != "unknown" {
			t.Fatalf("ResolveCallDirectionAndSelf = (%v, %q, %v), want (false, unknown, true)", isSelf, dir, ok)
		}
		if atts[0].Payload["call_status"] != "missed" {
			t.Fatalf("call_status = %v, want missed", atts[0].Payload["call_status"])
		}
	})

	t.Run("sendBubbleMessage outgoing caller marks self true", func(t *testing.T) {
		raw := []byte(`{"title":"sendBubbleMessage","params":"{\"callid\":\"c-300\",\"duration\":42,\"isCaller\":true}"}`)
		_, atts, _ := ParseWireContentFull("call.voice", raw)
		isSelf, dir, ok := ResolveCallDirectionAndSelf(atts, "self-1", "0")
		if !ok || !isSelf || dir != "outgoing" {
			t.Fatalf("ResolveCallDirectionAndSelf = (%v, %q, %v), want (true, outgoing, true)", isSelf, dir, ok)
		}
	})

	t.Run("bare legacy sendBubbleMessage text synthesizes call attachment", func(t *testing.T) {
		text, atts, enc := ParseWireContentFull("webchat", []byte("sendBubbleMessage"))
		if enc || text != "" || len(atts) != 1 || atts[0].Type != attKindCall {
			t.Fatalf("ParseWireContentFull bare = (%q, %+v, %v), want call attachment", text, atts, enc)
		}
		if !IsCallOnlyMessage("webchat", text, atts) {
			t.Fatal("expected IsCallOnlyMessage = true")
		}
	})

	t.Run("sendGroupCallMessage recognized in IsCallPlaceholderText and parseWireCallEnvelope", func(t *testing.T) {
		if !IsCallPlaceholderText("sendGroupCallMessage") {
			t.Fatal("expected IsCallPlaceholderText(sendGroupCallMessage) = true")
		}
		raw := []byte(`{"title":"Cuộc gọi nhóm","action":"sendGroupCallMessage","params":"{\"callid\":\"gc-1\",\"duration\":120,\"isVideo\":true}"}`)
		text, atts, enc := ParseWireContentFull("webchat", raw)
		if enc || text != "" || len(atts) != 1 || atts[0].Type != attKindCall {
			t.Fatalf("ParseWireContentFull(sendGroupCallMessage) = (%q, %+v, %v)", text, atts, enc)
		}
		if atts[0].Payload["call_type"] != callTypeVideo && atts[0].Payload["call_type"] != callTypeGroupVideo {
			t.Fatalf("unexpected call_type: %v", atts[0].Payload["call_type"])
		}
	})
}
