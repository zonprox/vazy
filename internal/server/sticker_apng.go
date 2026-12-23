package server

import "vazy/internal/mediacodec"

const (
	stickerAPNGMaxZIPBytes = mediacodec.StickerAPNGMaxZIPBytes
	stickerAPNGMinDelayMs  = mediacodec.StickerAPNGMinDelayMs
	stickerAPNGMaxDelayMs  = mediacodec.StickerAPNGMaxDelayMs
)

var pngSignatureBytes = mediacodec.PNGSignatureBytes

func isZaloStickerAssetURL(rawURL string) bool {
	return mediacodec.IsZaloStickerAssetURL(rawURL)
}

func isZaloStickerWebpcURL(rawURL string) bool {
	return mediacodec.IsZaloStickerWebpcURL(rawURL)
}

func zaloSiblingSpriteURL(rawURL string) (string, bool) {
	return mediacodec.ZaloSiblingSpriteURL(rawURL)
}

func zaloSiblingWebpcURL(rawURL string) (string, bool) {
	return mediacodec.ZaloSiblingWebpcURL(rawURL)
}

func isAnimatedPNG(data []byte) bool {
	return mediacodec.IsAnimatedPNG(data)
}

func isAnimatedWebP(data []byte) bool {
	return mediacodec.IsAnimatedWebP(data)
}

func inspectPNGDimensions(data []byte) (int, int, bool) {
	return mediacodec.InspectPNGDimensions(data)
}

func isHorizontalSpritePNG(data []byte) bool {
	return mediacodec.IsHorizontalSpritePNG(data)
}

func transcodeZaloSpriteToAPNG(spriteData []byte, frameDelayMs int, staticOnly bool) ([]byte, error) {
	return mediacodec.TranscodeZaloSpriteToAPNG(spriteData, frameDelayMs, staticOnly)
}

func transcodeZaloStickerZIPToAPNG(zipBytes []byte, staticOnly bool) ([]byte, error) {
	return mediacodec.TranscodeZaloStickerZIPToAPNG(zipBytes, staticOnly)
}

func clampStickerDelayMs(ms int) int {
	return mediacodec.ClampStickerDelayMs(ms)
}
