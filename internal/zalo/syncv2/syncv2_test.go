package syncv2

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"

	"vazy/internal/zalo/crypto"
)

// minimalWASMAdd exports function "add(i32, i32) -> i32" to verify real wazero compilation and execution.
var minimalWASMAdd = []byte{
	0x00, 0x61, 0x73, 0x6d, // magic \0asm
	0x01, 0x00, 0x00, 0x00, // version 1
	0x01, 0x07, 0x01, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f, // type section: (i32, i32) -> i32
	0x03, 0x02, 0x01, 0x00, // function section: func 0 -> type 0
	0x07, 0x07, 0x01, 0x03, 0x61, 0x64, 0x64, 0x00, 0x00, // export section: "add" -> func 0
	0x0a, 0x09, 0x01, 0x07, 0x00, 0x20, 0x00, 0x20, 0x01, 0x6a, 0x0b, // code section: local.get 0, local.get 1, i32.add
}

func encodeTestSyncChunk(msgs []DecodedMessage, gids []string, cursor string) []byte {
	var out []byte
	for _, m := range msgs {
		var mb []byte
		if m.ThreadID != "" {
			mb = protowire.AppendTag(mb, 1, protowire.BytesType)
			mb = protowire.AppendString(mb, m.ThreadID)
		}
		if m.MsgID != "" {
			mb = protowire.AppendTag(mb, 2, protowire.BytesType)
			mb = protowire.AppendString(mb, m.MsgID)
		}
		if m.GlobalID != "" {
			mb = protowire.AppendTag(mb, 3, protowire.BytesType)
			mb = protowire.AppendString(mb, m.GlobalID)
		}
		if m.SenderUID != "" {
			mb = protowire.AppendTag(mb, 4, protowire.BytesType)
			mb = protowire.AppendString(mb, m.SenderUID)
		}
		if m.Content != "" {
			mb = protowire.AppendTag(mb, 5, protowire.BytesType)
			mb = protowire.AppendString(mb, m.Content)
		}
		if m.Timestamp > 0 {
			mb = protowire.AppendTag(mb, 6, protowire.VarintType)
			mb = protowire.AppendVarint(mb, uint64(m.Timestamp))
		}
		out = protowire.AppendTag(out, 1, protowire.BytesType)
		out = protowire.AppendBytes(out, mb)
	}
	for _, g := range gids {
		out = protowire.AppendTag(out, 2, protowire.BytesType)
		out = protowire.AppendString(out, g)
	}
	if cursor != "" {
		out = protowire.AppendTag(out, 3, protowire.BytesType)
		out = protowire.AppendString(out, cursor)
	}
	return out
}

func TestWazeroValidationZstdProtoAndGIDBatch50(t *testing.T) {
	t.Parallel()

	// 1. Real wazero WASM compile + invoke
	res, err := InvokeWASMFunc(t.Context(), minimalWASMAdd, "add", 19, 23)
	if err != nil {
		t.Fatalf("InvokeWASMFunc: %v", err)
	}
	if len(res) != 1 || res[0] != 42 {
		t.Fatalf("add(19, 23) = %v, want [42]", res)
	}

	// 2. Build 75 unresolved GIDs -> must batch as 50 + 25
	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	gids := make([]string, 75)
	for i := range gids {
		gids[i] = "gid-" + strconv.Itoa(i)
	}

	var batchSizes []int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/gid/decrypt" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		plain, err := crypto.DecryptSessionPayload(zpwEnk, r.URL.Query().Get("params"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req struct {
			GlobalUIDs string `json:"globalUids"`
		}
		if err := json.Unmarshal(plain, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var gidList []string
		if err := json.Unmarshal([]byte(req.GlobalUIDs), &gidList); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		batchSizes = append(batchSizes, len(gidList))
		mu.Unlock()

		respMap := make(map[string]string, len(gidList))
		for _, g := range gidList {
			respMap[g] = "uid-" + g
		}
		respBytes, _ := json.Marshal(map[string]any{"data": respMap})
		encResp, _ := crypto.EncryptSessionPayload(zpwEnk, respBytes)
		out, _ := json.Marshal(map[string]any{"error_code": 0, "data": encResp})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	// 3. Compress protobuf chunk with zstd
	protoBytes := encodeTestSyncChunk([]DecodedMessage{
		{MsgID: "m1", GlobalID: "gid-0", SenderUID: "u9", Content: "Xin chào Sync v2", Timestamp: 1700000000000},
	}, gids, "cursor-2")

	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	compressed := enc.EncodeAll(protoBytes, nil)
	_ = enc.Close()

	runner := NewRunner(nil)
	runner.SetWASMFetcher(func(context.Context, string) ([]byte, error) {
		return minimalWASMAdd, nil
	})

	chunk, resolved, err := runner.RunAccount(t.Context(), AccountContext{
		AccountID:  "acct-1",
		HTTPClient: srv.Client(),
		GIDBaseURL: srv.URL,
		ZpwEnk:     zpwEnk,
		IMEI:       "imei-1",
		ChunkData:  compressed,
	})
	if err != nil {
		t.Fatalf("RunAccount: %v", err)
	}

	if chunk.NextCursor != "cursor-2" || len(chunk.Messages) != 1 {
		t.Fatalf("unexpected decoded chunk: %+v", chunk)
	}
	if chunk.Messages[0].ThreadID != "uid-gid-0" {
		t.Fatalf("expected resolved ThreadID uid-gid-0, got %q", chunk.Messages[0].ThreadID)
	}
	if len(resolved) != 75 {
		t.Fatalf("resolved count = %d, want 75", len(resolved))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(batchSizes) != 2 || batchSizes[0] != 50 || batchSizes[1] != 25 {
		t.Fatalf("batch sizes = %v, want [50 25]", batchSizes)
	}
}

func TestStaggeredSemaphoreOneAtATime(t *testing.T) {
	t.Parallel()

	zpwEnk := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var active atomic.Int32
	var maxActive atomic.Int32
	var totalCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
		totalCalls.Add(1)
		active.Add(-1)

		respBytes, _ := json.Marshal(map[string]string{"gid-1": "uid-1"})
		encResp, _ := crypto.EncryptSessionPayload(zpwEnk, respBytes)
		out, _ := json.Marshal(map[string]any{"error_code": 0, "data": encResp})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	protoBytes := encodeTestSyncChunk([]DecodedMessage{
		{MsgID: "m1", GlobalID: "gid-1", SenderUID: "u1", Content: "Sync", Timestamp: 1700},
	}, []string{"gid-1"}, "")
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	compressed := enc.EncodeAll(protoBytes, nil)
	_ = enc.Close()

	runner := NewRunner(nil)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := range 4 {
		wg.Go(func() {
			_, _, err := runner.RunAccount(t.Context(), AccountContext{
				AccountID:  fmt.Sprintf("acct-%d", i),
				HTTPClient: srv.Client(),
				GIDBaseURL: srv.URL,
				ZpwEnk:     zpwEnk,
				IMEI:       "imei",
				ChunkData:  compressed,
			})
			if err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("RunAccount error: %v", err)
	}
	if totalCalls.Load() != 4 {
		t.Fatalf("totalCalls = %d, want 4", totalCalls.Load())
	}
	if maxActive.Load() != 1 {
		t.Fatalf("max concurrent SyncV2 runs = %d, want exactly 1", maxActive.Load())
	}
}

func TestSplitSyncFileChunksAndProtoV2Decoders(t *testing.T) {
	t.Parallel()

	// 1. SplitSyncFileChunks framing: [uint32 LE len][payload]
	var framed []byte
	for _, part := range [][]byte{[]byte("chunk-a"), []byte("chunk-bb")} {
		var hdr [4]byte
		partLen := len(part)
		if partLen < 0 || partLen > 1<<20 {
			t.Fatalf("unexpected part len %d", partLen)
		}
		binary.LittleEndian.PutUint32(hdr[:], uint32(partLen)) // #nosec G115 -- bounded above
		framed = append(framed, hdr[:]...)
		framed = append(framed, part...)
	}
	parts, err := SplitSyncFileChunks(framed)
	if err != nil || len(parts) != 2 || string(parts[0]) != "chunk-a" || string(parts[1]) != "chunk-bb" {
		t.Fatalf("SplitSyncFileChunks = %v, err=%v", parts, err)
	}
	if _, err := SplitSyncFileChunks([]byte{0x10, 0x00, 0x00, 0x00, 0x01}); err == nil {
		t.Fatal("expected error for truncated sync chunk")
	}

	// 2. DecodeConversationSyncChunk (ConversationChunk schema)
	var convBytes []byte
	convBytes = protowire.AppendTag(convBytes, 1, protowire.BytesType)
	convBytes = protowire.AppendString(convBytes, "gid-conv-1")
	convBytes = protowire.AppendTag(convBytes, 2, protowire.VarintType)
	convBytes = protowire.AppendVarint(convBytes, 2) // Group
	convBytes = protowire.AppendTag(convBytes, 3, protowire.VarintType)
	convBytes = protowire.AppendVarint(convBytes, 1) // RespondedByMe
	convBytes = protowire.AppendTag(convBytes, 4, protowire.VarintType)
	convBytes = protowire.AppendVarint(convBytes, 1700000500000)
	convBytes = protowire.AppendTag(convBytes, 5, protowire.VarintType)
	convBytes = protowire.AppendVarint(convBytes, 90001)

	var convChunkRaw []byte
	convChunkRaw = protowire.AppendTag(convChunkRaw, 1, protowire.VarintType)
	convChunkRaw = protowire.AppendVarint(convChunkRaw, 1)
	convChunkRaw = protowire.AppendTag(convChunkRaw, 2, protowire.BytesType)
	convChunkRaw = protowire.AppendBytes(convChunkRaw, convBytes)

	convChunk, err := DecodeConversationSyncChunk(convChunkRaw)
	if err != nil || convChunk.Platform != 1 || len(convChunk.Conversations) != 1 {
		t.Fatalf("DecodeConversationSyncChunk = %+v, err=%v", convChunk, err)
	}
	if convChunk.Conversations[0].ConvID != "gid-conv-1" || convChunk.Conversations[0].ConvType != 2 || !convChunk.Conversations[0].RespondedByMe || convChunk.Conversations[0].LastGlobalID != "90001" {
		t.Fatalf("unexpected conversation: %+v", convChunk.Conversations[0])
	}

	// 3. DecodeMessageSyncChunk (MessageChunk schema)
	var msgBytes []byte
	msgBytes = protowire.AppendTag(msgBytes, 1, protowire.BytesType)
	msgBytes = protowire.AppendString(msgBytes, "gid-sender-1")
	msgBytes = protowire.AppendTag(msgBytes, 2, protowire.VarintType)
	msgBytes = protowire.AppendVarint(msgBytes, 12345)
	msgBytes = protowire.AppendTag(msgBytes, 5, protowire.VarintType)
	msgBytes = protowire.AppendVarint(msgBytes, 1700000600000)
	msgBytes = protowire.AppendTag(msgBytes, 6, protowire.VarintType)
	msgBytes = protowire.AppendVarint(msgBytes, 987654321)
	msgBytes = protowire.AppendTag(msgBytes, 7, protowire.BytesType)
	msgBytes = protowire.AppendString(msgBytes, "Lịch sử Sync v2 nhóm")

	var partBytes []byte
	partBytes = protowire.AppendTag(partBytes, 1, protowire.BytesType)
	partBytes = protowire.AppendString(partBytes, "group/gid-grp-7")
	partBytes = protowire.AppendTag(partBytes, 2, protowire.BytesType)
	partBytes = protowire.AppendBytes(partBytes, msgBytes)

	var msgChunkRaw []byte
	msgChunkRaw = protowire.AppendTag(msgChunkRaw, 1, protowire.VarintType)
	msgChunkRaw = protowire.AppendVarint(msgChunkRaw, 1)
	msgChunkRaw = protowire.AppendTag(msgChunkRaw, 2, protowire.BytesType)
	msgChunkRaw = protowire.AppendBytes(msgChunkRaw, partBytes)

	mc, err := DecodeMessageSyncChunk(msgChunkRaw)
	if err != nil || len(mc.Partitions) != 1 || len(mc.Partitions[0].Messages) != 1 {
		t.Fatalf("DecodeMessageSyncChunk = %+v, err=%v", mc, err)
	}
	sc := messageChunkToSyncChunk(mc)
	if len(sc.Messages) != 1 || sc.Messages[0].ThreadType != "group" || sc.Messages[0].GlobalID != "gid-grp-7" || sc.Messages[0].Content != "Lịch sử Sync v2 nhóm" {
		t.Fatalf("unexpected converted SyncChunk: %+v", sc)
	}
	if len(sc.UnresolvedGIDs) != 2 {
		t.Fatalf("expected 2 unresolved GIDs (partition + sender), got %v", sc.UnresolvedGIDs)
	}
}

func TestSyncMessageTypeToWire(t *testing.T) {
	t.Parallel()

	cases := []struct {
		code int
		want string
	}{
		{0, "webchat"},
		{1, "chat.photo"},
		{2, "chat.voice"},
		{3, "chat.video.msg"},
		{4, "chat.sticker"},
		{5, "share.file"},
		{6, "chat.doodle"},
		{7, "chat.gif"},
		{8, "chat.ecard"},
		{9, "chat.link"},
		{10, "chat.group.card"},
		{11, "chat.call"},
		{12, "chat.recommended"},
		{18, "chat.location.new"},
		{24, "chat.webcontent"},
		{36, "chat.undo"},
		{53, "chat.webcontent.v2"},
		{999, "webchat"},
		{-1, "webchat"},
	}
	for _, tc := range cases {
		if got := SyncMessageTypeToWire(tc.code); got != tc.want {
			t.Errorf("SyncMessageTypeToWire(%d) = %q, want %q", tc.code, got, tc.want)
		}
	}
}
