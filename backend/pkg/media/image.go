package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"
)

const (
	// DefaultMaxInputBytes caps raw uploaded image payloads at 5 MiB.
	DefaultMaxInputBytes int64 = 5 * 1024 * 1024
	// DefaultMaxOutputBytes caps decoded/converted WebP payloads at 20 MiB.
	DefaultMaxOutputBytes int64 = 20 * 1024 * 1024
	// DefaultMaxWidth and DefaultMaxHeight bound general community image uploads.
	DefaultMaxWidth  = 1920
	DefaultMaxHeight = 1920
	// AvatarMaxWidth and AvatarMaxHeight bound user avatar images.
	AvatarMaxWidth  = 256
	AvatarMaxHeight = 256
	// DefaultQuality sets lossy WebP compression quality.
	DefaultQuality = 82
	// ConvertBinary is the expected local path to ImageMagick's convert binary.
	ConvertBinary = "/usr/bin/convert"

	defaultTimeout = 15 * time.Second
)

var (
	ErrTooLarge          = errors.New("media: image exceeds maximum allowed size")
	ErrUnsupportedFormat = errors.New("media: unsupported image format")
	ErrConverterMissing  = errors.New("media: image converter binary not found")
	ErrConvertFailed     = errors.New("media: image conversion failed")
)

// Options configures safe WebP transcoding.
type Options struct {
	MaxBytes  int64
	MaxWidth  int
	MaxHeight int
	Quality   int
	AllowGIF  bool
	Binary    string
}

// DetectImageFormat identifies an image solely by its magic bytes.
// It returns "png", "jpeg", "webp", "gif" (only when allowGIF is true), or "".
func DetectImageFormat(data []byte, allowGIF bool) string {
	if len(data) >= 8 &&
		data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G' &&
		data[4] == '\r' && data[5] == '\n' && data[6] == 0x1a && data[7] == '\n' {
		return "png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpeg"
	}
	if len(data) >= 12 &&
		string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "webp"
	}
	if allowGIF && len(data) >= 6 &&
		(string(data[0:6]) == "GIF87a" || string(data[0:6]) == "GIF89a") {
		return "gif"
	}
	return ""
}

// ConvertToWebP validates magic bytes and size, invokes ImageMagick directly
// without a shell and with strict resource limits, strips all metadata/EXIF,
// optionally downscales, and encodes to WebP. Returns WebP bytes and SHA-256 hex.
func ConvertToWebP(ctx context.Context, data []byte, opts Options) ([]byte, string, error) {
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxInputBytes
	}
	if len(data) == 0 {
		return nil, "", ErrUnsupportedFormat
	}
	if int64(len(data)) > maxBytes {
		return nil, "", ErrTooLarge
	}

	format := DetectImageFormat(data, opts.AllowGIF)
	if format == "" {
		return nil, "", ErrUnsupportedFormat
	}

	bin := opts.Binary
	if bin == "" {
		bin = ConvertBinary
	}
	if _, err := os.Stat(bin); err != nil {
		return nil, "", fmt.Errorf("%w: %s", ErrConverterMissing, bin)
	}

	quality := opts.Quality
	if quality <= 0 {
		quality = DefaultQuality
	} else if quality > 100 {
		quality = 100
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}

	// Explicit input format prefix prevents ImageMagick delegate/SSRF/file-read attacks.
	inputSpec := format + ":-"
	if format == "gif" {
		// Select the first frame to prevent animated GIF decompression bombs.
		inputSpec = "gif:-[0]"
	}

	args := []string{
		"-limit", "memory", "128MiB",
		"-limit", "map", "256MiB",
		"-limit", "disk", "128MiB",
		"-limit", "time", "10",
		"-limit", "thread", "1",
		inputSpec,
		"-auto-orient",
		"-strip",
	}
	if opts.MaxWidth > 0 && opts.MaxHeight > 0 {
		args = append(args, "-resize", fmt.Sprintf("%dx%d>", opts.MaxWidth, opts.MaxHeight))
	}
	args = append(args, "-quality", strconv.Itoa(quality), "webp:-")

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, max: 4096}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrConvertFailed, err)
	}
	if err := cmd.Start(); err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrConvertFailed, err)
	}

	out, readErr := io.ReadAll(io.LimitReader(stdoutPipe, DefaultMaxOutputBytes+1))
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrConvertFailed, readErr)
	}
	if int64(len(out)) > DefaultMaxOutputBytes {
		return nil, "", ErrTooLarge
	}
	if waitErr != nil {
		return nil, "", fmt.Errorf("%w: %v (%s)", ErrConvertFailed, waitErr, stderr.String())
	}
	if DetectImageFormat(out, false) != "webp" {
		return nil, "", fmt.Errorf("%w: converter did not produce WebP output", ErrConvertFailed)
	}

	sum := sha256.Sum256(out)
	return out, hex.EncodeToString(sum[:]), nil
}

// ConvertAvatarToWebP converts PNG/JPEG/WebP avatar uploads (no GIF) to max 256x256 WebP.
func ConvertAvatarToWebP(ctx context.Context, data []byte) ([]byte, string, error) {
	return ConvertToWebP(ctx, data, Options{
		MaxBytes:  DefaultMaxInputBytes,
		MaxWidth:  AvatarMaxWidth,
		MaxHeight: AvatarMaxHeight,
		Quality:   DefaultQuality,
		AllowGIF:  false,
	})
}

type limitedWriter struct {
	w   *bytes.Buffer
	max int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.w.Len() >= l.max {
		return len(p), nil
	}
	rem := l.max - l.w.Len()
	if len(p) > rem {
		l.w.Write(p[:rem])
		return len(p), nil
	}
	return l.w.Write(p)
}
