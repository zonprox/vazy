// Package crypto implements and strictly quarantines the clean-room Personal Zalo
// wire cryptographic primitives (SignKey MD5, ParamsEncryptor v2 AES-256-CBC,
// session payload AES-CBC, and WebSocket 16-byte-nonce AES-GCM frame decryption).
//
// External protocol compatibility requires legacy symmetric primitives (MD5,
// zero-IV AES-CBC) solely within this package; they must never be used for
// Vazy storage, authentication, or internal security boundaries.
package crypto

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5" // #nosec G501 -- Personal Zalo wire SignKey & IMEI compatibility only
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"uuid"
)

const (
	// ParamsMasterKeyV2 is the 32-byte ASCII master key for Zalo ParamsEncryptor v2.
	ParamsMasterKeyV2 = "3FC4F0D2AB50057BCE0D90D9187A22B1"

	wsEncryptModePlain   = 0
	wsEncryptModeZlib    = 1
	wsEncryptModeGCMZlib = 2
	wsEncryptModeGCM     = 3

	wsGCMNonceSize = 16
	wsGCMAADSize   = 16
	maxInflateSize = 32 << 20 // 32 MiB cap against decompression bombs
)

var (
	// ErrInvalidKey indicates a malformed or wrong-length encryption key.
	ErrInvalidKey = errors.New("invalid encryption key")
	// ErrInvalidPadding indicates PKCS#7 padding validation failed.
	ErrInvalidPadding = errors.New("invalid PKCS#7 padding")
	// ErrInvalidFrame indicates a malformed WebSocket encrypted payload.
	ErrInvalidFrame = errors.New("invalid encrypted WS frame")
	// ErrUnsupportedEncryptMode indicates an unknown WS encryptMode value.
	ErrUnsupportedEncryptMode = errors.New("unsupported WS encrypt mode")
)

var zeroIV [aes.BlockSize]byte

var (
	gzipReaderPool sync.Pool
	zlibReaderPool sync.Pool
)

// SignKey computes MD5("zsecure" + opType + concatValuesSortedByKeyAsc) as lowercase hex.
func SignKey(opType string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var b strings.Builder
	b.WriteString("zsecure")
	b.WriteString(strings.ToLower(opType))
	for _, k := range keys {
		b.WriteString(params[k])
	}

	sum := md5.Sum([]byte(b.String())) // #nosec G401 -- Personal Zalo wire SignKey protocol requirement
	return hex.EncodeToString(sum[:])
}

// MD5Hex returns the lowercase hexadecimal MD5 digest of input for wire compatibility.
func MD5Hex(input string) string {
	sum := md5.Sum([]byte(input)) // #nosec G401 -- Personal Zalo wire compatibility only
	return hex.EncodeToString(sum[:])
}

// GenerateIMEI derives a persistent Zalo-compatible IMEI from a User-Agent string.
func GenerateIMEI(userAgent string) string {
	return uuid.NewV4().String() + "-" + MD5Hex(userAgent)
}

// ParamsEncryptorV2 implements Zalo's pre-login zcid / zcid_ext / encryptKey scheme.
type ParamsEncryptorV2 struct {
	zcid       string
	zcidExt    string
	encryptKey []byte // 32 ASCII bytes
}

// NewParamsEncryptorV2 creates a ParamsEncryptorV2 using a CSPRNG zcid_ext (8 hex chars).
func NewParamsEncryptorV2(encType int, imei string, ts int64) (*ParamsEncryptorV2, error) {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, fmt.Errorf("generate zcid_ext: %w", err)
	}
	return NewParamsEncryptorV2WithExt(encType, imei, ts, hex.EncodeToString(raw[:]))
}

// NewParamsEncryptorV2WithExt creates a ParamsEncryptorV2 with an explicit zcid_ext (6-12 chars).
func NewParamsEncryptorV2WithExt(encType int, imei string, ts int64, zcidExt string) (*ParamsEncryptorV2, error) {
	if strings.TrimSpace(imei) == "" {
		return nil, errors.New("imei must not be empty")
	}
	if len(zcidExt) < 6 || len(zcidExt) > 12 {
		return nil, fmt.Errorf("zcid_ext length must be 6..12, got %d", len(zcidExt))
	}

	plain := strconv.Itoa(encType) + "," + imei + "," + strconv.FormatInt(ts, 10)
	zcidBytes, err := aesCBCEncrypt([]byte(ParamsMasterKeyV2), []byte(plain))
	if err != nil {
		return nil, fmt.Errorf("derive zcid: %w", err)
	}
	zcid := strings.ToUpper(hex.EncodeToString(zcidBytes))

	extMD5 := strings.ToUpper(MD5Hex(zcidExt))
	evenExt := evenChars(extMD5)
	evenZCID := evenChars(zcid)
	oddZCIDRev := reverseString(oddChars(zcid))

	if len(evenExt) < 8 || len(evenZCID) < 12 || len(oddZCIDRev) < 12 {
		return nil, fmt.Errorf("%w: derived zcid segments too short", ErrInvalidKey)
	}

	encKeyStr := evenExt[:8] + evenZCID[:12] + oddZCIDRev[:12]
	if len(encKeyStr) != 32 {
		return nil, fmt.Errorf("%w: derived encryptKey length %d != 32", ErrInvalidKey, len(encKeyStr))
	}

	return &ParamsEncryptorV2{
		zcid:       zcid,
		zcidExt:    zcidExt,
		encryptKey: []byte(encKeyStr),
	}, nil
}

// ZCID returns the uppercase hex zcid parameter.
func (p *ParamsEncryptorV2) ZCID() string {
	return p.zcid
}

// ZCIDExt returns the zcid_ext parameter.
func (p *ParamsEncryptorV2) ZCIDExt() string {
	return p.zcidExt
}

// EncryptKey returns the 32-byte ASCII derived encryptKey.
func (p *ParamsEncryptorV2) EncryptKey() string {
	return string(p.encryptKey)
}

// EncryptParams encrypts JSON parameter bytes with AES-256-CBC(encryptKey, zeroIV, PKCS7) as Base64.
func (p *ParamsEncryptorV2) EncryptParams(paramsJSON []byte) (string, error) {
	ct, err := aesCBCEncrypt(p.encryptKey, paramsJSON)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ct), nil
}

// DecryptParams URL-unescapes (when encoded) and decrypts a ParamsEncryptor v2 response payload.
func (p *ParamsEncryptorV2) DecryptParams(encoded string) ([]byte, error) {
	raw, err := decodeBase64Flexible(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode params payload: %w", err)
	}
	return aesCBCDecrypt(p.encryptKey, raw)
}

// EncryptSessionPayload encrypts session REST JSON using Base64-decoded zpw_enk (AES-CBC, zero IV, PKCS7).
func EncryptSessionPayload(zpwEnkB64 string, plaintext []byte) (string, error) {
	key, err := decodeBase64Strict(zpwEnkB64)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	ct, err := aesCBCEncrypt(key, plaintext)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ct), nil
}

// DecryptSessionPayload decrypts a Base64 (optionally URL-escaped) session REST payload using zpw_enk.
func DecryptSessionPayload(zpwEnkB64 string, encoded string) ([]byte, error) {
	key, err := decodeBase64Strict(zpwEnkB64)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	raw, err := decodeBase64Flexible(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode session payload: %w", err)
	}
	return aesCBCDecrypt(key, raw)
}

// DecryptWSFrame decrypts a WebSocket payload according to encryptMode:
// 0 = raw UTF-8 JSON, 1 = Base64 + zlib, 2 = URL-unescaped Base64 + 16B-nonce AES-GCM + zlib,
// 3 = URL-unescaped Base64 + 16B-nonce AES-GCM.
func DecryptWSFrame(cipherKeyB64 string, encryptMode int, payload string) ([]byte, error) {
	switch encryptMode {
	case wsEncryptModePlain:
		return []byte(payload), nil

	case wsEncryptModeZlib:
		raw, err := decodeBase64Flexible(payload)
		if err != nil {
			return nil, fmt.Errorf("%w: mode 1 base64: %w", ErrInvalidFrame, err)
		}
		return inflateWS(raw)

	case wsEncryptModeGCMZlib, wsEncryptModeGCM:
		key, err := decodeBase64Strict(cipherKeyB64)
		if err != nil {
			return nil, fmt.Errorf("%w: cipherKey: %w", ErrInvalidKey, err)
		}
		raw, err := decodeBase64Flexible(payload)
		if err != nil {
			return nil, fmt.Errorf("%w: mode %d base64: %w", ErrInvalidFrame, encryptMode, err)
		}
		if len(raw) < wsGCMNonceSize+wsGCMAADSize+16 {
			return nil, fmt.Errorf("%w: frame too short (%d bytes)", ErrInvalidFrame, len(raw))
		}
		nonce := raw[:wsGCMNonceSize]
		aad := raw[wsGCMNonceSize : wsGCMNonceSize+wsGCMAADSize]
		ct := raw[wsGCMNonceSize+wsGCMAADSize:]

		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
		}
		gcm, err := cipher.NewGCMWithNonceSize(block, wsGCMNonceSize)
		if err != nil {
			return nil, fmt.Errorf("%w: gcm init: %w", ErrInvalidKey, err)
		}
		// Decrypt in-place into the freshly base64-decoded buffer to avoid an extra allocation.
		plain, err := gcm.Open(ct[:0], nonce, ct, aad)
		if err != nil {
			return nil, fmt.Errorf("%w: gcm auth failed: %w", ErrInvalidFrame, err)
		}
		if encryptMode == wsEncryptModeGCM {
			return plain, nil
		}
		return inflateWS(plain)

	default:
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedEncryptMode, encryptMode)
	}
}

func aesCBCEncrypt(key, plaintext []byte) ([]byte, error) {
	if err := validateAESKeyLen(len(key)); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	padded := pkcs7Pad(plaintext, aes.BlockSize)
	mode := cipher.NewCBCEncrypter(block, zeroIV[:]) // #nosec G407 -- Personal Zalo wire protocol requires zero IV
	mode.CryptBlocks(padded, padded)
	return padded, nil
}

func aesCBCDecrypt(key, ciphertext []byte) ([]byte, error) {
	if err := validateAESKeyLen(len(key)); err != nil {
		return nil, err
	}
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("%w: ciphertext length %d is not a multiple of block size", ErrInvalidFrame, len(ciphertext))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	out := make([]byte, len(ciphertext))
	mode := cipher.NewCBCDecrypter(block, zeroIV[:]) // #nosec G407 -- Personal Zalo wire protocol requires zero IV
	mode.CryptBlocks(out, ciphertext)
	return pkcs7Unpad(out, aes.BlockSize)
}

func validateAESKeyLen(n int) error {
	switch n {
	case 16, 24, 32:
		return nil
	default:
		return fmt.Errorf("%w: unsupported AES key length %d", ErrInvalidKey, n)
	}
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	if blockSize <= 0 || blockSize > 255 {
		blockSize = aes.BlockSize
	}
	pad := blockSize - (len(data) % blockSize)
	padByte := byte(pad & 0xff)
	out := make([]byte, len(data)+pad)
	copy(out, data)
	for i := len(data); i < len(out); i++ {
		out[i] = padByte
	}
	return out
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, ErrInvalidPadding
	}
	pad := int(data[len(data)-1])
	if pad < 1 || pad > blockSize {
		return nil, ErrInvalidPadding
	}
	for i := len(data) - pad; i < len(data); i++ {
		if int(data[i]) != pad {
			return nil, ErrInvalidPadding
		}
	}
	return data[:len(data)-pad], nil
}

// inflateWS matches pako.inflate auto-detection: supports GZIP (0x1f 0x8b),
// Zlib (RFC 1950), raw Deflate fallback, and already-plain JSON payloads,
// always bounded by maxInflateSize to prevent decompression bombs.
func inflateWS(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: empty compressed frame", ErrInvalidFrame)
	}

	// 1. GZIP header (0x1f 0x8b) — standard for live Zalo WS frames.
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		br := bytes.NewReader(raw)
		gr, _ := gzipReaderPool.Get().(*gzip.Reader)
		var err error
		if gr == nil {
			gr, err = gzip.NewReader(br)
		} else {
			err = gr.Reset(br)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: gzip header: %w", ErrInvalidFrame, err)
		}
		out, readErr := readBoundedInflate(gr, "gzip")
		closeErr := gr.Close()
		if readErr == nil && closeErr == nil {
			gzipReaderPool.Put(gr)
		}
		return out, readErr
	}

	// 2. Zlib header (RFC 1950).
	br := bytes.NewReader(raw)
	if zr, _ := zlibReaderPool.Get().(io.ReadCloser); zr != nil {
		if resetter, ok := zr.(zlib.Resetter); ok && resetter.Reset(br, nil) == nil {
			out, readErr := readBoundedInflate(zr, "zlib")
			closeErr := zr.Close()
			if readErr == nil && closeErr == nil {
				zlibReaderPool.Put(zr)
			}
			return out, readErr
		}
	} else if freshZR, err := zlib.NewReader(br); err == nil {
		out, readErr := readBoundedInflate(freshZR, "zlib")
		closeErr := freshZR.Close()
		if readErr == nil && closeErr == nil {
			zlibReaderPool.Put(freshZR)
		}
		return out, readErr
	}

	// 3. Already-uncompressed UTF-8 JSON payload.
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		return trimmed, nil
	}

	// 4. Raw DEFLATE fallback (RFC 1951).
	fr := flate.NewReader(bytes.NewReader(raw))
	defer func() { _ = fr.Close() }()
	out, err := readBoundedInflate(fr, "deflate")
	if err != nil {
		return nil, fmt.Errorf("%w: unrecognized compressed frame (first bytes %x): %w", ErrInvalidFrame, raw[:min(len(raw), 4)], err)
	}
	return out, nil
}

func readBoundedInflate(r io.Reader, codec string) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(r, maxInflateSize+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s read: %w", ErrInvalidFrame, codec, err)
	}
	if len(out) > maxInflateSize {
		return nil, fmt.Errorf("%w: inflated frame exceeds %d bytes", ErrInvalidFrame, maxInflateSize)
	}
	return out, nil
}

func decodeBase64Strict(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil, errors.New("empty base64 string")
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

func decodeBase64Flexible(s string) ([]byte, error) {
	candidate := strings.TrimSpace(s)
	if strings.Contains(candidate, "%") {
		if unescaped, err := url.QueryUnescape(candidate); err == nil {
			candidate = unescaped
		}
	}
	// Restore spaces that query decoding may turn from '+' if raw query values were passed.
	if b, err := base64.StdEncoding.DecodeString(candidate); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(candidate); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(candidate)
}

func evenChars(s string) string {
	var b strings.Builder
	b.Grow((len(s) + 1) / 2)
	for i := 0; i < len(s); i += 2 {
		b.WriteByte(s[i])
	}
	return b.String()
}

func oddChars(s string) string {
	var b strings.Builder
	b.Grow(len(s) / 2)
	for i := 1; i < len(s); i += 2 {
		b.WriteByte(s[i])
	}
	return b.String()
}

func reverseString(s string) string {
	b := []byte(s)
	for l, r := 0, len(b)-1; l < r; l, r = l+1, r-1 {
		b[l], b[r] = b[r], b[l]
	}
	return string(b)
}
