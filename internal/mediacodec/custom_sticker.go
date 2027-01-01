package mediacodec

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/png"
	"math"

	"github.com/gen2brain/webp"
	xdraw "golang.org/x/image/draw"
)

const (
	// CustomStickerMaxInputBytes caps raw uploaded GIF/WebP/PNG sticker payloads (8 MiB).
	CustomStickerMaxInputBytes = 8 << 20
	// CustomStickerMaxFrames caps the output animation frame count.
	CustomStickerMaxFrames = 90
	// CustomStickerMaxFPS caps the output animation frame rate.
	CustomStickerMaxFPS = 15
	// CustomStickerDefaultMaxDim is the default max width/height for custom stickers.
	CustomStickerDefaultMaxDim = 256
	// CustomStickerMinDim is the minimum configurable max dimension.
	CustomStickerMinDim = 128
	// CustomStickerMaxDim is the maximum configurable max dimension.
	CustomStickerMaxDim = 512
	// CustomStickerDefaultQuality is the default WebP encoding quality [1..100].
	CustomStickerDefaultQuality = 78
	// CustomStickerMaxOutputWebPBytes caps the encoded WebP output size (2 MiB).
	CustomStickerMaxOutputWebPBytes = 2 << 20
	// CustomStickerMaxFramePixels caps per-frame pixel count before full decode.
	CustomStickerMaxFramePixels = 2048 * 2048
	// CustomStickerMaxConfigDim caps single-axis dimension before full decode.
	CustomStickerMaxConfigDim = 4096
	// CustomStickerMaxRawFrames caps raw GIF frames / WebP ANMF chunks before full decode.
	CustomStickerMaxRawFrames = 500
	// CustomStickerEncodeConcurrency limits simultaneous custom sticker transcodes.
	CustomStickerEncodeConcurrency = 2

	customStickerDefaultDelayMs = 100
	customStickerMaxDelayMs     = 5000
	webpRIFFMagic               = "RIFF"
	webpContainerMagic          = "WEBP"
)

// CustomStickerOptions configures dimensions, frame rate, frame cap, and WebP quality.
type CustomStickerOptions struct {
	MaxDim    int // default 256, clamped to [128, 512]
	MaxFPS    int // default 15, clamped to [1, 15]
	MaxFrames int // default 90, clamped to [1, 90]
	Quality   int // default 78, clamped to [1, 100]
}

// CustomStickerAssets holds the transcoded WebP sticker and static PNG fallback thumbnail.
type CustomStickerAssets struct {
	WebPData   []byte
	ThumbPNG   []byte
	Width      int
	Height     int
	FrameCount int
	Animated   bool
}

type customStickerFormat uint8

const (
	stickerFormatGIF customStickerFormat = iota + 1
	stickerFormatWebP
	stickerFormatPNG
)

// EncodeCustomSticker validates and transcodes an uploaded GIF, WebP, or PNG into a
// bounded custom sticker WebP (animated when multi-frame) plus a static frame-0 PNG thumbnail.
func EncodeCustomSticker(data []byte, opts CustomStickerOptions) (CustomStickerAssets, error) {
	if len(data) == 0 {
		return CustomStickerAssets{}, fmt.Errorf("%w: empty sticker payload", ErrInvalidSticker)
	}
	if len(data) > CustomStickerMaxInputBytes {
		return CustomStickerAssets{}, fmt.Errorf("%w: input size %d exceeds %d bytes", ErrInvalidSticker, len(data), CustomStickerMaxInputBytes)
	}

	opts = normalizeCustomStickerOptions(opts)
	format, err := detectCustomStickerFormat(data)
	if err != nil {
		return CustomStickerAssets{}, err
	}

	switch format {
	case stickerFormatGIF:
		return encodeGIFCustomSticker(data, opts)
	case stickerFormatWebP:
		return encodeWebPCustomSticker(data, opts)
	case stickerFormatPNG:
		return encodePNGCustomSticker(data, opts)
	default:
		return CustomStickerAssets{}, fmt.Errorf("%w: unsupported sticker format", ErrInvalidSticker)
	}
}

func normalizeCustomStickerOptions(opts CustomStickerOptions) CustomStickerOptions {
	if opts.MaxDim <= 0 {
		opts.MaxDim = CustomStickerDefaultMaxDim
	} else {
		opts.MaxDim = min(max(opts.MaxDim, CustomStickerMinDim), CustomStickerMaxDim)
	}
	if opts.MaxFPS <= 0 {
		opts.MaxFPS = CustomStickerMaxFPS
	} else {
		opts.MaxFPS = min(max(opts.MaxFPS, 1), CustomStickerMaxFPS)
	}
	if opts.MaxFrames <= 0 {
		opts.MaxFrames = CustomStickerMaxFrames
	} else {
		opts.MaxFrames = min(max(opts.MaxFrames, 1), CustomStickerMaxFrames)
	}
	if opts.Quality <= 0 {
		opts.Quality = CustomStickerDefaultQuality
	} else {
		opts.Quality = min(max(opts.Quality, 1), 100)
	}
	return opts
}

func detectCustomStickerFormat(data []byte) (customStickerFormat, error) {
	switch {
	case len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))):
		return stickerFormatGIF, nil
	case len(data) >= 12 && string(data[:4]) == webpRIFFMagic && string(data[8:12]) == webpContainerMagic:
		return stickerFormatWebP, nil
	case len(data) >= 8 && bytes.Equal(data[:8], PNGSignatureBytes):
		return stickerFormatPNG, nil
	default:
		return 0, fmt.Errorf("%w: unsupported image format (expected GIF, WebP, or PNG)", ErrInvalidSticker)
	}
}

func validateStickerConfigDims(w, h int) error {
	if w <= 0 || h <= 0 || w > CustomStickerMaxConfigDim || h > CustomStickerMaxConfigDim {
		return fmt.Errorf("%w: dimensions %dx%d out of bounds [1, %d]", ErrInvalidSticker, w, h, CustomStickerMaxConfigDim)
	}
	if int64(w)*int64(h) > CustomStickerMaxFramePixels {
		return fmt.Errorf("%w: frame pixel count %dx%d exceeds %d", ErrInvalidSticker, w, h, CustomStickerMaxFramePixels)
	}
	return nil
}

func fitWithinDim(srcW, srcH, maxDim int) (int, int) {
	if srcW <= maxDim && srcH <= maxDim {
		return srcW, srcH
	}
	if srcW >= srcH {
		dstW := maxDim
		dstH := max(1, int(math.Round(float64(srcH)*float64(maxDim)/float64(srcW))))
		return dstW, dstH
	}
	dstH := maxDim
	dstW := max(1, int(math.Round(float64(srcW)*float64(maxDim)/float64(srcH))))
	return dstW, dstH
}

func scaleToNRGBA(src image.Image, dstW, dstH int) *image.NRGBA {
	srcBounds := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcBounds.Dx() == dstW && srcBounds.Dy() == dstH {
		draw.Draw(dst, dst.Bounds(), src, srcBounds.Min, draw.Src)
		return dst
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, srcBounds, xdraw.Src, nil)
	return dst
}

// countRawGIFFrames scans GIF block headers to enforce CustomStickerMaxRawFrames
// before gif.DecodeAll allocates paletted frame buffers.
func countRawGIFFrames(data []byte) (int, error) {
	if len(data) < 13 {
		return 0, fmt.Errorf("%w: truncated GIF header", ErrInvalidSticker)
	}
	pos := 13
	if data[10]&0x80 != 0 {
		pos += 3 * (1 << ((data[10] & 0x07) + 1))
	}
	if pos > len(data) {
		return 0, fmt.Errorf("%w: truncated GIF global color table", ErrInvalidSticker)
	}

	skipSubBlocks := func() error {
		for {
			if pos >= len(data) {
				return fmt.Errorf("%w: truncated GIF sub-block", ErrInvalidSticker)
			}
			sz := int(data[pos])
			pos++
			if sz == 0 {
				return nil
			}
			if sz > len(data)-pos {
				return fmt.Errorf("%w: truncated GIF sub-block payload", ErrInvalidSticker)
			}
			pos += sz
		}
	}

	frames := 0
	for pos < len(data) {
		introducer := data[pos]
		pos++
		switch introducer {
		case 0x3B: // GIF Trailer
			return frames, nil
		case 0x21: // Extension Introducer
			if pos >= len(data) {
				return 0, fmt.Errorf("%w: truncated GIF extension", ErrInvalidSticker)
			}
			pos++ // extension label
			if err := skipSubBlocks(); err != nil {
				return 0, err
			}
		case 0x2C: // Image Descriptor
			frames++
			if frames > CustomStickerMaxRawFrames {
				return frames, fmt.Errorf("%w: GIF frame count exceeds %d", ErrInvalidSticker, CustomStickerMaxRawFrames)
			}
			if pos+9 > len(data) {
				return 0, fmt.Errorf("%w: truncated GIF image descriptor", ErrInvalidSticker)
			}
			packed := data[pos+8]
			pos += 9
			if packed&0x80 != 0 {
				lctLen := 3 * (1 << ((packed & 0x07) + 1))
				if lctLen > len(data)-pos {
					return 0, fmt.Errorf("%w: truncated GIF local color table", ErrInvalidSticker)
				}
				pos += lctLen
			}
			if pos >= len(data) {
				return 0, fmt.Errorf("%w: truncated GIF image data", ErrInvalidSticker)
			}
			pos++ // LZW minimum code size
			if err := skipSubBlocks(); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("%w: invalid GIF block introducer 0x%02x", ErrInvalidSticker, introducer)
		}
	}
	if frames == 0 {
		return 0, fmt.Errorf("%w: GIF contains no image frames", ErrInvalidSticker)
	}
	return frames, nil
}

// inspectWebPContainer walks RIFF/WEBP chunks to detect ANIM and count ANMF chunks
// before webp.DecodeAll allocates RGBA frame buffers.
func inspectWebPContainer(data []byte) (hasANIM bool, anmfCount int, err error) {
	if len(data) < 12 || string(data[:4]) != webpRIFFMagic || string(data[8:12]) != webpContainerMagic {
		return false, 0, fmt.Errorf("%w: invalid WebP RIFF header", ErrInvalidSticker)
	}
	pos := 12
	for pos+8 <= len(data) {
		fourCC := string(data[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		pos += 8
		if chunkSize < 0 || chunkSize > len(data)-pos {
			return false, 0, fmt.Errorf("%w: truncated WebP chunk %q", ErrInvalidSticker, fourCC)
		}
		if fourCC == "ANIM" {
			hasANIM = true
		}
		if fourCC == "ANMF" {
			anmfCount++
			if anmfCount > CustomStickerMaxRawFrames {
				return hasANIM, anmfCount, fmt.Errorf("%w: WebP animation frame count exceeds %d", ErrInvalidSticker, CustomStickerMaxRawFrames)
			}
		}
		pos += chunkSize
		if chunkSize&1 != 0 && pos < len(data) {
			pos++
		}
	}
	return hasANIM, anmfCount, nil
}

func selectAnimatedFrames(rawDelays []int, maxFPS, maxFrames int) (keep []bool, delays []int) {
	n := len(rawDelays)
	if n == 0 {
		return nil, nil
	}
	keep = make([]bool, n)
	if n == 1 {
		keep[0] = true
		return keep, []int{rawDelays[0]}
	}

	minDelayMs := (1000 + maxFPS - 1) / maxFPS
	totalMs := 0
	for _, d := range rawDelays {
		totalMs += d
	}

	if totalMs < 2*minDelayMs {
		keep[0] = true
		return keep, []int{max(totalMs, customStickerDefaultDelayMs)}
	}

	stepMs := max(float64(minDelayMs), float64(totalMs)/float64(maxFrames))
	keptStarts := make([]int, 0, min(n, maxFrames))
	keep[0] = true
	keptStarts = append(keptStarts, 0)
	lastStart := 0
	nextTarget := stepMs

	t := 0
	for i := 1; i < n; i++ {
		t += rawDelays[i-1]
		if len(keptStarts) >= maxFrames {
			break
		}
		if float64(t) >= nextTarget-1e-6 && t-lastStart >= minDelayMs && totalMs-t >= minDelayMs {
			keep[i] = true
			keptStarts = append(keptStarts, t)
			lastStart = t
			nextTarget += stepMs
		}
	}

	delays = make([]int, len(keptStarts))
	for k := range keptStarts {
		if k+1 < len(keptStarts) {
			delays[k] = keptStarts[k+1] - keptStarts[k]
		} else {
			delays[k] = totalMs - keptStarts[k]
		}
	}
	return keep, delays
}

func encodeGIFCustomSticker(data []byte, opts CustomStickerOptions) (CustomStickerAssets, error) {
	cfg, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("%w: decode GIF config: %w", ErrInvalidSticker, err)
	}
	if err := validateStickerConfigDims(cfg.Width, cfg.Height); err != nil {
		return CustomStickerAssets{}, err
	}
	if _, err := countRawGIFFrames(data); err != nil {
		return CustomStickerAssets{}, err
	}

	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("%w: decode GIF: %w", ErrInvalidSticker, err)
	}
	if len(g.Image) == 0 {
		return CustomStickerAssets{}, fmt.Errorf("%w: GIF contains no frames", ErrInvalidSticker)
	}

	canvasW := g.Config.Width
	canvasH := g.Config.Height
	if canvasW <= 0 || canvasH <= 0 {
		canvasW = g.Image[0].Bounds().Dx()
		canvasH = g.Image[0].Bounds().Dy()
	}
	if err := validateStickerConfigDims(canvasW, canvasH); err != nil {
		return CustomStickerAssets{}, err
	}

	rawDelays := make([]int, len(g.Image))
	for i := range g.Image {
		cs := 0
		if i < len(g.Delay) {
			cs = g.Delay[i]
		}
		ms := cs * 10
		if cs <= 1 {
			ms = customStickerDefaultDelayMs
		}
		if ms > customStickerMaxDelayMs {
			ms = customStickerMaxDelayMs
		}
		rawDelays[i] = ms
	}

	keep, keptDelays := selectAnimatedFrames(rawDelays, opts.MaxFPS, opts.MaxFrames)
	dstW, dstH := fitWithinDim(canvasW, canvasH, opts.MaxDim)

	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	var prevPix []byte
	scaledFrames := make([]image.Image, 0, len(keptDelays))

	for i, frame := range g.Image {
		frameRect := frame.Bounds()
		if err := validateStickerConfigDims(max(1, frameRect.Dx()), max(1, frameRect.Dy())); err != nil {
			return CustomStickerAssets{}, err
		}
		disposal := byte(gif.DisposalNone)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			if cap(prevPix) < len(canvas.Pix) {
				prevPix = make([]byte, len(canvas.Pix))
			} else {
				prevPix = prevPix[:len(canvas.Pix)]
			}
			copy(prevPix, canvas.Pix)
		}

		draw.Draw(canvas, frameRect, frame, frameRect.Min, draw.Over)
		if i < len(keep) && keep[i] {
			scaledFrames = append(scaledFrames, scaleToNRGBA(canvas, dstW, dstH))
		}

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, frameRect, image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			copy(canvas.Pix, prevPix)
		}
	}

	if len(scaledFrames) == 0 {
		return CustomStickerAssets{}, fmt.Errorf("%w: GIF produced zero output frames", ErrInvalidSticker)
	}
	return encodeScaledStickerFrames(scaledFrames, keptDelays, dstW, dstH, opts.Quality)
}

func encodeWebPCustomSticker(data []byte, opts CustomStickerOptions) (CustomStickerAssets, error) {
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("%w: decode WebP config: %w", ErrInvalidSticker, err)
	}
	if err := validateStickerConfigDims(cfg.Width, cfg.Height); err != nil {
		return CustomStickerAssets{}, err
	}
	hasANIM, anmfCount, err := inspectWebPContainer(data)
	if err != nil {
		return CustomStickerAssets{}, err
	}

	if hasANIM || anmfCount > 0 {
		decoded, err := webp.DecodeAll(bytes.NewReader(data))
		if err != nil {
			return CustomStickerAssets{}, fmt.Errorf("%w: decode animated WebP: %w", ErrInvalidSticker, err)
		}
		if len(decoded.Image) == 0 {
			return CustomStickerAssets{}, fmt.Errorf("%w: animated WebP contains no frames", ErrInvalidSticker)
		}
		b0 := decoded.Image[0].Bounds()
		srcW, srcH := b0.Dx(), b0.Dy()
		if err := validateStickerConfigDims(srcW, srcH); err != nil {
			return CustomStickerAssets{}, err
		}

		if srcW <= opts.MaxDim && srcH <= opts.MaxDim &&
			len(data) <= CustomStickerMaxOutputWebPBytes &&
			len(decoded.Image) <= opts.MaxFrames {
			thumbNRGBA := scaleToNRGBA(decoded.Image[0], srcW, srcH)
			thumbPNG, err := encodeSinglePNG(thumbNRGBA)
			if err != nil {
				return CustomStickerAssets{}, fmt.Errorf("encode sticker thumb png: %w", err)
			}
			return CustomStickerAssets{
				WebPData:   bytes.Clone(data),
				ThumbPNG:   thumbPNG,
				Width:      srcW,
				Height:     srcH,
				FrameCount: len(decoded.Image),
				Animated:   len(decoded.Image) > 1,
			}, nil
		}

		rawDelays := make([]int, len(decoded.Image))
		for i := range decoded.Image {
			d := 0
			if i < len(decoded.Delay) {
				d = decoded.Delay[i]
			}
			if d <= 0 {
				d = customStickerDefaultDelayMs
			}
			if d > customStickerMaxDelayMs {
				d = customStickerMaxDelayMs
			}
			rawDelays[i] = d
		}
		keep, keptDelays := selectAnimatedFrames(rawDelays, opts.MaxFPS, opts.MaxFrames)
		dstW, dstH := fitWithinDim(srcW, srcH, opts.MaxDim)
		scaledFrames := make([]image.Image, 0, len(keptDelays))
		for i, fr := range decoded.Image {
			if i < len(keep) && keep[i] {
				scaledFrames = append(scaledFrames, scaleToNRGBA(fr, dstW, dstH))
			}
		}
		if len(scaledFrames) == 0 {
			return CustomStickerAssets{}, fmt.Errorf("%w: WebP produced zero output frames", ErrInvalidSticker)
		}
		return encodeScaledStickerFrames(scaledFrames, keptDelays, dstW, dstH, opts.Quality)
	}

	img, err := webp.Decode(bytes.NewReader(data), webp.Options{AutoRotate: true})
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("%w: decode WebP: %w", ErrInvalidSticker, err)
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if err := validateStickerConfigDims(srcW, srcH); err != nil {
		return CustomStickerAssets{}, err
	}
	dstW, dstH := fitWithinDim(srcW, srcH, opts.MaxDim)
	scaled := scaleToNRGBA(img, dstW, dstH)
	return encodeScaledStickerFrames([]image.Image{scaled}, []int{0}, dstW, dstH, opts.Quality)
}

func encodePNGCustomSticker(data []byte, opts CustomStickerOptions) (CustomStickerAssets, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("%w: decode PNG config: %w", ErrInvalidSticker, err)
	}
	if err := validateStickerConfigDims(cfg.Width, cfg.Height); err != nil {
		return CustomStickerAssets{}, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("%w: decode PNG: %w", ErrInvalidSticker, err)
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if err := validateStickerConfigDims(srcW, srcH); err != nil {
		return CustomStickerAssets{}, err
	}
	dstW, dstH := fitWithinDim(srcW, srcH, opts.MaxDim)
	scaled := scaleToNRGBA(img, dstW, dstH)
	return encodeScaledStickerFrames([]image.Image{scaled}, []int{0}, dstW, dstH, opts.Quality)
}

func encodeScaledStickerFrames(frames []image.Image, delays []int, width, height, quality int) (CustomStickerAssets, error) {
	firstFrame, ok := frames[0].(*image.NRGBA)
	if !ok {
		firstFrame = scaleToNRGBA(frames[0], width, height)
	}
	thumbPNG, err := encodeSinglePNG(firstFrame)
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("encode sticker thumb png: %w", err)
	}

	var webpBuf bytes.Buffer
	webpOpts := webp.Options{
		Quality: quality,
		Method:  webp.DefaultMethod,
	}
	animated := len(frames) > 1
	if animated {
		err = webp.EncodeAll(&webpBuf, &webp.WEBP{
			Image:     frames,
			Delay:     delays,
			LoopCount: 0,
		}, webpOpts)
	} else {
		err = webp.Encode(&webpBuf, firstFrame, webpOpts)
	}
	if err != nil {
		return CustomStickerAssets{}, fmt.Errorf("encode sticker webp: %w", err)
	}
	if webpBuf.Len() > CustomStickerMaxOutputWebPBytes {
		return CustomStickerAssets{}, fmt.Errorf("%w: encoded WebP size %d exceeds %d bytes", ErrInvalidSticker, webpBuf.Len(), CustomStickerMaxOutputWebPBytes)
	}

	return CustomStickerAssets{
		WebPData:   webpBuf.Bytes(),
		ThumbPNG:   thumbPNG,
		Width:      width,
		Height:     height,
		FrameCount: len(frames),
		Animated:   animated,
	}, nil
}
