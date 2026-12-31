package mediacodec

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"vazy/internal/zalo"
)

func makePNGFrame(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeSpritePNG(t *testing.T, frameSize int, colors []color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, frameSize*len(colors), frameSize))
	for i, c := range colors {
		for y := range frameSize {
			for x := range frameSize {
				img.SetNRGBA(i*frameSize+x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeStickerZIP(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip.Create %s: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip.Write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip.Close: %v", err)
	}
	return buf.Bytes()
}

func TestCodecStickerURLsAndJXLCompat(t *testing.T) {
	t.Parallel()

	webpc := "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=41957&size=130&version=2"
	if !IsZaloStickerAssetURL(webpc) || !IsZaloStickerWebpcURL(webpc) || IsZaloStickerSpriteURL(webpc) {
		t.Fatalf("unexpected webpc URL classification")
	}
	sprite, ok := ZaloSiblingSpriteURL(webpc)
	if !ok || !IsZaloStickerSpriteURL(sprite) {
		t.Fatalf("ZaloSiblingSpriteURL failed: (%q, %v)", sprite, ok)
	}
	backWebpc, ok := ZaloSiblingWebpcURL(sprite)
	if !ok || !IsZaloStickerWebpcURL(backWebpc) {
		t.Fatalf("ZaloSiblingWebpcURL failed: (%q, %v)", backWebpc, ok)
	}

	jxl := "https://s120-ava-talk.zadn.vn/a/b/c.jxl"
	compat, changed := ResolveZaloJXLCompatURL(jxl, true)
	if !changed || compat != "https://s120-ava-talk.zadn.vn/a/b/c.jpg" {
		t.Fatalf("ResolveZaloJXLCompatURL = (%q, %v)", compat, changed)
	}
	if orig, ch := ResolveZaloJXLCompatURL(jxl, false); ch || orig != jxl {
		t.Fatalf("ResolveZaloJXLCompatURL(preferJPEG=false) = (%q, %v)", orig, ch)
	}
	if orig, ch := ResolveZaloJXLCompatURL("https://evil.example.com/a.jxl", true); ch || orig != "https://evil.example.com/a.jxl" {
		t.Fatalf("non-Zalo host must not rewrite JXL URL, got (%q, %v)", orig, ch)
	}

	// /jxl/ segment + .jxl extension + jxlstatus query param + userinfo rejection + .zdn.vn host
	segURL := "https://b-f1-zpc.zdn.vn/jxl/4896608907741664546/abc.jxl?jxlstatus=1&w=800"
	compatSeg, changedSeg := zalo.RewriteZaloJXLURL(segURL, true)
	if !changedSeg || compatSeg != "https://b-f1-zpc.zdn.vn/jpg/4896608907741664546/abc.jpg?w=800" {
		t.Fatalf("RewriteZaloJXLURL(segURL) = (%q, %v)", compatSeg, changedSeg)
	}
	if orig, ch := zalo.RewriteZaloJXLURL("https://user:pass@b-f1-zpc.zdn.vn/jxl/abc.jxl", true); ch || orig == "" {
		t.Fatalf("userinfo JXL URL must not rewrite, got (%q, %v)", orig, ch)
	}
	if orig, ch := zalo.RewriteZaloJXLURL("https://b-f1-zpc.zdn.vn/jpg/abc.jpg?w=800", true); ch || orig != "https://b-f1-zpc.zdn.vn/jpg/abc.jpg?w=800" {
		t.Fatalf("non-JXL URL must not report changed, got (%q, %v)", orig, ch)
	}
}

func TestCodecSpriteZIPAndStaticExtraction(t *testing.T) {
	t.Parallel()

	sprite := makeSpritePNG(t, 24, []color.NRGBA{
		{R: 255, G: 0, B: 0, A: 255},
		{R: 0, G: 255, B: 0, A: 128},
		{R: 0, G: 0, B: 255, A: 255},
	})
	apng, err := TranscodeZaloSpriteToAPNG(sprite, 110, false)
	if err != nil || !IsAnimatedPNG(apng) {
		t.Fatalf("TranscodeZaloSpriteToAPNG failed: err=%v animated=%v", err, IsAnimatedPNG(apng))
	}
	staticFromAPNG, err := ExtractStaticPNGFromAPNG(apng)
	if err != nil || IsAnimatedPNG(staticFromAPNG) {
		t.Fatalf("ExtractStaticPNGFromAPNG failed: err=%v animated=%v", err, IsAnimatedPNG(staticFromAPNG))
	}
	w, h, ok := InspectPNGDimensions(staticFromAPNG)
	if !ok || w != 24 || h != 24 {
		t.Fatalf("unexpected static PNG dimensions %dx%d (ok=%v)", w, h, ok)
	}

	zipBytes := makeStickerZIP(t, map[string][]byte{
		"01.png":   makePNGFrame(t, 24, 24, color.NRGBA{R: 10, G: 20, B: 30, A: 255}),
		"02.png":   makePNGFrame(t, 24, 24, color.NRGBA{R: 40, G: 50, B: 60, A: 255}),
		"metadata": []byte(`{"duration":[125]}`),
	})
	zipAPNG, err := TranscodeZaloStickerZIPToAPNG(zipBytes, false)
	if err != nil || !IsAnimatedPNG(zipAPNG) {
		t.Fatalf("TranscodeZaloStickerZIPToAPNG failed: err=%v animated=%v", err, IsAnimatedPNG(zipAPNG))
	}
	zipStatic, err := TranscodeZaloStickerZIPToAPNG(zipBytes, true)
	if err != nil || IsAnimatedPNG(zipStatic) {
		t.Fatalf("TranscodeZaloStickerZIPToAPNG(static) failed: err=%v animated=%v", err, IsAnimatedPNG(zipStatic))
	}
}
