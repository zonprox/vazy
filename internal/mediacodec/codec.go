// Package mediacodec implements pure, dependency-light media transcoding and
// URL normalization helpers shared by mediaarchive and server media proxy.
package mediacodec

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"vazy/internal/zalo"
)

const (
	StickerAPNGMaxZIPBytes      = 4 << 20  // 4 MiB raw sticker ZIP ceiling
	StickerAPNGMaxUnzippedBytes = 12 << 20 // 12 MiB total decompressed ZIP ceiling
	StickerAPNGMaxFrameBytes    = 1 << 20  // 1 MiB per single frame PNG
	StickerAPNGMaxFrames        = 64
	StickerAPNGMaxFrameDim      = 512
	StickerAPNGMaxSpriteWidth   = 8192
	StickerAPNGMinDelayMs       = 30
	StickerAPNGMaxDelayMs       = 5000
	StickerAPNGDefaultDelayMs   = 120

	apngDisposeBackground = 1
	apngBlendSource       = 0
)

var (
	// PNGSignatureBytes is the canonical 8-byte PNG magic header.
	PNGSignatureBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	// ErrInvalidSticker indicates malformed or oversized animated sticker media.
	ErrInvalidSticker = errors.New("invalid animated sticker payload")
)

// nonOpaqueNRGBA wraps *image.NRGBA and always reports Opaque() == false so Go's stdlib
// image/png encoder deterministically writes 8-bit RGBA (colorType=6) for every frame,
// guaranteeing uniform IHDR/IDAT pixel layout across all APNG frames.
type nonOpaqueNRGBA struct {
	*image.NRGBA
}

func (nonOpaqueNRGBA) Opaque() bool {
	return false
}

// IsZaloStickerAssetURL reports whether rawURL points to a Zalo sticker CDN asset
// eligible for animated sprite-sheet or frame-bundle APNG transcoding.
func IsZaloStickerAssetURL(rawURL string) bool {
	if !zalo.IsAllowedZaloStickerURL(rawURL) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	p := strings.ToLower(u.Path)
	return strings.Contains(p, "/api/emoticon/") ||
		strings.Contains(p, "/sticker") ||
		strings.HasPrefix(host, "stickers.")
}

// IsZaloStickerWebpcURL reports whether rawURL is Zalo's /api/emoticon/sticker/webpc endpoint.
func IsZaloStickerWebpcURL(rawURL string) bool {
	if !zalo.IsAllowedZaloStickerURL(rawURL) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Path, "/api/emoticon/sticker/webpc") && strings.TrimSpace(u.Query().Get("eid")) != ""
}

// IsZaloStickerSpriteURL reports whether rawURL is Zalo's /api/emoticon/sprite endpoint.
func IsZaloStickerSpriteURL(rawURL string) bool {
	if !zalo.IsAllowedZaloStickerURL(rawURL) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Path, "/api/emoticon/sprite") && strings.TrimSpace(u.Query().Get("eid")) != ""
}

// ZaloSiblingSpriteURL converts /api/emoticon/sticker/webpc?eid=... into /api/emoticon/sprite?eid=...
// preserving eid, size, and version parameters.
func ZaloSiblingSpriteURL(rawURL string) (string, bool) {
	if !IsZaloStickerWebpcURL(rawURL) {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	q := u.Query()
	eid := strings.TrimSpace(q.Get("eid"))
	if eid == "" {
		return "", false
	}
	size := strings.TrimSpace(q.Get("size"))
	if size == "" {
		size = "130"
	}
	nextQ := url.Values{}
	nextQ.Set("eid", eid)
	nextQ.Set("size", size)
	if ver := strings.TrimSpace(q.Get("version")); ver != "" {
		nextQ.Set("version", ver)
	}
	u.Path = "/api/emoticon/sprite"
	u.RawQuery = nextQ.Encode()
	return u.String(), true
}

// ZaloSiblingWebpcURL converts /api/emoticon/sprite?eid=... into /api/emoticon/sticker/webpc?eid=...
// as a fallback for ZIP-bundled stickers whose sprite endpoint returns 404.
func ZaloSiblingWebpcURL(rawURL string) (string, bool) {
	if !IsZaloStickerSpriteURL(rawURL) {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	q := u.Query()
	eid := strings.TrimSpace(q.Get("eid"))
	if eid == "" {
		return "", false
	}
	size := strings.TrimSpace(q.Get("size"))
	if size == "" {
		size = "130"
	}
	nextQ := url.Values{}
	nextQ.Set("eid", eid)
	nextQ.Set("size", size)
	if ver := strings.TrimSpace(q.Get("version")); ver != "" {
		nextQ.Set("version", ver)
	}
	u.Path = "/api/emoticon/sticker/webpc"
	u.RawQuery = nextQ.Encode()
	return u.String(), true
}

// ResolveZaloJXLCompatURL rewrites Zalo CDN .jxl photo/avatar URLs to their sibling .jpg
// compatibility URL when preferJPEG is true.
func ResolveZaloJXLCompatURL(rawURL string, preferJPEG bool) (string, bool) {
	if !preferJPEG {
		return rawURL, false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return rawURL, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.HasSuffix(host, ".zadn.vn") && !strings.HasSuffix(host, ".zdn.vn") {
		return rawURL, false
	}
	if !strings.HasSuffix(strings.ToLower(u.Path), ".jxl") {
		return rawURL, false
	}
	u.Path = u.Path[:len(u.Path)-4] + ".jpg"
	return u.String(), true
}

// IsAnimatedPNG reports whether data is a PNG stream containing an APNG acTL chunk before IDAT.
func IsAnimatedPNG(data []byte) bool {
	if len(data) < 33 || !bytes.Equal(data[:8], PNGSignatureBytes) {
		return false
	}
	pos := 8
	for pos+12 <= len(data) {
		chunkLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		if chunkLen < 0 || pos+12+chunkLen > len(data) {
			return false
		}
		chunkType := string(data[pos+4 : pos+8])
		if chunkType == "acTL" {
			return true
		}
		if chunkType == "IDAT" || chunkType == "IEND" {
			return false
		}
		pos += 12 + chunkLen
	}
	return false
}

// IsAnimatedWebP reports whether data is a WebP container with an ANIM chunk.
func IsAnimatedWebP(data []byte) bool {
	if len(data) < 20 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false
	}
	limit := min(len(data), 512)
	return bytes.Contains(data[12:limit], []byte("ANIM"))
}

// InspectPNGDimensions reads width and height from a PNG IHDR chunk without decoding pixels.
func InspectPNGDimensions(data []byte) (int, int, bool) {
	if len(data) < 24 || !bytes.Equal(data[:8], PNGSignatureBytes) || string(data[12:16]) != "IHDR" {
		return 0, 0, false
	}
	w := int(binary.BigEndian.Uint32(data[16:20]))
	h := int(binary.BigEndian.Uint32(data[20:24]))
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// IsHorizontalSpritePNG reports whether data is a multi-frame horizontal PNG sprite strip
// (e.g., 520x130 = 4 frames, 1040x130 = 8 frames, 1560x130 = 12 frames).
func IsHorizontalSpritePNG(data []byte) bool {
	w, h, ok := InspectPNGDimensions(data)
	if !ok || h > StickerAPNGMaxFrameDim || w > StickerAPNGMaxSpriteWidth {
		return false
	}
	if w < h*2 || w%h != 0 {
		return false
	}
	frames := w / h
	return frames >= 2 && frames <= StickerAPNGMaxFrames
}

// TranscodeZaloSpriteToAPNG slices a horizontal PNG sprite strip into an infinite-loop APNG.
// When staticOnly is true, only frame 0 is returned as a standard single-frame PNG.
// If the input is not a multi-frame horizontal strip, it returns the input unchanged.
func TranscodeZaloSpriteToAPNG(spriteData []byte, frameDelayMs int, staticOnly bool) ([]byte, error) {
	w, h, ok := InspectPNGDimensions(spriteData)
	if !ok || !IsHorizontalSpritePNG(spriteData) {
		return spriteData, nil
	}
	frameCount := w / h
	if frameCount < 2 || frameCount > StickerAPNGMaxFrames {
		return spriteData, nil
	}

	src, err := png.Decode(bytes.NewReader(spriteData))
	if err != nil {
		return nil, fmt.Errorf("%w: decode sprite png: %w", ErrInvalidSticker, err)
	}
	bounds := src.Bounds()
	if bounds.Dx() != w || bounds.Dy() != h {
		return spriteData, nil
	}

	delay := ClampStickerDelayMs(frameDelayMs)
	if staticOnly {
		frame0 := extractNRGBAFrame(src, image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Min.X+h, bounds.Min.Y+h), h, h)
		return encodeSinglePNG(frame0)
	}

	frames := make([]*image.NRGBA, 0, frameCount)
	delays := make([]uint16, 0, frameCount)
	for i := range frameCount {
		x0 := bounds.Min.X + i*h
		rect := image.Rect(x0, bounds.Min.Y, x0+h, bounds.Min.Y+h)
		frames = append(frames, extractNRGBAFrame(src, rect, h, h))
		delays = append(delays, uint16(delay&0xffff))
	}
	return encodeAPNG(frames, delays)
}

const (
	stickerAPNGMaxZIPEntries = 256
)

var stickerTranscodeSem = make(chan struct{}, 2)

func acquireStickerTranscodeSlot() func() {
	stickerTranscodeSem <- struct{}{}
	return func() { <-stickerTranscodeSem }
}

// ExtractStaticPNGFromAPNG extracts the default (first) frame from an animated PNG
// (or horizontal sprite PNG) as a single-frame static PNG without acTL/fcTL/fdAT chunks.
func ExtractStaticPNGFromAPNG(data []byte) ([]byte, error) {
	if len(data) < 24 || !bytes.Equal(data[:8], PNGSignatureBytes) {
		return nil, fmt.Errorf("%w: not a PNG stream", ErrInvalidSticker)
	}
	if IsHorizontalSpritePNG(data) {
		return TranscodeZaloSpriteToAPNG(data, StickerAPNGDefaultDelayMs, true)
	}
	if !IsAnimatedPNG(data) {
		return data, nil
	}
	// Validate IHDR dimensions BEFORE png.Decode to prevent pixel-flood OOM bombs.
	w, h, ok := InspectPNGDimensions(data)
	if !ok || w <= 0 || h <= 0 || w > StickerAPNGMaxFrameDim || h > StickerAPNGMaxFrameDim {
		return nil, fmt.Errorf("%w: invalid APNG frame dimensions %dx%d", ErrInvalidSticker, w, h)
	}
	release := acquireStickerTranscodeSlot()
	defer release()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: decode APNG default frame: %w", ErrInvalidSticker, err)
	}
	bounds := img.Bounds()
	bw, bh := bounds.Dx(), bounds.Dy()
	if bw <= 0 || bh <= 0 || bw > StickerAPNGMaxFrameDim || bh > StickerAPNGMaxFrameDim {
		return nil, fmt.Errorf("%w: invalid APNG frame dimensions %dx%d", ErrInvalidSticker, bw, bh)
	}
	return encodeSinglePNG(extractNRGBAFrame(img, bounds, bw, bh))
}

type stickerZIPFrame struct {
	name string
	num  int
	hasN bool
	data []byte
}

// TranscodeZaloStickerZIPToAPNG unpacks a Zalo webpc ZIP sticker archive (01.png..NN.png + metadata)
// and assembles a spec-compliant infinite-loop APNG (or frame 0 PNG when staticOnly is true).
func TranscodeZaloStickerZIPToAPNG(zipBytes []byte, staticOnly bool) ([]byte, error) {
	if len(zipBytes) == 0 || len(zipBytes) > StickerAPNGMaxZIPBytes {
		return nil, fmt.Errorf("%w: zip payload size out of bounds", ErrInvalidSticker)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("%w: open zip: %w", ErrInvalidSticker, err)
	}
	if len(zr.File) > stickerAPNGMaxZIPEntries {
		return nil, fmt.Errorf("%w: zip archive has too many entries (%d)", ErrInvalidSticker, len(zr.File))
	}

	var (
		totalRead int64
		metaRaw   []byte
		rawFrames []stickerZIPFrame
	)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		cleanName := strings.TrimSpace(f.Name)
		if cleanName == "" || strings.Contains(cleanName, "..") || strings.ContainsAny(cleanName, `/\`) {
			continue
		}
		low := strings.ToLower(cleanName)
		isMeta := low == "metadata" || low == "metadata.json"
		isPNG := strings.HasSuffix(low, ".png")
		if !isMeta && !isPNG {
			continue
		}
		if isPNG && len(rawFrames) >= StickerAPNGMaxFrames {
			break
		}

		rc, openErr := f.Open()
		if openErr != nil {
			return nil, fmt.Errorf("%w: open zip entry %q: %w", ErrInvalidSticker, cleanName, openErr)
		}
		limit := int64(StickerAPNGMaxFrameBytes)
		if isMeta {
			limit = 16 << 10
		}
		entryBytes, readErr := io.ReadAll(io.LimitReader(rc, limit+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("%w: read zip entry %q: %w", ErrInvalidSticker, cleanName, readErr)
		}
		if int64(len(entryBytes)) > limit {
			return nil, fmt.Errorf("%w: zip entry %q exceeds size cap", ErrInvalidSticker, cleanName)
		}
		totalRead += int64(len(entryBytes))
		if totalRead > StickerAPNGMaxUnzippedBytes {
			return nil, fmt.Errorf("%w: zip exceeds decompressed cap", ErrInvalidSticker)
		}

		if isMeta {
			metaRaw = entryBytes
			continue
		}
		if !bytes.HasPrefix(entryBytes, PNGSignatureBytes) {
			continue
		}
		num, hasN := parseFrameOrderNumber(cleanName)
		rawFrames = append(rawFrames, stickerZIPFrame{
			name: cleanName,
			num:  num,
			hasN: hasN,
			data: entryBytes,
		})
	}

	if len(rawFrames) == 0 {
		return nil, fmt.Errorf("%w: zip archive contained no PNG frames", ErrInvalidSticker)
	}

	slices.SortFunc(rawFrames, func(a, b stickerZIPFrame) int {
		if a.hasN && b.hasN {
			if c := cmp.Compare(a.num, b.num); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.name, b.name)
	})

	if staticOnly || len(rawFrames) == 1 {
		return rawFrames[0].data, nil
	}

	// Pre-scan IHDR dimensions first so we can normalize directly into 8-bit NRGBA frames
	// one by one without retaining raw 16-bit image.Image frames in RAM simultaneously.
	var maxW, maxH int
	for _, rf := range rawFrames {
		w, h, ok := InspectPNGDimensions(rf.data)
		if !ok || w <= 0 || h <= 0 || w > StickerAPNGMaxFrameDim || h > StickerAPNGMaxFrameDim {
			return nil, fmt.Errorf("%w: frame %q dimensions out of bounds (%dx%d)", ErrInvalidSticker, rf.name, w, h)
		}
		if w > maxW {
			maxW = w
		}
		if h > maxH {
			maxH = h
		}
	}

	release := acquireStickerTranscodeSlot()
	defer release()

	frames := make([]*image.NRGBA, 0, len(rawFrames))
	for _, rf := range rawFrames {
		img, decErr := png.Decode(bytes.NewReader(rf.data))
		if decErr != nil {
			return nil, fmt.Errorf("%w: decode frame %q: %w", ErrInvalidSticker, rf.name, decErr)
		}
		frames = append(frames, extractNRGBAFrame(img, img.Bounds(), maxW, maxH))
	}
	delays := parseStickerZIPDelays(metaRaw, len(frames))
	return encodeAPNG(frames, delays)
}

func parseFrameOrderNumber(filename string) (int, bool) {
	base := strings.TrimSuffix(path.Base(filename), path.Ext(filename))
	digits := strings.TrimLeft(base, "0")
	if digits == "" && len(base) > 0 && base[0] == '0' {
		return 0, true
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseStickerZIPDelays(metaRaw []byte, frameCount int) []uint16 {
	delays := make([]uint16, frameCount)
	fillAll := func(ms int) []uint16 {
		clamped := uint16(ClampStickerDelayMs(ms) & 0xffff)
		for i := range delays {
			delays[i] = clamped
		}
		return delays
	}
	trimmed := bytes.TrimSpace(metaRaw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fillAll(StickerAPNGDefaultDelayMs)
	}
	var arrMeta struct {
		Duration []int `json:"duration"`
	}
	if err := json.Unmarshal(trimmed, &arrMeta); err == nil && len(arrMeta.Duration) > 0 {
		if len(arrMeta.Duration) == 1 {
			return fillAll(arrMeta.Duration[0])
		}
		for i := range frameCount {
			if i < len(arrMeta.Duration) {
				delays[i] = uint16(ClampStickerDelayMs(arrMeta.Duration[i]) & 0xffff)
			} else {
				delays[i] = uint16(ClampStickerDelayMs(arrMeta.Duration[len(arrMeta.Duration)-1]) & 0xffff)
			}
		}
		return delays
	}
	var numMeta struct {
		Duration int `json:"duration"`
	}
	if err := json.Unmarshal(trimmed, &numMeta); err == nil && numMeta.Duration > 0 {
		return fillAll(numMeta.Duration)
	}
	return fillAll(StickerAPNGDefaultDelayMs)
}

// ClampStickerDelayMs clamps per-frame sticker animation delay into [30, 5000] ms.
func ClampStickerDelayMs(ms int) int {
	if ms <= 0 {
		return StickerAPNGDefaultDelayMs
	}
	if ms < StickerAPNGMinDelayMs {
		return StickerAPNGMinDelayMs
	}
	if ms > StickerAPNGMaxDelayMs {
		return StickerAPNGMaxDelayMs
	}
	return ms
}

func extractNRGBAFrame(src image.Image, srcRect image.Rectangle, canvasW, canvasH int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	offX := max(0, (canvasW-srcRect.Dx())/2)
	offY := max(0, (canvasH-srcRect.Dy())/2)
	dstRect := image.Rect(offX, offY, offX+srcRect.Dx(), offY+srcRect.Dy())
	draw.Draw(dst, dstRect, src, srcRect.Min, draw.Src)
	return dst
}

func encodeSinglePNG(frame *image.NRGBA) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, nonOpaqueNRGBA{frame}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeAPNG builds a spec-compliant APNG stream from uniform-dimension RGBA frames.
func encodeAPNG(frames []*image.NRGBA, delaysMs []uint16) ([]byte, error) {
	if len(frames) == 0 {
		return nil, fmt.Errorf("%w: no frames", ErrInvalidSticker)
	}
	if len(frames) == 1 {
		return encodeSinglePNG(frames[0])
	}

	w := frames[0].Bounds().Dx()
	h := frames[0].Bounds().Dy()
	if w <= 0 || h <= 0 || w > StickerAPNGMaxFrameDim || h > StickerAPNGMaxFrameDim {
		return nil, fmt.Errorf("%w: invalid APNG dimensions %dx%d", ErrInvalidSticker, w, h)
	}

	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	var (
		baseIHDR   []byte
		frameIDATs = make([][]byte, 0, len(frames))
	)
	for i, fr := range frames {
		if fr.Bounds().Dx() != w || fr.Bounds().Dy() != h {
			return nil, fmt.Errorf("%w: mismatched frame %d dimensions", ErrInvalidSticker, i)
		}
		var fb bytes.Buffer
		if err := enc.Encode(&fb, nonOpaqueNRGBA{fr}); err != nil {
			return nil, fmt.Errorf("encode frame %d png: %w", i, err)
		}
		ihdr, idat, parseErr := extractPNGIHDRAndIDAT(fb.Bytes())
		if parseErr != nil {
			return nil, fmt.Errorf("extract frame %d chunks: %w", i, parseErr)
		}
		if i == 0 {
			baseIHDR = ihdr
		} else if !bytes.Equal(baseIHDR, ihdr) {
			return nil, fmt.Errorf("%w: frame %d IHDR mismatch", ErrInvalidSticker, i)
		}
		frameIDATs = append(frameIDATs, idat)
	}

	var out bytes.Buffer
	out.Write(PNGSignatureBytes)
	writePNGChunk(&out, "IHDR", baseIHDR)

	var actl [8]byte
	binary.BigEndian.PutUint32(actl[0:4], uint32(min(len(frames), StickerAPNGMaxFrames)&0xffffffff))
	binary.BigEndian.PutUint32(actl[4:8], 0) // infinite loop
	writePNGChunk(&out, "acTL", actl[:])

	var seq uint32
	for i, idat := range frameIDATs {
		delay := uint16(StickerAPNGDefaultDelayMs)
		if i < len(delaysMs) {
			delay = delaysMs[i]
		}
		var fctl [26]byte
		binary.BigEndian.PutUint32(fctl[0:4], seq)
		seq++
		binary.BigEndian.PutUint32(fctl[4:8], uint32(w&0xffffffff))
		binary.BigEndian.PutUint32(fctl[8:12], uint32(h&0xffffffff))
		binary.BigEndian.PutUint32(fctl[12:16], 0)     // x_offset
		binary.BigEndian.PutUint32(fctl[16:20], 0)     // y_offset
		binary.BigEndian.PutUint16(fctl[20:22], delay) // delay_num (ms)
		binary.BigEndian.PutUint16(fctl[22:24], 1000)  // delay_den (1/1000 s)
		fctl[24] = apngDisposeBackground
		fctl[25] = apngBlendSource
		writePNGChunk(&out, "fcTL", fctl[:])

		if i == 0 {
			writePNGChunk(&out, "IDAT", idat)
			continue
		}
		fdat := make([]byte, 4+len(idat))
		binary.BigEndian.PutUint32(fdat[0:4], seq)
		seq++
		copy(fdat[4:], idat)
		writePNGChunk(&out, "fdAT", fdat)
	}

	writePNGChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

func extractPNGIHDRAndIDAT(pngBytes []byte) ([]byte, []byte, error) {
	if len(pngBytes) < 33 || !bytes.Equal(pngBytes[:8], PNGSignatureBytes) {
		return nil, nil, ErrInvalidSticker
	}
	var (
		ihdr []byte
		idat bytes.Buffer
		pos  = 8
	)
	for pos+12 <= len(pngBytes) {
		chunkLen := int(binary.BigEndian.Uint32(pngBytes[pos : pos+4]))
		if chunkLen < 0 || pos+12+chunkLen > len(pngBytes) {
			return nil, nil, ErrInvalidSticker
		}
		chunkType := string(pngBytes[pos+4 : pos+8])
		chunkData := pngBytes[pos+8 : pos+8+chunkLen]
		switch chunkType {
		case "IHDR":
			ihdr = append([]byte(nil), chunkData...)
		case "IDAT":
			idat.Write(chunkData)
		case "IEND":
			if len(ihdr) != 13 || idat.Len() == 0 {
				return nil, nil, ErrInvalidSticker
			}
			return ihdr, idat.Bytes(), nil
		}
		pos += 12 + chunkLen
	}
	return nil, nil, ErrInvalidSticker
}

func writePNGChunk(w *bytes.Buffer, chunkType string, data []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)&0xffffffff))
	w.Write(lenBuf[:])
	w.WriteString(chunkType)
	if len(data) > 0 {
		w.Write(data)
	}
	h := crc32.NewIEEE()
	_, _ = h.Write([]byte(chunkType))
	if len(data) > 0 {
		_, _ = h.Write(data)
	}
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], h.Sum32())
	w.Write(crcBuf[:])
}
