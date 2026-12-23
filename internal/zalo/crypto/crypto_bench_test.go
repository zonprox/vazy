package crypto

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"testing"
)

func BenchmarkDecryptWSFrameGCMGzip(b *testing.B) {
	key := bytes.Repeat([]byte{0x42}, 32)
	keyB64 := base64.StdEncoding.EncodeToString(key)

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte(`{"msgs":[{"msgId":"1","uidFrom":"2","content":"Xin chào thế giới Zalo WebSocket frame!"}]}`))
	_ = gw.Close()

	block, err := aes.NewCipher(key)
	if err != nil {
		b.Fatal(err)
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, wsGCMNonceSize)
	if err != nil {
		b.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{0x01}, wsGCMNonceSize)
	aad := bytes.Repeat([]byte{0x02}, wsGCMAADSize)
	ct := gcm.Seal(nil, nonce, gzBuf.Bytes(), aad)
	frame := append(append(append([]byte{}, nonce...), aad...), ct...)
	payload := base64.StdEncoding.EncodeToString(frame)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, decErr := DecryptWSFrame(keyB64, wsEncryptModeGCMZlib, payload)
		if decErr != nil || len(out) == 0 {
			b.Fatalf("DecryptWSFrame failed: %v", decErr)
		}
	}
}
