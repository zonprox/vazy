// Package syncv2 implements Zalo's staggered Sync v2 E2EE pipeline using a
// global 1-permit semaphore, SSRF-validated dynamic libzproto WASM loading via
// wazero, zstd decompression, protobuf SyncChunk decoding, and batch-50 GID decryption.
package syncv2

import (
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/tetratelabs/wazero"
	"golang.org/x/sync/semaphore"
	"google.golang.org/protobuf/encoding/protowire"

	"vazy/internal/netguard"
	"vazy/internal/zalo/crypto"
	"vazy/internal/zalo/wire"
)

const (
	maxWASMBytes        = 16 << 20 // 16 MiB
	maxDecompressedSize = 32 << 20 // 32 MiB
	gidBatchSize        = 50
)

var (
	syncWorkerPattern = regexp.MustCompile(`https?://[^"'\s]*zalo-chat-static[^"'\s]*/sync-v2-worker\.([a-zA-Z0-9_-]+)\.js`)
	libzprotoPattern  = regexp.MustCompile(`(?:https?://[^"'\s]+/)?(libs/libzproto_wasm_bg\.([a-zA-Z0-9_-]+)\.wasm)`)

	allowedZaloStaticHosts = []string{
		"chat.zalo.me",
		"*.zalo.me",
		"*.zdn.vn",
		"*.zadn.vn",
		"*.zaloapp.com",
	}
)

// DecodedMessage represents a single message extracted from a Sync v2 protobuf chunk.
type DecodedMessage struct {
	ThreadID   string
	ThreadType string // "user" | "group"
	MsgID      string
	CliMsgID   string
	GlobalID   string
	SenderUID  string
	MsgType    int
	Status     int
	Content    string
	Timestamp  int64
}

// SyncProtoConversation models a Sync v2 protobuf conversation entry.
type SyncProtoConversation struct {
	ConvID        string
	ConvType      int // 1 = OneOne, 2 = Group
	RespondedByMe bool
	LastTs        int64
	LastGlobalID  string
	LastClientID  string
}

// SyncProtoConversationChunk models a Sync v2 protobuf conversation chunk.
type SyncProtoConversationChunk struct {
	Platform      int
	Conversations []SyncProtoConversation
}

// SyncProtoMessage models a Sync v2 protobuf message entry.
type SyncProtoMessage struct {
	SenderID  string
	ClientID  string
	MsgStatus int
	MsgType   int
	Timestamp int64
	GlobalID  string
	Content   string
}

// SyncProtoPartition models a Sync v2 protobuf partition ("group/<gid>" or "oneone/<gid>").
type SyncProtoPartition struct {
	ID       string
	Messages []SyncProtoMessage
}

// SyncProtoMessageChunk models a Sync v2 protobuf message chunk.
type SyncProtoMessageChunk struct {
	Platform   int
	Partitions []SyncProtoPartition
}

// SyncChunk represents decoded conversations and messages from a Sync v2 response.
type SyncChunk struct {
	Messages       []DecodedMessage
	UnresolvedGIDs []string
	NextCursor     string
}

// AccountContext carries session credentials and transport for one account's Sync v2 run.
type AccountContext struct {
	AccountID  string
	HTTPClient *http.Client
	ChatURL    string
	GIDBaseURL string
	ZpwEnk     string
	IMEI       string
	UserAgent  string
	APIVersion int
	APIType    int
	ChunkData  []byte // Optional pre-fetched zstd+protobuf chunk payload (e.g. from WS 590/592)
}

// WASMFetcher loads validated WASM module bytes from a remote URL.
type WASMFetcher func(ctx context.Context, wasmURL string) ([]byte, error)

// Runner coordinates staggered Sync v2 execution across all Personal Zalo accounts.
type Runner struct {
	sem         *semaphore.Weighted
	fetcher     *netguard.Fetcher
	wasmFetcher WASMFetcher

	mu         sync.Mutex
	cachedHash string
}

// NewRunner creates a Sync v2 Runner with a global 1-permit semaphore.
func NewRunner(fetcher *netguard.Fetcher) *Runner {
	if fetcher == nil {
		fetcher = netguard.NewFetcher()
	}
	return &Runner{
		sem:     semaphore.NewWeighted(1),
		fetcher: fetcher,
	}
}

// SetWASMFetcher overrides remote WASM fetching (used in offline tests).
func (r *Runner) SetWASMFetcher(fn WASMFetcher) {
	r.mu.Lock()
	r.wasmFetcher = fn
	r.mu.Unlock()
}

// RunAccount acquires the global 1-permit Sync v2 semaphore so only one account syncs
// at a time, loads/validates libzproto WASM (if available), decompresses zstd payloads,
// decodes protobuf SyncChunk messages, and batch-resolves Global IDs in chunks of 50.
func (r *Runner) RunAccount(ctx context.Context, ac AccountContext) (SyncChunk, map[string]string, error) {
	if err := r.sem.Acquire(ctx, 1); err != nil {
		return SyncChunk{}, nil, fmt.Errorf("acquire syncv2 semaphore: %w", err)
	}
	defer r.sem.Release(1)

	if len(ac.ChunkData) == 0 {
		// Nothing to inflate if no chunk bytes were supplied; still validate WASM availability when chat URL is configured.
		if ac.ChatURL != "" {
			if _, _, err := r.EnsureWASM(ctx, ac.ChatURL); err != nil {
				return SyncChunk{}, nil, err
			}
		}
		return SyncChunk{}, map[string]string{}, nil
	}

	rawProto, err := DecompressZstd(ac.ChunkData)
	if err != nil {
		return SyncChunk{}, nil, err
	}

	chunk, err := DecodeSyncChunk(rawProto)
	if err != nil {
		if msgChunk, mErr := DecodeMessageSyncChunk(rawProto); mErr == nil && len(msgChunk.Partitions) > 0 {
			chunk = messageChunkToSyncChunk(msgChunk)
		} else {
			return SyncChunk{}, nil, err
		}
	} else if len(chunk.Messages) == 0 && len(chunk.UnresolvedGIDs) == 0 {
		if msgChunk, mErr := DecodeMessageSyncChunk(rawProto); mErr == nil && len(msgChunk.Partitions) > 0 {
			chunk = messageChunkToSyncChunk(msgChunk)
		}
	}

	resolved := map[string]string{}
	if len(chunk.UnresolvedGIDs) > 0 && ac.GIDBaseURL != "" && ac.HTTPClient != nil {
		resolved, err = ResolveGlobalIDs(ctx, ac, chunk.UnresolvedGIDs)
		if err != nil {
			return chunk, nil, err
		}
		for i := range chunk.Messages {
			if gid := chunk.Messages[i].GlobalID; gid != "" {
				if val, ok := resolved[gid]; ok && chunk.Messages[i].ThreadID == "" {
					chunk.Messages[i].ThreadID = val
				}
			}
		}
	}

	return chunk, resolved, nil
}

// EnsureWASM discovers sync-v2-worker.<hash>.js and fetches libs/libzproto_wasm_bg.<hash>.wasm
// via SSRF-hardened netguard.Fetcher (or injected WASMFetcher), verifying it compiles cleanly under wazero.
func (r *Runner) EnsureWASM(ctx context.Context, chatBaseURL string) (string, []byte, error) {
	r.mu.Lock()
	customFetcher := r.wasmFetcher
	cachedHash := r.cachedHash
	r.mu.Unlock()

	if cachedHash != "" {
		return cachedHash, nil, nil
	}

	if customFetcher != nil {
		wasmBytes, err := customFetcher(ctx, strings.TrimRight(chatBaseURL, "/")+"/libs/libzproto_wasm_bg.test.wasm")
		if err != nil {
			return "", nil, err
		}
		if err := ValidateWASMModule(ctx, wasmBytes); err != nil {
			return "", nil, err
		}
		r.mu.Lock()
		r.cachedHash = "test"
		r.mu.Unlock()
		return "test", wasmBytes, nil
	}

	chatURL := strings.TrimRight(chatBaseURL, "/") + "/"
	htmlBytes, _, err := r.fetcher.Fetch(ctx, chatURL, netguard.FetchOptions{
		AllowedHosts: allowedZaloStaticHosts,
		MaxBytes:     4 << 20,
	})
	if err != nil {
		return "", nil, fmt.Errorf("fetch chat html for syncv2 worker: %w", err)
	}

	workerMatch := syncWorkerPattern.FindSubmatch(htmlBytes)
	if len(workerMatch) < 2 {
		return "", nil, errors.New("sync-v2-worker script not found in chat HTML")
	}
	workerURL := string(workerMatch[0])
	workerJS, _, err := r.fetcher.Fetch(ctx, workerURL, netguard.FetchOptions{
		AllowedHosts: allowedZaloStaticHosts,
		MaxBytes:     8 << 20,
	})
	if err != nil {
		return "", nil, fmt.Errorf("fetch sync-v2-worker JS: %w", err)
	}

	wasmMatch := libzprotoPattern.FindSubmatch(workerJS)
	if len(wasmMatch) < 3 {
		return "", nil, errors.New("libzproto_wasm_bg module path not found in worker JS")
	}
	wasmRef := string(wasmMatch[0])
	wasmHash := string(wasmMatch[2])

	workerParsed, err := url.Parse(workerURL)
	if err != nil {
		return "", nil, err
	}
	wasmURL, err := workerParsed.Parse(wasmRef)
	if err != nil {
		return "", nil, err
	}

	wasmBytes, _, err := r.fetcher.Fetch(ctx, wasmURL.String(), netguard.FetchOptions{
		AllowedHosts: allowedZaloStaticHosts,
		MaxBytes:     maxWASMBytes,
	})
	if err != nil {
		return "", nil, fmt.Errorf("fetch libzproto WASM: %w", err)
	}
	if err := ValidateWASMModule(ctx, wasmBytes); err != nil {
		return "", nil, err
	}

	// Retain only cachedHash after validation so up to 16 MiB of raw WASM bytes are not pinned in RAM forever.
	r.mu.Lock()
	r.cachedHash = wasmHash
	r.mu.Unlock()
	return wasmHash, wasmBytes, nil
}

// ValidateWASMModule compiles wasmBytes in a pure-Go wazero runtime to ensure validity.
func ValidateWASMModule(ctx context.Context, wasmBytes []byte) error {
	if len(wasmBytes) < 8 || string(wasmBytes[:4]) != "\x00asm" {
		return errors.New("invalid WASM magic header")
	}
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig())
	defer func() { _ = rt.Close(ctx) }()
	compiled, err := rt.CompileModule(ctx, wasmBytes)
	if err != nil {
		return fmt.Errorf("compile libzproto WASM: %w", err)
	}
	return compiled.Close(ctx)
}

// InvokeWASMFunc instantiates wasmBytes in wazero and invokes a zero-arg or single-i32 exported function.
func InvokeWASMFunc(ctx context.Context, wasmBytes []byte, funcName string, args ...uint64) ([]uint64, error) {
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig())
	defer func() { _ = rt.Close(ctx) }()

	mod, err := rt.Instantiate(ctx, wasmBytes)
	if err != nil {
		return nil, fmt.Errorf("instantiate WASM module: %w", err)
	}
	defer func() { _ = mod.Close(ctx) }()

	fn := mod.ExportedFunction(funcName)
	if fn == nil {
		return nil, fmt.Errorf("WASM function %q not exported", funcName)
	}
	return fn.Call(ctx, args...)
}

var (
	sharedZstdOnce sync.Once
	sharedZstdDec  *zstd.Decoder
	errSharedZstd  error
)

func getSharedZstdDecoder() (*zstd.Decoder, error) {
	sharedZstdOnce.Do(func() {
		sharedZstdDec, errSharedZstd = zstd.NewReader(
			nil,
			zstd.WithDecoderMaxMemory(maxDecompressedSize),
		)
	})
	return sharedZstdDec, errSharedZstd
}

// DecompressZstd inflates a zstd-compressed Sync v2 payload with a strict 32 MiB cap.
func DecompressZstd(compressed []byte) ([]byte, error) {
	dec, err := getSharedZstdDecoder()
	if err != nil {
		return nil, fmt.Errorf("create zstd reader: %w", err)
	}
	out, err := dec.DecodeAll(compressed, nil)
	if err != nil {
		if errors.Is(err, zstd.ErrDecoderSizeExceeded) {
			return nil, fmt.Errorf("decompressed zstd chunk exceeds %d bytes", maxDecompressedSize)
		}
		return nil, fmt.Errorf("decompress zstd chunk: %w", err)
	}
	if len(out) > maxDecompressedSize {
		return nil, fmt.Errorf("decompressed zstd chunk exceeds %d bytes", maxDecompressedSize)
	}
	return out, nil
}

// DecodeSyncChunk decodes a protobuf-encoded Sync2.SyncChunk message using protowire:
// Field 1 (Bytes): repeated Message submessages
// Field 2 (Bytes): repeated string unresolved Global IDs
// Field 3 (Bytes): string nextCursor
func DecodeSyncChunk(raw []byte) (SyncChunk, error) {
	var out SyncChunk
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return SyncChunk{}, fmt.Errorf("parse SyncChunk tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.BytesType {
				return SyncChunk{}, fmt.Errorf("unexpected wire type %d for message", typ)
			}
			v, vn := protowire.ConsumeBytes(b)
			if vn < 0 {
				return SyncChunk{}, fmt.Errorf("parse message bytes: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			msg, err := decodeSyncMessage(v)
			if err != nil {
				return SyncChunk{}, err
			}
			out.Messages = append(out.Messages, msg)
		case 2:
			if typ != protowire.BytesType {
				return SyncChunk{}, fmt.Errorf("unexpected wire type %d for gid", typ)
			}
			s, sn := protowire.ConsumeString(b)
			if sn < 0 {
				return SyncChunk{}, fmt.Errorf("parse gid string: %w", protowire.ParseError(sn))
			}
			b = b[sn:]
			if s != "" {
				out.UnresolvedGIDs = append(out.UnresolvedGIDs, s)
			}
		case 3:
			if typ != protowire.BytesType {
				return SyncChunk{}, fmt.Errorf("unexpected wire type %d for cursor", typ)
			}
			s, sn := protowire.ConsumeString(b)
			if sn < 0 {
				return SyncChunk{}, fmt.Errorf("parse cursor string: %w", protowire.ParseError(sn))
			}
			b = b[sn:]
			out.NextCursor = s
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return SyncChunk{}, fmt.Errorf("skip unknown SyncChunk field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return out, nil
}

func decodeSyncMessage(raw []byte) (DecodedMessage, error) {
	var msg DecodedMessage
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return DecodedMessage{}, fmt.Errorf("parse SyncMessage tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1, 2, 3, 4, 5:
			if typ != protowire.BytesType {
				return DecodedMessage{}, fmt.Errorf("unexpected wire type %d for field %d", typ, num)
			}
			s, sn := protowire.ConsumeString(b)
			if sn < 0 {
				return DecodedMessage{}, fmt.Errorf("parse field %d string: %w", num, protowire.ParseError(sn))
			}
			b = b[sn:]
			switch int(num) {
			case 1:
				msg.ThreadID = s
			case 2:
				msg.MsgID = s
			case 3:
				msg.GlobalID = s
			case 4:
				msg.SenderUID = s
			case 5:
				msg.Content = s
			}
		case 6:
			if typ != protowire.VarintType {
				return DecodedMessage{}, fmt.Errorf("unexpected wire type %d for timestamp", typ)
			}
			v, vn := protowire.ConsumeVarint(b)
			if vn < 0 {
				return DecodedMessage{}, fmt.Errorf("parse timestamp: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			if v > uint64(1<<62) {
				msg.Timestamp = 0
			} else {
				msg.Timestamp = int64(v)
			}
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return DecodedMessage{}, fmt.Errorf("skip SyncMessage field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return msg, nil
}

// SplitSyncFileChunks splits a Zalo Sync v2 file containing concatenated
// [uint32 little-endian length][payload] chunks.
func SplitSyncFileChunks(file []byte) ([][]byte, error) {
	var chunks [][]byte
	offset := 0
	for offset+4 <= len(file) {
		length := int(binary.LittleEndian.Uint32(file[offset : offset+4]))
		offset += 4
		if length < 0 || offset+length > len(file) {
			return nil, errors.New("malformed sync data: truncated chunk")
		}
		cp := make([]byte, length)
		copy(cp, file[offset:offset+length])
		chunks = append(chunks, cp)
		offset += length
	}
	if offset != len(file) {
		return nil, errors.New("malformed sync data: trailing bytes")
	}
	return chunks, nil
}

// DecodeConversationSyncChunk decodes a Sync v2 Conversation.SyncChunk protobuf payload.
func DecodeConversationSyncChunk(raw []byte) (SyncProtoConversationChunk, error) {
	var out SyncProtoConversationChunk
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return SyncProtoConversationChunk{}, fmt.Errorf("parse ConversationChunk tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.VarintType {
				return SyncProtoConversationChunk{}, fmt.Errorf("unexpected wire type %d for platform", typ)
			}
			v, vn := protowire.ConsumeVarint(b)
			if vn < 0 {
				return SyncProtoConversationChunk{}, fmt.Errorf("parse platform: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			out.Platform = int(v) // #nosec G115 -- small enum
		case 2:
			if typ != protowire.BytesType {
				return SyncProtoConversationChunk{}, fmt.Errorf("unexpected wire type %d for conversation", typ)
			}
			v, vn := protowire.ConsumeBytes(b)
			if vn < 0 {
				return SyncProtoConversationChunk{}, fmt.Errorf("parse conversation bytes: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			conv, err := decodeSyncProtoConversation(v)
			if err != nil {
				return SyncProtoConversationChunk{}, err
			}
			out.Conversations = append(out.Conversations, conv)
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return SyncProtoConversationChunk{}, fmt.Errorf("skip ConversationChunk field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return out, nil
}

func decodeSyncProtoConversation(raw []byte) (SyncProtoConversation, error) {
	var c SyncProtoConversation
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return SyncProtoConversation{}, fmt.Errorf("parse Conversation tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.BytesType {
				return SyncProtoConversation{}, fmt.Errorf("unexpected wire type %d for convId", typ)
			}
			s, sn := protowire.ConsumeString(b)
			if sn < 0 {
				return SyncProtoConversation{}, fmt.Errorf("parse convId: %w", protowire.ParseError(sn))
			}
			b = b[sn:]
			c.ConvID = s
		case 2, 3, 4, 5, 6:
			if typ != protowire.VarintType {
				return SyncProtoConversation{}, fmt.Errorf("unexpected wire type %d for conversation field %d", typ, num)
			}
			v, vn := protowire.ConsumeVarint(b)
			if vn < 0 {
				return SyncProtoConversation{}, fmt.Errorf("parse conversation field %d: %w", num, protowire.ParseError(vn))
			}
			b = b[vn:]
			switch int(num) {
			case 2:
				c.ConvType = int(v) // #nosec G115 -- small enum
			case 3:
				c.RespondedByMe = v != 0
			case 4:
				if v <= uint64(1<<62) {
					c.LastTs = int64(v)
				}
			case 5:
				c.LastGlobalID = strconv.FormatUint(v, 10)
			case 6:
				c.LastClientID = strconv.FormatUint(v, 10)
			}
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return SyncProtoConversation{}, fmt.Errorf("skip Conversation field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return c, nil
}

// DecodeMessageSyncChunk decodes a Sync v2 Message.SyncChunk protobuf payload.
func DecodeMessageSyncChunk(raw []byte) (SyncProtoMessageChunk, error) {
	var out SyncProtoMessageChunk
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return SyncProtoMessageChunk{}, fmt.Errorf("parse MessageChunk tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.VarintType {
				return SyncProtoMessageChunk{}, fmt.Errorf("unexpected wire type %d for platform", typ)
			}
			v, vn := protowire.ConsumeVarint(b)
			if vn < 0 {
				return SyncProtoMessageChunk{}, fmt.Errorf("parse platform: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			out.Platform = int(v) // #nosec G115 -- small enum
		case 2:
			if typ != protowire.BytesType {
				return SyncProtoMessageChunk{}, fmt.Errorf("unexpected wire type %d for partition", typ)
			}
			v, vn := protowire.ConsumeBytes(b)
			if vn < 0 {
				return SyncProtoMessageChunk{}, fmt.Errorf("parse partition bytes: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			part, err := decodeSyncProtoPartition(v)
			if err != nil {
				return SyncProtoMessageChunk{}, err
			}
			out.Partitions = append(out.Partitions, part)
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return SyncProtoMessageChunk{}, fmt.Errorf("skip MessageChunk field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return out, nil
}

func decodeSyncProtoPartition(raw []byte) (SyncProtoPartition, error) {
	var p SyncProtoPartition
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return SyncProtoPartition{}, fmt.Errorf("parse Partition tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.BytesType {
				return SyncProtoPartition{}, fmt.Errorf("unexpected wire type %d for partition id", typ)
			}
			s, sn := protowire.ConsumeString(b)
			if sn < 0 {
				return SyncProtoPartition{}, fmt.Errorf("parse partition id: %w", protowire.ParseError(sn))
			}
			b = b[sn:]
			p.ID = s
		case 2:
			if typ != protowire.BytesType {
				return SyncProtoPartition{}, fmt.Errorf("unexpected wire type %d for partition message", typ)
			}
			v, vn := protowire.ConsumeBytes(b)
			if vn < 0 {
				return SyncProtoPartition{}, fmt.Errorf("parse partition message: %w", protowire.ParseError(vn))
			}
			b = b[vn:]
			m, err := decodeSyncProtoMessage(v)
			if err != nil {
				return SyncProtoPartition{}, err
			}
			p.Messages = append(p.Messages, m)
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return SyncProtoPartition{}, fmt.Errorf("skip Partition field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return p, nil
}

func decodeSyncProtoMessage(raw []byte) (SyncProtoMessage, error) {
	var m SyncProtoMessage
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return SyncProtoMessage{}, fmt.Errorf("parse ProtoMessage tag: %w", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1, 7:
			if typ != protowire.BytesType {
				return SyncProtoMessage{}, fmt.Errorf("unexpected wire type %d for proto message field %d", typ, num)
			}
			s, sn := protowire.ConsumeString(b)
			if sn < 0 {
				return SyncProtoMessage{}, fmt.Errorf("parse proto message field %d: %w", num, protowire.ParseError(sn))
			}
			b = b[sn:]
			if num == 1 {
				m.SenderID = s
			} else {
				m.Content = s
			}
		case 2, 3, 4, 5, 6:
			if typ != protowire.VarintType {
				return SyncProtoMessage{}, fmt.Errorf("unexpected wire type %d for proto message field %d", typ, num)
			}
			v, vn := protowire.ConsumeVarint(b)
			if vn < 0 {
				return SyncProtoMessage{}, fmt.Errorf("parse proto message field %d: %w", num, protowire.ParseError(vn))
			}
			b = b[vn:]
			switch int(num) {
			case 2:
				m.ClientID = strconv.FormatUint(v, 10)
			case 3:
				m.MsgStatus = int(v) // #nosec G115 -- small enum
			case 4:
				m.MsgType = int(int32(v)) // #nosec G115 -- protobuf int32 wire
			case 5:
				if v <= uint64(1<<62) {
					m.Timestamp = int64(v)
				}
			case 6:
				m.GlobalID = strconv.FormatInt(int64(v), 10) // #nosec G115 -- protobuf int64 wire
			}
		default:
			fn := protowire.ConsumeFieldValue(num, typ, b)
			if fn < 0 {
				return SyncProtoMessage{}, fmt.Errorf("skip ProtoMessage field %d: %w", num, protowire.ParseError(fn))
			}
			b = b[fn:]
		}
	}
	return m, nil
}

func messageChunkToSyncChunk(mc SyncProtoMessageChunk) SyncChunk {
	var out SyncChunk
	seenGIDs := make(map[string]struct{})
	addGID := func(gid string) {
		if gid == "" {
			return
		}
		if _, ok := seenGIDs[gid]; ok {
			return
		}
		seenGIDs[gid] = struct{}{}
		out.UnresolvedGIDs = append(out.UnresolvedGIDs, gid)
	}
	for _, p := range mc.Partitions {
		threadType := "user"
		gid := p.ID
		if after, ok := strings.CutPrefix(p.ID, "group/"); ok {
			threadType = "group"
			gid = after
		} else if after, ok := strings.CutPrefix(p.ID, "oneone/"); ok {
			gid = after
		}
		addGID(gid)
		for _, m := range p.Messages {
			if m.SenderID != "" {
				addGID(m.SenderID)
			}
			msgID := m.GlobalID
			if msgID == "" || msgID == "0" {
				msgID = m.ClientID
			}
			out.Messages = append(out.Messages, DecodedMessage{
				ThreadType: threadType,
				MsgID:      msgID,
				CliMsgID:   m.ClientID,
				GlobalID:   gid,
				SenderUID:  m.SenderID,
				MsgType:    m.MsgType,
				Status:     m.MsgStatus,
				Content:    m.Content,
				Timestamp:  m.Timestamp,
			})
		}
	}
	return out
}

// SyncMessageTypeToWire maps numeric Sync v2 protobuf msgType codes to Zalo wire msgType strings.
func SyncMessageTypeToWire(msgType int) string {
	switch msgType {
	case 0:
		return "webchat"
	case 1:
		return "chat.photo"
	case 2:
		return "chat.voice"
	case 3:
		return "chat.video.msg"
	case 4:
		return "chat.sticker"
	case 5:
		return "share.file"
	case 6:
		return "chat.doodle"
	case 7:
		return "chat.gif"
	case 8:
		return "chat.ecard"
	case 9:
		return "chat.link"
	case 10:
		return "chat.group.card"
	case 11:
		return "chat.call"
	case 12:
		return "chat.recommended"
	case 18:
		return "chat.location.new"
	case 24:
		return "chat.webcontent"
	case 36:
		return "chat.undo"
	case 53:
		return "chat.webcontent.v2"
	default:
		return "webchat"
	}
}

// ResolveGlobalIDs calls /api/gid/decrypt in batches of at most 50 IDs.
func ResolveGlobalIDs(ctx context.Context, ac AccountContext, gids []string) (map[string]string, error) {
	resolved := make(map[string]string, len(gids))
	if len(gids) == 0 {
		return resolved, nil
	}
	if ac.HTTPClient == nil {
		return nil, errors.New("HTTPClient is required for GID decryption")
	}

	endpoint := strings.TrimRight(ac.GIDBaseURL, "/") + "/api/gid/decrypt"
	apiVer := ac.APIVersion
	if apiVer <= 0 {
		apiVer = 695
	}
	apiType := ac.APIType
	if apiType <= 0 {
		apiType = 30
	}

	for start := 0; start < len(gids); start += gidBatchSize {
		end := min(start+gidBatchSize, len(gids))
		batch := gids[start:end]

		gidsJSON, err := json.Marshal(batch)
		if err != nil {
			return nil, err
		}
		payloadBytes, err := json.Marshal(map[string]any{
			"globalUids": string(gidsJSON),
			"imei":       ac.IMEI,
		})
		if err != nil {
			return nil, err
		}
		encParams, err := crypto.EncryptSessionPayload(ac.ZpwEnk, payloadBytes)
		if err != nil {
			return nil, fmt.Errorf("encrypt gid batch: %w", err)
		}

		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("params", encParams)
		q.Set("zpw_ver", strconv.Itoa(apiVer))
		q.Set("zpw_type", strconv.Itoa(apiType))
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		if ac.UserAgent != "" {
			req.Header.Set("User-Agent", ac.UserAgent)
		}

		resp, err := ac.HTTPClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("get /api/gid/decrypt: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("/api/gid/decrypt HTTP %d", resp.StatusCode)
		}

		data, err := wire.UnwrapEnvelope(body, func(s string) ([]byte, error) {
			return crypto.DecryptSessionPayload(ac.ZpwEnk, s)
		})
		if err != nil {
			return nil, err
		}

		var wrapped struct {
			Data map[string]string `json:"data"`
		}
		if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Data) > 0 {
			maps.Copy(resolved, wrapped.Data)
			continue
		}
		var resMap map[string]string
		if err := json.Unmarshal(data, &resMap); err != nil {
			return nil, fmt.Errorf("decode gid decrypt result: %w", err)
		}
		maps.Copy(resolved, resMap)
	}

	return resolved, nil
}
