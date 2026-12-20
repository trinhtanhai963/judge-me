package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

func makeTestPNGWithText(t *testing.T, w, h int, metaKey, metaVal string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	raw := buf.Bytes()
	if metaKey == "" {
		return raw
	}
	// Inject a PNG tEXt chunk right before the trailing IEND chunk (12 bytes).
	textData := append([]byte(metaKey), 0)
	textData = append(textData, []byte(metaVal)...)
	chunk := make([]byte, 0, 12+len(textData))
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, uint32(len(textData)))
	chunk = append(chunk, lenBuf...)
	chunkType := []byte("tEXt")
	chunk = append(chunk, chunkType...)
	chunk = append(chunk, textData...)
	crc := crc32.NewIEEE()
	crc.Write(chunkType)
	crc.Write(textData)
	crcBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(crcBuf, crc.Sum32())
	chunk = append(chunk, crcBuf...)

	if len(raw) < 12 {
		t.Fatalf("unexpected short png")
	}
	out := make([]byte, 0, len(raw)+len(chunk))
	out = append(out, raw[:len(raw)-12]...)
	out = append(out, chunk...)
	out = append(out, raw[len(raw)-12:]...)
	return out
}

func TestConvertToWebPStripsMetadataAndProducesRIFFWebP(t *testing.T) {
	if _, err := os.Stat(ConvertBinary); err != nil {
		t.Skipf("%s not installed; skipping WebP conversion test", ConvertBinary)
	}

	const secret = "SECRET-GPS-EXIF-123456"
	pngBytes := makeTestPNGWithText(t, 400, 300, "Comment", secret)
	if !bytes.Contains(pngBytes, []byte(secret)) {
		t.Fatalf("expected test PNG to contain injected metadata")
	}

	out, hash, err := ConvertToWebP(context.Background(), pngBytes, Options{
		MaxWidth:  1920,
		MaxHeight: 1920,
		Quality:   DefaultQuality,
	})
	if err != nil {
		t.Fatalf("ConvertToWebP failed: %v", err)
	}
	if len(out) < 12 || string(out[0:4]) != "RIFF" || string(out[8:12]) != "WEBP" {
		t.Fatalf("output is not valid RIFF/WEBP (len=%d)", len(out))
	}
	if len(hash) != 64 {
		t.Fatalf("expected 64-char sha256 hex, got %q", hash)
	}
	if bytes.Contains(out, []byte(secret)) {
		t.Fatalf("expected metadata %q to be stripped from WebP output", secret)
	}
}

func TestConvertAvatarToWebPResizes(t *testing.T) {
	if _, err := os.Stat(ConvertBinary); err != nil {
		t.Skipf("%s not installed; skipping avatar WebP conversion test", ConvertBinary)
	}
	pngBytes := makeTestPNGWithText(t, 512, 384, "", "")
	out, hash, err := ConvertAvatarToWebP(context.Background(), pngBytes)
	if err != nil {
		t.Fatalf("ConvertAvatarToWebP failed: %v", err)
	}
	if DetectImageFormat(out, false) != "webp" || len(hash) != 64 {
		t.Fatalf("invalid avatar WebP output (hash len=%d)", len(hash))
	}
}

func TestConvertToWebPRejectsBogusOversizedAndDisallowedGIF(t *testing.T) {
	if _, _, err := ConvertToWebP(context.Background(), []byte("not an image"), Options{}); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for bogus data, got %v", err)
	}
	if _, _, err := ConvertToWebP(context.Background(), nil, Options{}); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for empty data, got %v", err)
	}
	big := make([]byte, 128)
	if _, _, err := ConvertToWebP(context.Background(), big, Options{MaxBytes: 64}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for oversized input, got %v", err)
	}
	gifHeader := []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	if _, _, err := ConvertAvatarToWebP(context.Background(), gifHeader); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("expected ErrUnsupportedFormat for GIF in avatar converter, got %v", err)
	}
	if DetectImageFormat(gifHeader, true) != "gif" {
		t.Fatalf("expected GIF to be detected when allowGIF=true")
	}
}
