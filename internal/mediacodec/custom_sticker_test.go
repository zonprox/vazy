package mediacodec

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"

	"github.com/gen2brain/webp"
)

func makeSolidPaletted(w, h int, pal color.Palette, idx uint8) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	for i := range img.Pix {
		img.Pix[i] = idx
	}
	return img
}

func makeRectPaletted(rect image.Rectangle, pal color.Palette, idx uint8) *image.Paletted {
	img := image.NewPaletted(rect, pal)
	for i := range img.Pix {
		img.Pix[i] = idx
	}
	return img
}

func encodeTestGIF(t *testing.T, g *gif.GIF) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func TestEncodeCustomStickerGIFDisposalAndScaling(t *testing.T) {
	t.Parallel()

	pal := color.Palette{
		color.NRGBA{R: 0, G: 0, B: 0, A: 0},     // 0: transparent
		color.NRGBA{R: 255, G: 0, B: 0, A: 255}, // 1: red
		color.NRGBA{R: 0, G: 255, B: 0, A: 255}, // 2: green
		color.NRGBA{R: 0, G: 0, B: 255, A: 255}, // 3: blue
	}

	// 400x200 canvas -> proportional scaling at MaxDim=256 must produce 256x128.
	// Tests DisposalNone, DisposalBackground, and DisposalPrevious.
	f0 := makeSolidPaletted(400, 200, pal, 1) // full red
	f1 := makeRectPaletted(image.Rect(0, 0, 100, 100), pal, 2)
	f2 := makeRectPaletted(image.Rect(100, 0, 200, 100), pal, 3)
	f3 := makeRectPaletted(image.Rect(200, 0, 300, 100), pal, 2)

	gifBytes := encodeTestGIF(t, &gif.GIF{
		Image: []*image.Paletted{f0, f1, f2, f3},
		Delay: []int{10, 10, 10, 10},
		Disposal: []byte{
			gif.DisposalNone,
			gif.DisposalBackground,
			gif.DisposalPrevious,
			gif.DisposalNone,
		},
		Config: image.Config{ColorModel: pal, Width: 400, Height: 200},
	})

	assets, err := EncodeCustomSticker(gifBytes, CustomStickerOptions{})
	if err != nil {
		t.Fatalf("EncodeCustomSticker(GIF): %v", err)
	}
	if !assets.Animated || assets.FrameCount != 4 {
		t.Fatalf("unexpected animated/frameCount: animated=%v frames=%d", assets.Animated, assets.FrameCount)
	}
	if assets.Width != 256 || assets.Height != 128 {
		t.Fatalf("unexpected dimensions %dx%d, want 256x128", assets.Width, assets.Height)
	}
	if len(assets.WebPData) == 0 || len(assets.WebPData) > CustomStickerMaxOutputWebPBytes {
		t.Fatalf("unexpected WebPData size: %d", len(assets.WebPData))
	}

	thumbImg, err := png.Decode(bytes.NewReader(assets.ThumbPNG))
	if err != nil {
		t.Fatalf("png.Decode(ThumbPNG): %v", err)
	}
	if thumbImg.Bounds().Dx() != 256 || thumbImg.Bounds().Dy() != 128 {
		t.Fatalf("ThumbPNG dims = %dx%d, want 256x128", thumbImg.Bounds().Dx(), thumbImg.Bounds().Dy())
	}

	dec, err := webp.DecodeAll(bytes.NewReader(assets.WebPData))
	if err != nil {
		t.Fatalf("webp.DecodeAll: %v", err)
	}
	if len(dec.Image) != 4 {
		t.Fatalf("decoded WebP frames = %d, want 4", len(dec.Image))
	}

	// On frame 2 (after frame 1 cleared [0..100,0..100] with DisposalBackground), top-left pixel must be transparent.
	c2 := color.RGBAModel.Convert(dec.Image[2].At(10, 10)).(color.RGBA)
	if c2.A > 0x10 {
		t.Fatalf("expected DisposalBackground to clear frame 1 region before frame 2, got alpha=0x%x", c2.A)
	}
	// On frame 3 (after frame 2 used DisposalPrevious), frame 2's blue region [100..200,0..100] must be reverted to red.
	c3 := color.RGBAModel.Convert(dec.Image[3].At(96, 20)).(color.RGBA)
	if c3.A < 0xe0 || c3.R < 0xc0 || c3.B > 0x30 {
		t.Fatalf("expected DisposalPrevious to revert frame 2 blue region back to red, got rgba=(%x,%x,%x,%x)", c3.R, c3.G, c3.B, c3.A)
	}
}

func TestEncodeCustomStickerGIFDownsamplesFramesAndPreservesDuration(t *testing.T) {
	t.Parallel()

	pal := color.Palette{
		color.NRGBA{R: 0, G: 0, B: 0, A: 0},
		color.NRGBA{R: 255, G: 0, B: 0, A: 255},
		color.NRGBA{R: 0, G: 255, B: 0, A: 255},
		color.NRGBA{R: 0, G: 0, B: 255, A: 255},
		color.NRGBA{R: 255, G: 255, B: 0, A: 255},
		color.NRGBA{R: 255, G: 0, B: 255, A: 255},
	}

	const rawCount = 120
	frames := make([]*image.Paletted, rawCount)
	delays := make([]int, rawCount)
	disposals := make([]byte, rawCount)
	for i := range rawCount {
		fr := makeSolidPaletted(64, 64, pal, 1)
		// Paint a moving vertical stripe so kept frames remain visually distinct for libwebp.
		stripeX := (i * 2) % 60
		stripeIdx := uint8(2 + (i % 4))
		for y := range 64 {
			for x := stripeX; x < stripeX+4; x++ {
				fr.SetColorIndex(x, y, stripeIdx)
			}
		}
		frames[i] = fr
		delays[i] = 2 // 20ms each = 50 FPS, 2400ms total
		disposals[i] = gif.DisposalNone
	}

	gifBytes := encodeTestGIF(t, &gif.GIF{
		Image:    frames,
		Delay:    delays,
		Disposal: disposals,
		Config:   image.Config{ColorModel: pal, Width: 64, Height: 64},
	})

	assets, err := EncodeCustomSticker(gifBytes, CustomStickerOptions{
		MaxDim:    256,
		MaxFPS:    15,
		MaxFrames: 90,
		Quality:   78,
	})
	if err != nil {
		t.Fatalf("EncodeCustomSticker(120-frame GIF): %v", err)
	}
	if !assets.Animated {
		t.Fatalf("expected animated output")
	}
	if assets.FrameCount > CustomStickerMaxFrames {
		t.Fatalf("FrameCount = %d exceeds %d", assets.FrameCount, CustomStickerMaxFrames)
	}

	dec, err := webp.DecodeAll(bytes.NewReader(assets.WebPData))
	if err != nil {
		t.Fatalf("webp.DecodeAll: %v", err)
	}
	if len(dec.Delay) != assets.FrameCount {
		t.Fatalf("delay count %d != frame count %d", len(dec.Delay), assets.FrameCount)
	}
	totalMs := 0
	for i, d := range dec.Delay {
		if d < 67 {
			t.Fatalf("frame %d delay %dms violates 15 FPS cap (>= 67ms)", i, d)
		}
		totalMs += d
	}
	if totalMs != 2400 {
		t.Fatalf("total duration = %dms, want 2400ms", totalMs)
	}
}

func TestEncodeCustomStickerWebPAndPNG(t *testing.T) {
	t.Parallel()

	// 1. Animated WebP within bounds -> passthrough + frame-0 ThumbPNG.
	animIn := &webp.WEBP{
		Image: []image.Image{
			makePNGTestImage(128, 96, color.NRGBA{R: 255, G: 0, B: 0, A: 255}),
			makePNGTestImage(128, 96, color.NRGBA{R: 0, G: 255, B: 0, A: 255}),
		},
		Delay:     []int{120, 140},
		LoopCount: 0,
	}
	var animBuf bytes.Buffer
	if err := webp.EncodeAll(&animBuf, animIn, webp.Options{Quality: 80}); err != nil {
		t.Fatalf("webp.EncodeAll: %v", err)
	}
	passAssets, err := EncodeCustomSticker(animBuf.Bytes(), CustomStickerOptions{})
	if err != nil {
		t.Fatalf("EncodeCustomSticker(WebP passthrough): %v", err)
	}
	if !bytes.Equal(passAssets.WebPData, animBuf.Bytes()) {
		t.Fatalf("expected animated WebP within bounds to pass through unchanged")
	}
	if !passAssets.Animated || passAssets.FrameCount != 2 || passAssets.Width != 128 || passAssets.Height != 96 {
		t.Fatalf("unexpected passthrough metadata: %+v", passAssets)
	}
	if _, err := png.Decode(bytes.NewReader(passAssets.ThumbPNG)); err != nil {
		t.Fatalf("invalid ThumbPNG on passthrough: %v", err)
	}

	// 2. Oversized animated WebP -> resized proportionally & re-encoded.
	animBig := &webp.WEBP{
		Image: []image.Image{
			makePNGTestImage(320, 160, color.NRGBA{R: 10, G: 20, B: 200, A: 255}),
			makePNGTestImage(320, 160, color.NRGBA{R: 200, G: 20, B: 10, A: 255}),
		},
		Delay:     []int{100, 100},
		LoopCount: 0,
	}
	var animBigBuf bytes.Buffer
	if err := webp.EncodeAll(&animBigBuf, animBig, webp.Options{Quality: 80}); err != nil {
		t.Fatalf("webp.EncodeAll(big): %v", err)
	}
	resizedAssets, err := EncodeCustomSticker(animBigBuf.Bytes(), CustomStickerOptions{MaxDim: 128})
	if err != nil {
		t.Fatalf("EncodeCustomSticker(WebP resize): %v", err)
	}
	if resizedAssets.Width != 128 || resizedAssets.Height != 64 || !resizedAssets.Animated {
		t.Fatalf("unexpected resized WebP metadata: %+v", resizedAssets)
	}

	// 3. Static WebP -> scaled & encoded as static WebP.
	var staticWebP bytes.Buffer
	if err := webp.Encode(&staticWebP, makePNGTestImage(180, 360, color.NRGBA{R: 50, G: 180, B: 90, A: 255}), webp.Options{Quality: 80}); err != nil {
		t.Fatalf("webp.Encode(static): %v", err)
	}
	staticWebPAssets, err := EncodeCustomSticker(staticWebP.Bytes(), CustomStickerOptions{MaxDim: 256})
	if err != nil {
		t.Fatalf("EncodeCustomSticker(static WebP): %v", err)
	}
	if staticWebPAssets.Animated || staticWebPAssets.FrameCount != 1 || staticWebPAssets.Width != 128 || staticWebPAssets.Height != 256 {
		t.Fatalf("unexpected static WebP metadata: %+v", staticWebPAssets)
	}

	// 4. Static PNG -> scaled & encoded as static WebP + ThumbPNG.
	pngBytes := makePNGFrame(t, 300, 150, color.NRGBA{R: 255, G: 120, B: 30, A: 200})
	pngAssets, err := EncodeCustomSticker(pngBytes, CustomStickerOptions{MaxDim: 256})
	if err != nil {
		t.Fatalf("EncodeCustomSticker(PNG): %v", err)
	}
	if pngAssets.Animated || pngAssets.FrameCount != 1 || pngAssets.Width != 256 || pngAssets.Height != 128 {
		t.Fatalf("unexpected PNG sticker metadata: %+v", pngAssets)
	}
	if _, err := webp.DecodeConfig(bytes.NewReader(pngAssets.WebPData)); err != nil {
		t.Fatalf("invalid static WebP output from PNG: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(pngAssets.ThumbPNG)); err != nil {
		t.Fatalf("invalid ThumbPNG output from PNG: %v", err)
	}
}

func TestEncodeCustomStickerPreDecodeOOMGuards(t *testing.T) {
	t.Parallel()

	// Empty and oversized input.
	if _, err := EncodeCustomSticker(nil, CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for empty input, got %v", err)
	}
	tooBig := make([]byte, CustomStickerMaxInputBytes+1)
	if _, err := EncodeCustomSticker(tooBig, CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for oversized input, got %v", err)
	}

	// Disallowed format (HTML / JPEG).
	if _, err := EncodeCustomSticker([]byte("<html>nope</html>"), CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for HTML, got %v", err)
	}

	// Synthetic GIF header claiming 4097x100 (exceeds CustomStickerMaxConfigDim).
	gifHeaderBigDim := []byte{
		'G', 'I', 'F', '8', '9', 'a',
		0x01, 0x10, // width = 4097
		0x64, 0x00, // height = 100
		0x00, 0x00, 0x00,
		0x3B,
	}
	if _, err := EncodeCustomSticker(gifHeaderBigDim, CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for 4097x100 GIF header, got %v", err)
	}

	// Synthetic GIF header claiming 3000x3000 (exceeds CustomStickerMaxFramePixels).
	gifHeaderBigPixels := []byte{
		'G', 'I', 'F', '8', '9', 'a',
		0xB8, 0x0B, // width = 3000
		0xB8, 0x0B, // height = 3000
		0x00, 0x00, 0x00,
		0x3B,
	}
	if _, err := EncodeCustomSticker(gifHeaderBigPixels, CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for 3000x3000 GIF header, got %v", err)
	}

	// Synthetic GIF with 501 tiny 1x1 frame descriptors (exceeds CustomStickerMaxRawFrames).
	var gifMany bytes.Buffer
	gifMany.Write([]byte{'G', 'I', 'F', '8', '9', 'a', 1, 0, 1, 0, 0x80, 0, 0, 0, 0, 0, 255, 255, 255})
	for range CustomStickerMaxRawFrames + 1 {
		gifMany.Write([]byte{0x2C, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 2, 0x44, 0x01, 0})
	}
	gifMany.WriteByte(0x3B)
	if _, err := EncodeCustomSticker(gifMany.Bytes(), CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for >500 raw GIF frames, got %v", err)
	}

	// Synthetic PNG header claiming 4097x4097.
	var pngBig bytes.Buffer
	pngBig.Write(PNGSignatureBytes)
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], 4097)
	binary.BigEndian.PutUint32(ihdr[4:8], 4097)
	ihdr[8] = 8
	ihdr[9] = 6
	writePNGChunk(&pngBig, "IHDR", ihdr[:])
	writePNGChunk(&pngBig, "IEND", nil)
	if _, err := EncodeCustomSticker(pngBig.Bytes(), CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for 4097x4097 PNG header, got %v", err)
	}

	// Synthetic WebP RIFF with 501 ANMF chunks (valid VP8X header + 501 zero-payload ANMF chunks).
	var webpMany bytes.Buffer
	webpMany.WriteString("RIFF")
	var riffSize [4]byte
	webpMany.Write(riffSize[:])
	webpMany.WriteString("WEBP")
	webpMany.WriteString("VP8X")
	_ = binary.Write(&webpMany, binary.LittleEndian, uint32(10))
	webpMany.Write([]byte{0x02, 0, 0, 0, 15, 0, 0, 15, 0, 0}) // 16x16 animated
	webpMany.WriteString("ANIM")
	_ = binary.Write(&webpMany, binary.LittleEndian, uint32(6))
	webpMany.Write([]byte{0, 0, 0, 0, 0, 0})
	for range CustomStickerMaxRawFrames + 1 {
		webpMany.WriteString("ANMF")
		_ = binary.Write(&webpMany, binary.LittleEndian, uint32(0))
	}
	rawWebP := webpMany.Bytes()
	binary.LittleEndian.PutUint32(rawWebP[4:8], uint32((len(rawWebP)-8)&0xffffffff))
	if _, err := EncodeCustomSticker(rawWebP, CustomStickerOptions{}); !errors.Is(err, ErrInvalidSticker) {
		t.Fatalf("expected ErrInvalidSticker for >500 raw WebP ANMF chunks, got %v", err)
	}
}

func makePNGTestImage(w, h int, c color.NRGBA) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}
