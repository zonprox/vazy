package mediacodec

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"testing"
)

func buildIHDRChunk(w, h uint32) []byte {
	var data [13]byte
	binary.BigEndian.PutUint32(data[0:4], w)
	binary.BigEndian.PutUint32(data[4:8], h)
	data[8] = 8 // bit depth
	data[9] = 6 // RGBA
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(data)))
	chunk.WriteString("IHDR")
	chunk.Write(data[:])
	crc := crc32.ChecksumIEEE(append([]byte("IHDR"), data[:]...))
	_ = binary.Write(&chunk, binary.BigEndian, crc)
	return chunk.Bytes()
}

func buildACTLChunk(numFrames, numPlays uint32) []byte {
	var data [8]byte
	binary.BigEndian.PutUint32(data[0:4], numFrames)
	binary.BigEndian.PutUint32(data[4:8], numPlays)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(data)))
	chunk.WriteString("acTL")
	chunk.Write(data[:])
	crc := crc32.ChecksumIEEE(append([]byte("acTL"), data[:]...))
	_ = binary.Write(&chunk, binary.BigEndian, crc)
	return chunk.Bytes()
}

// Regression test for CRITICAL S4-1: zero-click APNG/PNG pixel-flood OOM in ExtractStaticPNGFromAPNG.
func TestExtractStaticPNGFromAPNGRejectsPixelFloodOOM(t *testing.T) {
	t.Parallel()

	var payload bytes.Buffer
	payload.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	// 50,000 x 50,000 RGBA with acTL (animated PNG) would allocate ~10 GiB if png.Decode ran before InspectPNGDimensions.
	payload.Write(buildIHDRChunk(50_000, 50_000))
	payload.Write(buildACTLChunk(2, 0))
	// Minimal IEND chunk
	payload.Write([]byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xAE, 0x42, 0x60, 0x82})

	if _, err := ExtractStaticPNGFromAPNG(payload.Bytes()); err == nil {
		t.Fatal("expected ExtractStaticPNGFromAPNG to reject 50000x50000 pixel-flood APNG")
	}
}

// Regression test for S4-7: sticker ZIP entry count bomb cap.
func TestTranscodeStickerZIPRejectsExcessEntries(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := range 300 {
		w, err := zw.Create(fmt.Sprintf("f%03d.txt", i))
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = w.Write([]byte("x"))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	if _, err := TranscodeZaloStickerZIPToAPNG(buf.Bytes(), false); err == nil {
		t.Fatal("expected TranscodeZaloStickerZIPToAPNG to reject ZIP exceeding max entry cap")
	}
}
