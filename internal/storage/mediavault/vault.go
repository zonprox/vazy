// Package mediavault provides encrypted, seekable chunked AEAD (.vzb) media blob storage
// backed by either local disk (<DataDir>/media/) or Cloudflare R2 (via R2StateGateway).
package mediavault

import (
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"
)

const (
	// Magic is the 8-byte file magic prefix for encrypted .vzb media blobs.
	Magic = "VAZYBLB1"
	// Version is the current .vzb format version.
	Version = uint16(1)
	// ChunkSize is the plaintext chunk size (64 KiB) for seekable AES-256-GCM encryption.
	ChunkSize = uint32(65536)
	// BaseNonceSize is the 12-byte GCM base nonce stored in the .vzb header.
	BaseNonceSize = 12
	// HeaderSize is the fixed 34-byte .vzb header length (8 + 2 + 4 + 12 + 8).
	HeaderSize = 34
	// ChunkTagSize is the AES-256-GCM authentication tag size per chunk.
	ChunkTagSize = 16
	// EncryptedChunkSize is the ciphertext size of a full 64 KiB chunk (65552 bytes).
	EncryptedChunkSize = int64(ChunkSize) + ChunkTagSize
	// GlobalStickerScope is the AAD and storage prefix scope for globally deduplicated stickers.
	GlobalStickerScope = "sticker"

	blobKeySalt          = "vazy-media-blob-v1"
	blobKeyInfo          = "aead-key"
	defaultHotCacheBytes = int64(512) << 20
)

var (
	// ErrBlobNotFound indicates the requested blob does not exist in the backend.
	ErrBlobNotFound = errors.New("media blob not found")
	// ErrBlobCorrupt indicates failed .vzb header validation, size verification, or GCM authentication.
	ErrBlobCorrupt = errors.New("media blob corrupt or authentication failed")
	// ErrInvalidRange indicates a syntactically invalid HTTP Range header or negative byte bounds.
	ErrInvalidRange = errors.New("invalid byte range")
	// ErrRangeUnsatisfiable indicates a byte range outside the plaintext size of the blob.
	ErrRangeUnsatisfiable = errors.New("byte range not satisfiable")
	// ErrInvalidStorageKey indicates a malformed or unsafe media storage key.
	ErrInvalidStorageKey = errors.New("invalid media storage key")

	storageKeyRegex = regexp.MustCompile(`^(?:sticker|[0-9a-f]{32})/[0-9a-f]{2}/[0-9a-f]{64}\.vzb$`)
)

// BlobObjectInfo describes an encrypted .vzb object stored in a BlobBackend.
type BlobObjectInfo struct {
	Key  string `json:"key"`
	Size int64  `json:"size"`
}

// BlobListPage holds a single page of listed blob objects from a BlobBackend.
type BlobListPage struct {
	Objects   []BlobObjectInfo
	Truncated bool
	Cursor    string
}

// BlobBackend abstracts encrypted .vzb object persistence over local disk or Cloudflare R2.
type BlobBackend interface {
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	OpenRange(ctx context.Context, key string, start, end int64) (io.ReadCloser, int64, error)
	Head(ctx context.Context, key string) (int64, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix, cursor string, limit int) (BlobListPage, error)
}

// SealedBlob describes an encrypted blob written by Vault.SealStream.
type SealedBlob struct {
	StorageKey     string
	SHA256         string
	PlaintextSize  int64
	CiphertextSize int64
}

// Header represents the parsed 34-byte .vzb seekable chunked AEAD header.
type Header struct {
	Version       uint16
	ChunkSize     uint32
	BaseNonce     [BaseNonceSize]byte
	PlaintextSize uint64
}

// Vault encrypts and decrypts seekable chunked .vzb media blobs using AES-256-GCM
// with HKDF-SHA256 key derivation and per-chunk account/sticker AAD binding.
type Vault struct {
	aead    cipher.AEAD
	backend BlobBackend
	tempDir string
}

// NewVault constructs a MediaVault from masterKey (>= 32 bytes) and backend.
func NewVault(masterKey []byte, backend BlobBackend, tempDir string) (*Vault, error) {
	if len(masterKey) < 32 {
		return nil, errors.New("masterKey must be at least 32 bytes")
	}
	if backend == nil {
		return nil, errors.New("backend must not be nil")
	}
	derivedKey, err := hkdf.Key(sha256.New, masterKey, []byte(blobKeySalt), blobKeyInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("derive media blob key: %w", err)
	}
	block, err := aes.NewCipher(derivedKey)
	if err != nil {
		return nil, fmt.Errorf("create media blob cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create media blob GCM: %w", err)
	}

	resolvedTmp := strings.TrimSpace(tempDir)
	if resolvedTmp == "" {
		if tp, ok := backend.(interface{ TempDir() string }); ok {
			resolvedTmp = tp.TempDir()
		}
	}
	if resolvedTmp == "" {
		resolvedTmp = os.TempDir()
	}
	if err := os.MkdirAll(resolvedTmp, 0o750); err != nil {
		return nil, fmt.Errorf("create mediavault temp dir: %w", err)
	}

	return &Vault{
		aead:    aead,
		backend: backend,
		tempDir: filepath.Clean(resolvedTmp),
	}, nil
}

// Backend returns the underlying BlobBackend.
func (v *Vault) Backend() BlobBackend {
	return v.backend
}

// ScopeAccountID normalizes an account ID for AAD binding ("sticker" when empty).
func ScopeAccountID(accountID string) string {
	trimmed := strings.TrimSpace(accountID)
	if trimmed == "" {
		return GlobalStickerScope
	}
	return trimmed
}

// AccountHash returns the directory prefix for an account ("sticker" when empty,
// or the first 32 hex chars of SHA-256("acct:" + accountID)).
func AccountHash(accountID string) string {
	trimmed := strings.TrimSpace(accountID)
	if trimmed == "" {
		return GlobalStickerScope
	}
	sum := sha256.Sum256([]byte("acct:" + trimmed))
	return hex.EncodeToString(sum[:])[:32]
}

// BuildStorageKey returns the canonical relative storage key <acct_hash>/<sha256[0:2]>/<sha256>.vzb.
func BuildStorageKey(accountID, sha256Hex string) (string, error) {
	acctHash := AccountHash(accountID)
	shaLower := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(shaLower) != 64 {
		return "", ErrInvalidStorageKey
	}
	key := acctHash + "/" + shaLower[:2] + "/" + shaLower + ".vzb"
	if !ValidateStorageKey(key) {
		return "", ErrInvalidStorageKey
	}
	return key, nil
}

// ValidateStorageKey verifies that key strictly matches the safe .vzb layout without traversal characters.
func ValidateStorageKey(key string) bool {
	if strings.Contains(key, "%") || strings.Contains(key, "..") || strings.Contains(key, "\\") || strings.ContainsRune(key, 0) {
		return false
	}
	return storageKeyRegex.MatchString(key)
}

// ExpectedCiphertextSize computes the exact .vzb file size for a given plaintext size.
func ExpectedCiphertextSize(plainSize int64) (int64, error) {
	if plainSize < 0 {
		return 0, errors.New("plaintext size must be non-negative")
	}
	if plainSize == 0 {
		return int64(HeaderSize) + ChunkTagSize, nil
	}
	numChunks := (plainSize-1)/int64(ChunkSize) + 1
	return int64(HeaderSize) + plainSize + numChunks*ChunkTagSize, nil
}

// SealStream reads plaintext from src in O(1) RAM (64 KiB chunks), computes SHA-256 and
// plaintext size, encrypts into a seekable .vzb temporary file with a fresh CSPRNG baseNonce,
// patches the header PlaintextSize, and stores the object in the configured BlobBackend.
func (v *Vault) SealStream(ctx context.Context, accountID string, src io.Reader) (SealedBlob, error) {
	if v == nil || v.aead == nil || v.backend == nil {
		return SealedBlob{}, errors.New("mediavault is not initialized")
	}
	if src == nil {
		return SealedBlob{}, errors.New("source reader must not be nil")
	}

	var baseNonce [BaseNonceSize]byte
	if _, err := io.ReadFull(rand.Reader, baseNonce[:]); err != nil {
		return SealedBlob{}, fmt.Errorf("generate base nonce: %w", err)
	}

	tmpDirRoot, err := os.OpenRoot(v.tempDir)
	if err != nil {
		return SealedBlob{}, fmt.Errorf("open temp root: %w", err)
	}
	defer func() { _ = tmpDirRoot.Close() }()

	tmpName := "vzb-" + uuid.NewV7().String() + ".tmp"
	tmpFile, err := tmpDirRoot.OpenFile(tmpName, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return SealedBlob{}, fmt.Errorf("create temp blob file: %w", err)
	}
	defer func() {
		_ = tmpFile.Close()
		_ = tmpDirRoot.Remove(tmpName)
	}()

	// Write initial 34-byte header placeholder; PlaintextSize is patched before upload.
	var hdrBuf [HeaderSize]byte
	encodeHeader(hdrBuf[:], baseNonce, 0)
	if _, err := tmpFile.Write(hdrBuf[:]); err != nil {
		return SealedBlob{}, fmt.Errorf("write header placeholder: %w", err)
	}

	// Wait: AAD includes sha256Hex of the full plaintext, which is only known after reading all of src!
	// Therefore, to authenticate every chunk with sha256Hex without double-buffering in RAM,
	// we stream src to a plaintext temp file (computing SHA-256 on the fly) OR compute SHA-256 while
	// spooling to a temporary unencrypted file in tempDir, then encrypt chunk-by-chunk with O(1) RAM!
	// Wait: encrypting directly from the spooled reader avoids keeping plaintext on disk after cleanup,
	// and uses strictly O(1) (~128 KiB) RAM regardless of media size (up to 500 MiB video).
	plainName := "plain-" + uuid.NewV7().String() + ".tmp"
	plainFile, err := tmpDirRoot.OpenFile(plainName, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return SealedBlob{}, fmt.Errorf("create temp plaintext spool: %w", err)
	}
	defer func() {
		_ = plainFile.Close()
		_ = tmpDirRoot.Remove(plainName)
	}()

	hasher := sha256.New()
	plainSize, err := io.Copy(io.MultiWriter(plainFile, hasher), src)
	if err != nil {
		return SealedBlob{}, fmt.Errorf("spool plaintext stream: %w", err)
	}
	if _, err := plainFile.Seek(0, io.SeekStart); err != nil {
		return SealedBlob{}, fmt.Errorf("rewind plaintext spool: %w", err)
	}

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	scopeAcct := ScopeAccountID(accountID)
	storageKey, err := BuildStorageKey(accountID, shaHex)
	if err != nil {
		return SealedBlob{}, err
	}

	// Write final 34-byte header at offset 0.
	if plainSize < 0 {
		return SealedBlob{}, errors.New("plaintext size must be non-negative")
	}
	encodeHeader(hdrBuf[:], baseNonce, uint64(plainSize))
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		return SealedBlob{}, fmt.Errorf("seek header: %w", err)
	}
	if _, err := tmpFile.Write(hdrBuf[:]); err != nil {
		return SealedBlob{}, fmt.Errorf("write final header: %w", err)
	}

	plainBuf := make([]byte, ChunkSize)
	cipherBuf := make([]byte, 0, EncryptedChunkSize)
	var chunkIdx uint64

	if plainSize == 0 {
		nonce := deriveChunkNonce(baseNonce, 0)
		aad := buildChunkAAD(scopeAcct, shaHex, 0, 1)
		cipherBuf = v.aead.Seal(cipherBuf[:0], nonce[:], nil, aad)
		if _, err := tmpFile.Write(cipherBuf); err != nil {
			return SealedBlob{}, fmt.Errorf("write empty final chunk: %w", err)
		}
	} else {
		var writtenPlain int64
		for writtenPlain < plainSize {
			if err := ctx.Err(); err != nil {
				return SealedBlob{}, err
			}
			toRead := int(min(int64(ChunkSize), plainSize-writtenPlain))
			if _, err := io.ReadFull(plainFile, plainBuf[:toRead]); err != nil {
				return SealedBlob{}, fmt.Errorf("read plaintext chunk %d: %w", chunkIdx, err)
			}
			writtenPlain += int64(toRead)
			isFinal := 0
			if writtenPlain == plainSize {
				isFinal = 1
			}
			nonce := deriveChunkNonce(baseNonce, chunkIdx)
			aad := buildChunkAAD(scopeAcct, shaHex, chunkIdx, isFinal)
			cipherBuf = v.aead.Seal(cipherBuf[:0], nonce[:], plainBuf[:toRead], aad)
			if _, err := tmpFile.Write(cipherBuf); err != nil {
				return SealedBlob{}, fmt.Errorf("write encrypted chunk %d: %w", chunkIdx, err)
			}
			chunkIdx++
		}
	}

	if err := tmpFile.Sync(); err != nil {
		return SealedBlob{}, fmt.Errorf("sync encrypted blob: %w", err)
	}
	cipherSize, err := ExpectedCiphertextSize(plainSize)
	if err != nil {
		return SealedBlob{}, err
	}
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		return SealedBlob{}, fmt.Errorf("rewind encrypted blob: %w", err)
	}

	if err := v.backend.Put(ctx, storageKey, tmpFile, cipherSize); err != nil {
		return SealedBlob{}, fmt.Errorf("store blob %s: %w", storageKey, err)
	}

	return SealedBlob{
		StorageKey:     storageKey,
		SHA256:         shaHex,
		PlaintextSize:  plainSize,
		CiphertextSize: cipherSize,
	}, nil
}

// ReadRange decrypts plaintext bytes [start, end] (inclusive) from storageKey using O(1) RAM
// and writes them directly to dst. If end < 0, it reads from start through expectedPlainSize-1.
func (v *Vault) ReadRange(ctx context.Context, storageKey, accountID, sha256Hex string, expectedPlainSize, start, end int64, dst io.Writer) error {
	if v == nil || v.aead == nil || v.backend == nil {
		return errors.New("mediavault is not initialized")
	}
	if !ValidateStorageKey(storageKey) {
		return ErrInvalidStorageKey
	}
	if expectedPlainSize < 0 {
		return fmt.Errorf("%w: negative expected plaintext size", ErrBlobCorrupt)
	}
	if start < 0 {
		return ErrInvalidRange
	}
	if dst == nil {
		return errors.New("destination writer must not be nil")
	}

	expectedCipherSize, err := ExpectedCiphertextSize(expectedPlainSize)
	if err != nil {
		return err
	}
	scopeAcct := ScopeAccountID(accountID)
	shaLower := strings.ToLower(strings.TrimSpace(sha256Hex))

	if expectedPlainSize == 0 {
		if start > 0 || end >= 0 {
			return ErrRangeUnsatisfiable
		}
		rc, totalCipherSize, err := v.backend.OpenRange(ctx, storageKey, 0, expectedCipherSize-1)
		if err != nil {
			return err
		}
		defer func() { _ = rc.Close() }()
		if totalCipherSize != expectedCipherSize {
			return fmt.Errorf("%w: ciphertext size %d != expected %d", ErrBlobCorrupt, totalCipherSize, expectedCipherSize)
		}
		hdr, err := readAndVerifyHeader(rc, 0)
		if err != nil {
			return err
		}
		var tagOnly [ChunkTagSize]byte
		if _, err := io.ReadFull(rc, tagOnly[:]); err != nil {
			return fmt.Errorf("%w: truncated empty chunk: %w", ErrBlobCorrupt, err)
		}
		nonce := deriveChunkNonce(hdr.BaseNonce, 0)
		aad := buildChunkAAD(scopeAcct, shaLower, 0, 1)
		if _, err := v.aead.Open(nil, nonce[:], tagOnly[:], aad); err != nil {
			return fmt.Errorf("%w: %w", ErrBlobCorrupt, err)
		}
		return nil
	}

	if start >= expectedPlainSize {
		return ErrRangeUnsatisfiable
	}
	if end < 0 || end >= expectedPlainSize {
		end = expectedPlainSize - 1
	}
	if end < start {
		return ErrInvalidRange
	}

	totalChunks := (expectedPlainSize-1)/int64(ChunkSize) + 1
	firstChunk := start / int64(ChunkSize)
	lastChunk := end / int64(ChunkSize)

	var (
		hdr Header
		rc  io.ReadCloser
	)

	if firstChunk == 0 {
		spanEnd := min(expectedCipherSize-1, int64(HeaderSize)+(lastChunk+1)*EncryptedChunkSize-1)
		var totalCipherSize int64
		rc, totalCipherSize, err = v.backend.OpenRange(ctx, storageKey, 0, spanEnd)
		if err != nil {
			return err
		}
		defer func() { _ = rc.Close() }()
		if totalCipherSize != expectedCipherSize {
			return fmt.Errorf("%w: ciphertext size %d != expected %d", ErrBlobCorrupt, totalCipherSize, expectedCipherSize)
		}
		hdr, err = readAndVerifyHeader(rc, uint64(expectedPlainSize))
		if err != nil {
			return err
		}
	} else {
		hrc, totalCipherSize, err := v.backend.OpenRange(ctx, storageKey, 0, int64(HeaderSize)-1)
		if err != nil {
			return err
		}
		if totalCipherSize != expectedCipherSize {
			_ = hrc.Close()
			return fmt.Errorf("%w: ciphertext size %d != expected %d", ErrBlobCorrupt, totalCipherSize, expectedCipherSize)
		}
		hdr, err = readAndVerifyHeader(hrc, uint64(expectedPlainSize))
		_ = hrc.Close()
		if err != nil {
			return err
		}

		spanStart := int64(HeaderSize) + firstChunk*EncryptedChunkSize
		spanEnd := min(expectedCipherSize-1, int64(HeaderSize)+(lastChunk+1)*EncryptedChunkSize-1)
		var totalCipherSize2 int64
		rc, totalCipherSize2, err = v.backend.OpenRange(ctx, storageKey, spanStart, spanEnd)
		if err != nil {
			return err
		}
		defer func() { _ = rc.Close() }()
		if totalCipherSize2 != expectedCipherSize {
			return fmt.Errorf("%w: ciphertext size %d != expected %d", ErrBlobCorrupt, totalCipherSize2, expectedCipherSize)
		}
	}

	cipherBuf := make([]byte, EncryptedChunkSize)
	plainBuf := make([]byte, 0, ChunkSize)

	for chunkIdx := firstChunk; chunkIdx <= lastChunk; chunkIdx++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunkPlainStart := chunkIdx * int64(ChunkSize)
		chunkPlainLen := min(int64(ChunkSize), expectedPlainSize-chunkPlainStart)
		chunkCipherLen := int(chunkPlainLen) + ChunkTagSize

		if _, err := io.ReadFull(rc, cipherBuf[:chunkCipherLen]); err != nil {
			return fmt.Errorf("%w: read chunk %d: %w", ErrBlobCorrupt, chunkIdx, err)
		}

		isFinal := 0
		if chunkIdx == totalChunks-1 {
			isFinal = 1
		}
		uIdx := uint64(chunkIdx)
		nonce := deriveChunkNonce(hdr.BaseNonce, uIdx)
		aad := buildChunkAAD(scopeAcct, shaLower, uIdx, isFinal)
		plainChunk, err := v.aead.Open(plainBuf[:0], nonce[:], cipherBuf[:chunkCipherLen], aad)
		if err != nil {
			return fmt.Errorf("%w: chunk %d authentication failed: %w", ErrBlobCorrupt, chunkIdx, err)
		}

		sliceStart := int64(0)
		if chunkIdx == firstChunk {
			sliceStart = start - chunkPlainStart
		}
		sliceEnd := chunkPlainLen
		if chunkIdx == lastChunk {
			sliceEnd = end - chunkPlainStart + 1
		}
		if _, err := dst.Write(plainChunk[sliceStart:sliceEnd]); err != nil {
			return fmt.Errorf("write decrypted slice: %w", err)
		}
	}

	// If the backend returned a hot-cache tee reader, mark verified ONLY after every requested
	// chunk passed AES-256-GCM authentication (including the final chunk) so corrupt R2 bytes
	// are never promoted into the local hot cache.
	if verifier, ok := rc.(interface{ MarkVerified() }); ok && lastChunk == totalChunks-1 {
		verifier.MarkVerified()
	}

	return nil
}

// ParseByteRange parses an RFC 9110 single-range HTTP Range header ("bytes=start-end",
// "bytes=start-", or "bytes=-suffix") against totalSize.
func ParseByteRange(header string, totalSize int64) (start, end int64, hasRange bool, err error) {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		if totalSize <= 0 {
			return 0, -1, false, nil
		}
		return 0, totalSize - 1, false, nil
	}
	if len(trimmed) < 6 || !strings.EqualFold(trimmed[:6], "bytes=") {
		return 0, 0, true, ErrInvalidRange
	}
	spec := strings.TrimSpace(trimmed[6:])
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, true, ErrInvalidRange
	}
	left, right, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, true, ErrInvalidRange
	}
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" && right == "" {
		return 0, 0, true, ErrInvalidRange
	}

	if left == "" {
		suffix, parseErr := strconv.ParseInt(right, 10, 64)
		if parseErr != nil || suffix <= 0 {
			return 0, 0, true, ErrInvalidRange
		}
		if totalSize <= 0 {
			return 0, 0, true, ErrRangeUnsatisfiable
		}
		if suffix >= totalSize {
			return 0, totalSize - 1, true, nil
		}
		return totalSize - suffix, totalSize - 1, true, nil
	}

	startVal, parseErr := strconv.ParseInt(left, 10, 64)
	if parseErr != nil || startVal < 0 {
		return 0, 0, true, ErrInvalidRange
	}
	if right == "" {
		if totalSize <= 0 || startVal >= totalSize {
			return 0, 0, true, ErrRangeUnsatisfiable
		}
		return startVal, totalSize - 1, true, nil
	}

	endVal, parseErr := strconv.ParseInt(right, 10, 64)
	if parseErr != nil || endVal < startVal {
		return 0, 0, true, ErrInvalidRange
	}
	if totalSize <= 0 || startVal >= totalSize {
		return 0, 0, true, ErrRangeUnsatisfiable
	}
	if endVal >= totalSize {
		endVal = totalSize - 1
	}
	return startVal, endVal, true, nil
}

func encodeHeader(dst []byte, baseNonce [BaseNonceSize]byte, plainSize uint64) {
	copy(dst[0:8], Magic)
	binary.BigEndian.PutUint16(dst[8:10], Version)
	binary.BigEndian.PutUint32(dst[10:14], ChunkSize)
	copy(dst[14:26], baseNonce[:])
	binary.BigEndian.PutUint64(dst[26:34], plainSize)
}

func readAndVerifyHeader(r io.Reader, expectedPlainSize uint64) (Header, error) {
	var buf [HeaderSize]byte
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return Header{}, fmt.Errorf("%w: truncated header: %w", ErrBlobCorrupt, err)
	}
	if string(buf[0:8]) != Magic {
		return Header{}, fmt.Errorf("%w: invalid magic", ErrBlobCorrupt)
	}
	ver := binary.BigEndian.Uint16(buf[8:10])
	if ver != Version {
		return Header{}, fmt.Errorf("%w: unsupported version %d", ErrBlobCorrupt, ver)
	}
	chunkSz := binary.BigEndian.Uint32(buf[10:14])
	if chunkSz != ChunkSize {
		return Header{}, fmt.Errorf("%w: unexpected chunk size %d", ErrBlobCorrupt, chunkSz)
	}
	var hdr Header
	hdr.Version = ver
	hdr.ChunkSize = chunkSz
	copy(hdr.BaseNonce[:], buf[14:26])
	hdr.PlaintextSize = binary.BigEndian.Uint64(buf[26:34])
	if hdr.PlaintextSize != expectedPlainSize {
		return Header{}, fmt.Errorf("%w: header plaintext size %d != expected %d", ErrBlobCorrupt, hdr.PlaintextSize, expectedPlainSize)
	}
	return hdr, nil
}

func deriveChunkNonce(baseNonce [BaseNonceSize]byte, chunkIndex uint64) [BaseNonceSize]byte {
	var nonce [BaseNonceSize]byte
	copy(nonce[:], baseNonce[:])
	tail := binary.BigEndian.Uint64(baseNonce[4:12]) ^ chunkIndex
	binary.BigEndian.PutUint64(nonce[4:12], tail)
	return nonce
}

func buildChunkAAD(scopeAccountID, sha256Hex string, chunkIndex uint64, isFinal int) []byte {
	return fmt.Appendf(nil, "media_blob|1|%s|%s|%d|%d", scopeAccountID, sha256Hex, chunkIndex, isFinal)
}

// LocalBackend stores encrypted .vzb blobs under <DataDir>/media/.
type LocalBackend struct {
	mediaDir string
	root     *os.Root
	mu       sync.Mutex
}

// NewLocalBackend initializes a LocalBackend storing blobs under filepath.Join(dataDir, "media").
func NewLocalBackend(dataDir string) (*LocalBackend, error) {
	cleanData := filepath.Clean(strings.TrimSpace(dataDir))
	if cleanData == "" || cleanData == "." {
		return nil, errors.New("dataDir must not be empty")
	}
	mediaDir := filepath.Join(cleanData, "media")
	if err := os.MkdirAll(mediaDir, 0o750); err != nil {
		return nil, fmt.Errorf("create media directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(mediaDir, ".tmp"), 0o750); err != nil {
		return nil, fmt.Errorf("create media temp directory: %w", err)
	}
	root, err := os.OpenRoot(mediaDir)
	if err != nil {
		return nil, fmt.Errorf("open media root: %w", err)
	}
	return &LocalBackend{
		mediaDir: mediaDir,
		root:     root,
	}, nil
}

// Close releases the underlying os.Root directory handle.
func (b *LocalBackend) Close() error {
	if b == nil || b.root == nil {
		return nil
	}
	return b.root.Close()
}

const localTmpDir = ".tmp"

// TempDir returns the writable temporary directory inside <DataDir>/media/.tmp.
func (b *LocalBackend) TempDir() string {
	return filepath.Join(b.mediaDir, localTmpDir)
}

// Put writes an encrypted blob atomically to <DataDir>/media/<key>.
func (b *LocalBackend) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidateStorageKey(key) {
		return ErrInvalidStorageKey
	}
	if r == nil {
		return errors.New("reader must not be nil")
	}

	dir := path.Dir(key)
	if err := b.root.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create blob directory %s: %w", dir, err)
	}

	tmpRel := ".tmp/put-" + uuid.NewV7().String() + ".tmp"
	f, err := b.root.OpenFile(tmpRel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("create temp blob: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = b.root.Remove(tmpRel)
		}
	}()

	var written int64
	if size >= 0 {
		written, err = io.Copy(f, io.LimitReader(r, size))
	} else {
		written, err = io.Copy(f, r)
	}
	if err != nil {
		return fmt.Errorf("write blob: %w", err)
	}
	if size >= 0 && written != size {
		return fmt.Errorf("short write for blob %s: wrote %d, want %d", key, written, size)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync blob: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close blob: %w", err)
	}
	if err := b.root.Rename(tmpRel, key); err != nil {
		_ = b.root.Remove(tmpRel)
		return fmt.Errorf("commit blob %s: %w", key, err)
	}
	cleanup = false
	return nil
}

// OpenRange opens a byte-range reader over a local .vzb blob file.
func (b *LocalBackend) OpenRange(ctx context.Context, key string, start, end int64) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if !ValidateStorageKey(key) {
		return nil, 0, ErrInvalidStorageKey
	}
	if start < 0 {
		return nil, 0, ErrInvalidRange
	}
	f, err := b.root.Open(key)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, ErrBlobNotFound
		}
		return nil, 0, fmt.Errorf("open blob %s: %w", key, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("stat blob %s: %w", key, err)
	}
	totalSize := info.Size()
	if end < 0 || end >= totalSize {
		end = totalSize - 1
	}
	if totalSize == 0 || start >= totalSize || end < start {
		_ = f.Close()
		return nil, totalSize, ErrRangeUnsatisfiable
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, totalSize, fmt.Errorf("seek blob %s: %w", key, err)
	}
	limit := end - start + 1
	return &limitedReadCloser{
		Reader: io.LimitReader(f, limit),
		Closer: f,
	}, totalSize, nil
}

// Head returns the total encrypted blob size on local disk.
func (b *LocalBackend) Head(ctx context.Context, key string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !ValidateStorageKey(key) {
		return 0, ErrInvalidStorageKey
	}
	info, err := b.root.Stat(key)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, ErrBlobNotFound
		}
		return 0, fmt.Errorf("stat blob %s: %w", key, err)
	}
	return info.Size(), nil
}

// Delete removes a blob file from local disk (no-op if already absent).
func (b *LocalBackend) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidateStorageKey(key) {
		return ErrInvalidStorageKey
	}
	if err := b.root.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete blob %s: %w", key, err)
	}
	return nil
}

// List enumerates .vzb blob files matching prefix on local disk.
func (b *LocalBackend) List(ctx context.Context, prefix, cursor string, limit int) (BlobListPage, error) {
	if err := ctx.Err(); err != nil {
		return BlobListPage{}, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	cleanPrefix := strings.TrimPrefix(path.Clean("/"+prefix), "/")
	if cleanPrefix == "." {
		cleanPrefix = ""
	}

	var all []BlobObjectInfo
	err := fs.WalkDir(b.root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return fs.SkipDir
			}
			return walkErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if rel == localTmpDir {
				return fs.SkipDir
			}
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if !ValidateStorageKey(slashRel) {
			return nil
		}
		if cleanPrefix != "" && !strings.HasPrefix(slashRel, cleanPrefix) {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			all = append(all, BlobObjectInfo{Key: slashRel, Size: info.Size()})
		}
		return nil
	})
	if err != nil {
		return BlobListPage{}, fmt.Errorf("walk local media blobs: %w", err)
	}

	slices.SortFunc(all, func(a, b BlobObjectInfo) int { return cmp.Compare(a.Key, b.Key) })
	startIdx := 0
	if cursor != "" {
		idx, found := slices.BinarySearchFunc(all, cursor, func(a BlobObjectInfo, target string) int {
			return cmp.Compare(a.Key, target)
		})
		if found {
			startIdx = idx + 1
		} else {
			startIdx = idx
		}
	}
	if startIdx >= len(all) {
		return BlobListPage{}, nil
	}
	endIdx := min(len(all), startIdx+limit)
	page := BlobListPage{
		Objects:   all[startIdx:endIdx],
		Truncated: endIdx < len(all),
	}
	if page.Truncated && len(page.Objects) > 0 {
		page.Cursor = page.Objects[len(page.Objects)-1].Key
	}
	return page, nil
}

// TotalBytes returns the total byte size of all stored .vzb files on local disk
// in a single WalkDir pass (O(N) instead of O(N^2) paginated List calls).
func (b *LocalBackend) TotalBytes(ctx context.Context) (int64, error) {
	if b == nil || b.root == nil {
		return 0, nil
	}
	var total int64
	err := fs.WalkDir(b.root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return fs.SkipDir
			}
			return walkErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if rel == localTmpDir {
				return fs.SkipDir
			}
			return nil
		}
		if !ValidateStorageKey(filepath.ToSlash(rel)) {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("walk local media total bytes: %w", err)
	}
	return total, nil
}

func (b *LocalBackend) touch(key string) {
	if b == nil || !ValidateStorageKey(key) {
		return
	}
	now := time.Now()
	_ = b.root.Chtimes(key, now, now)
}

func (b *LocalBackend) enforceMaxBytes(ctx context.Context, maxBytes int64) {
	if b == nil || maxBytes <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	type diskItem struct {
		key     string
		size    int64
		modTime time.Time
	}
	var items []diskItem
	var total int64
	_ = fs.WalkDir(b.root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil {
			return fs.SkipDir
		}
		if d.IsDir() {
			if rel == ".tmp" {
				return fs.SkipDir
			}
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if !ValidateStorageKey(slashRel) {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
			items = append(items, diskItem{
				key:     slashRel,
				size:    info.Size(),
				modTime: info.ModTime(),
			})
		}
		return nil
	})
	if total <= maxBytes {
		return
	}

	target := maxBytes * 80 / 100
	slices.SortFunc(items, func(a, b diskItem) int {
		return a.modTime.Compare(b.modTime)
	})
	for _, it := range items {
		if total <= target {
			break
		}
		if err := b.root.Remove(it.key); err == nil || errors.Is(err, fs.ErrNotExist) {
			total -= it.size
		}
	}
}

// R2Backend persists encrypted .vzb blobs to Cloudflare R2 via R2StateGateway
// while maintaining a bounded local disk LRU hot cache under <DataDir>/media/.
type R2Backend struct {
	endpoint       *url.URL
	client         *http.Client
	local          *LocalBackend
	maxHotBytes    atomic.Int64
	localUsedBytes atomic.Int64
	evictRunning   atomic.Bool
	evictWG        sync.WaitGroup
}

const maxR2ListResponseBytes = 4 << 20 // 4 MiB hard cap on R2 List JSON response

// NewR2Backend initializes an R2Backend using endpoint (e.g. "http://r2.vazy.internal/blobs")
// and a bounded local hot cache under <dataDir>/media/.
func NewR2Backend(endpoint, dataDir string, maxHotCacheBytes int64) (*R2Backend, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if trimmed == "" {
		return nil, errors.New("r2 blobs endpoint must not be empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid r2 blobs endpoint %q", endpoint)
	}
	local, err := NewLocalBackend(dataDir)
	if err != nil {
		return nil, err
	}
	if maxHotCacheBytes <= 0 {
		maxHotCacheBytes = defaultHotCacheBytes
	}
	var transport *http.Transport
	if baseTransport, ok := http.DefaultTransport.(*http.Transport); ok && baseTransport != nil {
		transport = baseTransport.Clone()
	} else {
		transport = &http.Transport{}
	}
	transport.MaxIdleConns = 64
	transport.MaxIdleConnsPerHost = 16
	rb := &R2Backend{
		endpoint: parsed,
		client: &http.Client{
			Timeout:   60 * time.Second,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		local: local,
	}
	rb.maxHotBytes.Store(maxHotCacheBytes)
	if initialBytes, szErr := local.TotalBytes(context.Background()); szErr == nil {
		rb.localUsedBytes.Store(initialBytes)
	}
	return rb, nil
}

func attachR2GatewayAuth(req *http.Request) {
	if tok := os.Getenv("VAZY_R2_GATEWAY_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
}

func (b *R2Backend) noteLocalCacheAdd(ctx context.Context, size int64) {
	if size <= 0 {
		return
	}
	used := b.localUsedBytes.Add(size)
	maxHot := b.maxHotBytes.Load()
	if maxHot <= 0 || used <= maxHot {
		return
	}
	if !b.evictRunning.CompareAndSwap(false, true) {
		return
	}
	baseCtx := context.WithoutCancel(ctx)
	b.evictWG.Go(func() {
		defer b.evictRunning.Store(false)
		evictCtx, cancel := context.WithTimeout(baseCtx, 30*time.Second)
		defer cancel()
		b.local.enforceMaxBytes(evictCtx, b.maxHotBytes.Load())
		if after, err := b.local.TotalBytes(evictCtx); err == nil {
			b.localUsedBytes.Store(after)
		}
	})
}

func (b *R2Backend) subLocalUsedBytes(delta int64) {
	if delta <= 0 {
		return
	}
	for {
		cur := b.localUsedBytes.Load()
		next := max(int64(0), cur-delta)
		if b.localUsedBytes.CompareAndSwap(cur, next) {
			return
		}
	}
}

// Close waits for any in-flight hot-cache eviction goroutines and closes the local hot cache handle.
func (b *R2Backend) Close() error {
	if b == nil {
		return nil
	}
	b.evictWG.Wait()
	if b.local == nil {
		return nil
	}
	return b.local.Close()
}

// TempDir returns the local writable temp directory.
func (b *R2Backend) TempDir() string {
	return b.local.TempDir()
}

// LocalCache returns the local hot cache backend.
func (b *R2Backend) LocalCache() *LocalBackend {
	return b.local
}

// SetLocalHotCacheBytes updates the bounded local hot cache limit and triggers eviction if needed.
func (b *R2Backend) SetLocalHotCacheBytes(ctx context.Context, maxBytes int64) {
	if b == nil {
		return
	}
	if maxBytes <= 0 {
		maxBytes = defaultHotCacheBytes
	}
	b.maxHotBytes.Store(maxBytes)
	b.local.enforceMaxBytes(ctx, maxBytes)
	if after, err := b.local.TotalBytes(ctx); err == nil {
		b.localUsedBytes.Store(after)
	}
}

func (b *R2Backend) blobURL(key string) (*url.URL, error) {
	if !ValidateStorageKey(key) {
		return nil, ErrInvalidStorageKey
	}
	u := *b.endpoint
	basePath := strings.TrimRight(u.Path, "/")
	u.Path = basePath + "/" + key
	u.RawQuery = ""
	u.Fragment = ""
	return &u, nil
}

// Put uploads the encrypted blob to R2 and optionally warms the local hot cache when within budget.
func (b *R2Backend) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	targetURL, err := b.blobURL(key)
	if err != nil {
		return err
	}
	if size < 0 {
		return errors.New("blob size must be known for R2 PUT")
	}

	reqBody := r
	if _, isCloser := r.(io.ReadCloser); isCloser {
		reqBody = struct{ io.Reader }{r}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL.String(), reqBody)
	if err != nil {
		return fmt.Errorf("build r2 put request: %w", err)
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	attachR2GatewayAuth(req)

	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("r2 put blob %s: %w", key, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("r2 put blob %s failed with HTTP %d", key, resp.StatusCode)
	}

	maxHot := b.maxHotBytes.Load()
	if seeker, ok := r.(io.ReadSeeker); ok && maxHot > 0 && size <= maxHot/4 {
		if _, seekErr := seeker.Seek(0, io.SeekStart); seekErr == nil {
			if putErr := b.local.Put(ctx, key, seeker, size); putErr == nil {
				b.noteLocalCacheAdd(ctx, size)
			}
		}
	}
	return nil
}

// OpenRange serves from the local hot cache first, falling back to R2 Range GET on miss.
func (b *R2Backend) OpenRange(ctx context.Context, key string, start, end int64) (io.ReadCloser, int64, error) {
	if !ValidateStorageKey(key) {
		return nil, 0, ErrInvalidStorageKey
	}
	if start < 0 {
		return nil, 0, ErrInvalidRange
	}

	if rc, totalSize, err := b.local.OpenRange(ctx, key, start, end); err == nil {
		b.local.touch(key)
		return rc, totalSize, nil
	} else if !errors.Is(err, ErrBlobNotFound) {
		return nil, 0, err
	}

	targetURL, err := b.blobURL(key)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL.String(), nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build r2 get request: %w", err)
	}
	if end >= start {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	} else {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", start))
	}
	attachR2GatewayAuth(req)

	resp, err := b.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("r2 get blob %s: %w", key, err)
	}

	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, 0, ErrBlobNotFound
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, 0, ErrRangeUnsatisfiable
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("r2 get blob %s failed with HTTP %d", key, resp.StatusCode)
	}

	totalSize, err := parseResponseTotalSize(resp)
	if err != nil {
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("r2 get blob %s metadata: %w", key, err)
	}

	// If this fetch covers the entire small blob from byte 0, backfill local hot cache while streaming.
	maxHot := b.maxHotBytes.Load()
	isFullFetch := start == 0 && (end < 0 || end >= totalSize-1) && resp.StatusCode == http.StatusOK ||
		(start == 0 && totalSize > 0 && end >= totalSize-1)
	if isFullFetch && maxHot > 0 && totalSize <= maxHot/4 {
		if wrapped := b.wrapHotCacheBackfill(ctx, key, totalSize, resp.Body); wrapped != nil {
			return wrapped, totalSize, nil
		}
	}

	return resp.Body, totalSize, nil
}

// Head checks local hot cache first and falls back to R2 HEAD.
func (b *R2Backend) Head(ctx context.Context, key string) (int64, error) {
	if !ValidateStorageKey(key) {
		return 0, ErrInvalidStorageKey
	}
	if sz, err := b.local.Head(ctx, key); err == nil {
		return sz, nil
	} else if !errors.Is(err, ErrBlobNotFound) {
		return 0, err
	}

	targetURL, err := b.blobURL(key)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, targetURL.String(), nil)
	if err != nil {
		return 0, fmt.Errorf("build r2 head request: %w", err)
	}
	attachR2GatewayAuth(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("r2 head blob %s: %w", key, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusNotFound {
		return 0, ErrBlobNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("r2 head blob %s failed with HTTP %d", key, resp.StatusCode)
	}
	if resp.ContentLength < 0 {
		return 0, errors.New("missing Content-Length in R2 HEAD response")
	}
	return resp.ContentLength, nil
}

// Delete removes the blob from both local hot cache and R2.
func (b *R2Backend) Delete(ctx context.Context, key string) error {
	if !ValidateStorageKey(key) {
		return ErrInvalidStorageKey
	}
	localSize, headErr := b.local.Head(ctx, key)
	if err := b.local.Delete(ctx, key); err != nil {
		return err
	}
	if headErr == nil && localSize > 0 {
		b.subLocalUsedBytes(localSize)
	}
	targetURL, err := b.blobURL(key)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, targetURL.String(), nil)
	if err != nil {
		return fmt.Errorf("build r2 delete request: %w", err)
	}
	attachR2GatewayAuth(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("r2 delete blob %s: %w", key, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("r2 delete blob %s failed with HTTP %d", key, resp.StatusCode)
	}
	return nil
}

// List queries R2StateGateway paginated listing under blobs/<prefix>.
func (b *R2Backend) List(ctx context.Context, prefix, cursor string, limit int) (BlobListPage, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	cleanPrefix := strings.TrimPrefix(path.Clean("/"+prefix), "/")
	if cleanPrefix == "." {
		cleanPrefix = ""
	}
	r2Prefix := "blobs/"
	if cleanPrefix != "" {
		r2Prefix += cleanPrefix
	}

	u := *b.endpoint
	q := url.Values{}
	q.Set("prefix", r2Prefix)
	q.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return BlobListPage{}, fmt.Errorf("build r2 list request: %w", err)
	}
	attachR2GatewayAuth(req)
	resp, err := b.client.Do(req)
	if err != nil {
		return BlobListPage{}, fmt.Errorf("r2 list blobs: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return BlobListPage{}, fmt.Errorf("r2 list blobs failed with HTTP %d", resp.StatusCode)
	}

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, maxR2ListResponseBytes+1))
	if err != nil {
		return BlobListPage{}, fmt.Errorf("read r2 list response: %w", err)
	}
	if int64(len(rawBody)) > maxR2ListResponseBytes {
		return BlobListPage{}, fmt.Errorf("r2 list response exceeds %d bytes", maxR2ListResponseBytes)
	}

	var raw struct {
		Keys      []BlobObjectInfo `json:"keys"`
		Truncated bool             `json:"truncated"`
		Cursor    string           `json:"cursor"`
	}
	if err := json.Unmarshal(rawBody, &raw); err != nil {
		return BlobListPage{}, fmt.Errorf("decode r2 list response: %w", err)
	}
	objs := make([]BlobObjectInfo, 0, len(raw.Keys))
	for _, k := range raw.Keys {
		trimmed := strings.TrimPrefix(k.Key, "blobs/")
		if !ValidateStorageKey(trimmed) {
			continue
		}
		objs = append(objs, BlobObjectInfo{Key: trimmed, Size: k.Size})
	}
	return BlobListPage{
		Objects:   objs,
		Truncated: raw.Truncated,
		Cursor:    raw.Cursor,
	}, nil
}

func (b *R2Backend) wrapHotCacheBackfill(ctx context.Context, key string, expectedSize int64, body io.ReadCloser) io.ReadCloser {
	dir := path.Dir(key)
	if err := b.local.root.MkdirAll(dir, 0o750); err != nil {
		return nil
	}
	tmpRel := ".tmp/fill-" + uuid.NewV7().String() + ".tmp"
	f, err := b.local.root.OpenFile(tmpRel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil
	}
	return &hotCacheTeeReader{
		body:         body,
		file:         f,
		tmpRel:       tmpRel,
		key:          key,
		expectedSize: expectedSize,
		backend:      b,
		ctx:          ctx,
	}
}

type hotCacheTeeReader struct {
	body         io.ReadCloser
	file         *os.File
	tmpRel       string
	key          string
	expectedSize int64
	written      int64
	failed       bool
	verified     bool
	backend      *R2Backend
	ctx          context.Context
	closed       bool
}

func (h *hotCacheTeeReader) MarkVerified() {
	h.verified = true
}

func (h *hotCacheTeeReader) Read(p []byte) (int, error) {
	n, err := h.body.Read(p)
	if n > 0 && !h.failed {
		nw, werr := h.file.Write(p[:n])
		h.written += int64(nw)
		if werr != nil || nw != n {
			h.failed = true
		}
	}
	return n, err
}

func (h *hotCacheTeeReader) Close() error {
	if h.closed {
		return nil
	}
	h.closed = true
	bodyErr := h.body.Close()
	if h.file != nil {
		_ = h.file.Close()
		if h.verified && !h.failed && h.written == h.expectedSize {
			if err := h.backend.local.root.Rename(h.tmpRel, h.key); err == nil {
				h.backend.noteLocalCacheAdd(h.ctx, h.expectedSize)
			} else {
				_ = h.backend.local.root.Remove(h.tmpRel)
			}
		} else {
			_ = h.backend.local.root.Remove(h.tmpRel)
		}
	}
	return bodyErr
}

func parseResponseTotalSize(resp *http.Response) (int64, error) {
	if resp.StatusCode == http.StatusPartialContent {
		cr := strings.TrimSpace(resp.Header.Get("Content-Range"))
		// Expected format: "bytes start-end/total"
		if _, totalStr, ok := strings.Cut(cr, "/"); ok {
			if total, err := strconv.ParseInt(strings.TrimSpace(totalStr), 10, 64); err == nil && total >= 0 {
				return total, nil
			}
		}
		return 0, fmt.Errorf("invalid Content-Range %q", cr)
	}
	if resp.ContentLength >= 0 {
		return resp.ContentLength, nil
	}
	return 0, errors.New("missing Content-Length in R2 GET response")
}

type limitedReadCloser struct {
	io.Reader
	io.Closer
}
