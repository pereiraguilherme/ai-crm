package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/image/webp"
)

type PreviewFile struct {
	Path string
	MIME string
	Size int64
}

// MakePreview returns a validated source image or writes a browser-playable MP4
// to outputPath. maxBytes applies to the returned file.
func MakePreview(ctx context.Context, sourcePath, outputPath, mimeType string, maxBytes int64) (PreviewFile, error) {
	if err := ctx.Err(); err != nil {
		return PreviewFile{}, err
	}
	if maxBytes <= 0 {
		return PreviewFile{}, errors.New("preview byte limit must be positive")
	}
	mediaType, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return PreviewFile{}, fmt.Errorf("invalid preview MIME type: %w", err)
	}
	switch mediaType {
	case "image/jpeg", "image/png", "image/webp", "video/mp4", "video/quicktime":
	default:
		return PreviewFile{}, fmt.Errorf("unsupported preview MIME type %q", mediaType)
	}

	source, err := os.Stat(sourcePath)
	if err != nil {
		return PreviewFile{}, fmt.Errorf("stat preview source: %w", err)
	}
	if !source.Mode().IsRegular() || source.Size() == 0 {
		return PreviewFile{}, errors.New("preview source must be a nonempty regular file")
	}
	if mediaType == "video/mp4" || mediaType == "video/quicktime" {
		return convertVideo(ctx, sourcePath, outputPath, source, maxBytes)
	}
	if source.Size() > maxBytes {
		return PreviewFile{}, fmt.Errorf("preview exceeds %d byte limit", maxBytes)
	}
	if err := verifyImage(ctx, sourcePath, mediaType, source.Size()); err != nil {
		return PreviewFile{}, fmt.Errorf("invalid %s preview source: %w", mediaType, err)
	}
	return PreviewFile{Path: sourcePath, MIME: mediaType, Size: source.Size()}, nil
}

type previewReader struct {
	ctx context.Context
	io.Reader
}

func (r previewReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func verifyImage(ctx context.Context, path, mediaType string, size int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	r := previewReader{ctx: ctx, Reader: f}
	var trailer string
	var config image.Config
	var decode func(io.Reader) (image.Image, error)
	switch mediaType {
	case "image/jpeg":
		config, err = jpeg.DecodeConfig(r)
		decode = jpeg.Decode
		trailer = "\xff\xd9"
	case "image/png":
		config, err = png.DecodeConfig(r)
		decode = png.Decode
		trailer = "\x00\x00\x00\x00IEND\xae\x42\x60\x82"
	case "image/webp":
		return verifyWebP(ctx, f, size)
	}
	if err != nil {
		return err
	}
	// The config decoders may succeed before the pixel payload has been read.
	var tail [12]byte
	n := len(trailer)
	if size < int64(n) {
		return io.ErrUnexpectedEOF
	}
	if _, err := f.ReadAt(tail[:n], size-int64(n)); err != nil {
		return err
	}
	if string(tail[:n]) != trailer {
		return errors.New("missing image end marker")
	}
	if !validDimensions(config) {
		return errors.New("image exceeds preview pixel budget")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = decode(r)
	return err
}

func validDimensions(config image.Config) bool {
	const maxPixels = 40_000_000
	return config.Width > 0 && config.Height > 0 && config.Width <= maxPixels/config.Height
}

func verifyWebP(ctx context.Context, f *os.File, size int64) error {
	var riff [12]byte
	if _, err := f.ReadAt(riff[:], 0); err != nil {
		return err
	}
	if string(riff[:4]) != "RIFF" || string(riff[8:]) != "WEBP" ||
		int64(binary.LittleEndian.Uint32(riff[4:8]))+8 != size {
		return errors.New("invalid WebP RIFF header or length")
	}

	var animated, hasAnimationHeader, hasImage bool
	var canvasWidth, canvasHeight int
	for offset := int64(len(riff)); offset < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind, data, length, next, err := readWebPChunk(f, offset, size)
		if err != nil {
			return err
		}
		first := offset == int64(len(riff))
		switch kind {
		case "VP8X":
			var features [10]byte
			if !first || length != int64(len(features)) {
				return errors.New("invalid WebP extended header")
			}
			if _, err := f.ReadAt(features[:], data); err != nil {
				return err
			}
			width := 1 + int(features[4]) + int(features[5])<<8 + int(features[6])<<16
			height := 1 + int(features[7]) + int(features[8])<<8 + int(features[9])<<16
			if !validDimensions(image.Config{Width: width, Height: height}) {
				return errors.New("WebP canvas exceeds preview pixel budget")
			}
			canvasWidth, canvasHeight = width, height
			animated = features[0]&0x02 != 0
		case "VP8 ", "VP8L":
			if animated || hasImage {
				return errors.New("unexpected WebP image chunk")
			}
			if err := verifyWebPFrame(ctx, f, kind, data, length); err != nil {
				return err
			}
			hasImage = true
		case "ANIM":
			if !animated || hasAnimationHeader || length != 6 {
				return errors.New("invalid WebP animation header")
			}
			hasAnimationHeader = true
		case "ANMF":
			if !hasAnimationHeader || length < 16 {
				return errors.New("invalid WebP animation frame")
			}
			var frame [16]byte
			if _, err := f.ReadAt(frame[:], data); err != nil {
				return err
			}
			read24 := func(part []byte) int { return int(part[0]) | int(part[1])<<8 | int(part[2])<<16 }
			x, y := 2*read24(frame[:3]), 2*read24(frame[3:6])
			width, height := 1+read24(frame[6:9]), 1+read24(frame[9:12])
			if x+width > canvasWidth || y+height > canvasHeight {
				return errors.New("WebP animation frame lies outside its canvas")
			}
			if err := verifyWebPAnimationFrame(ctx, f, data+16, data+length, width, height); err != nil {
				return err
			}
			hasImage = true
		default:
			if first {
				return errors.New("missing WebP image header")
			}
		}
		offset = next
	}
	if !hasImage {
		return errors.New("missing WebP image data")
	}
	if !animated {
		_, err := webp.Decode(previewReader{ctx: ctx, Reader: io.NewSectionReader(f, 0, size)})
		return err
	}
	return ctx.Err()
}

func readWebPChunk(f *os.File, offset, end int64) (kind string, data, length, next int64, err error) {
	var chunk [8]byte
	if end-offset < int64(len(chunk)) {
		return "", 0, 0, 0, io.ErrUnexpectedEOF
	}
	if _, err := f.ReadAt(chunk[:], offset); err != nil {
		return "", 0, 0, 0, err
	}
	data = offset + int64(len(chunk))
	length = int64(binary.LittleEndian.Uint32(chunk[4:]))
	next = data + length + length%2
	if next > end {
		return "", 0, 0, 0, io.ErrUnexpectedEOF
	}
	return string(chunk[:4]), data, length, next, nil
}

func verifyWebPAnimationFrame(ctx context.Context, f *os.File, offset, end int64, width, height int) error {
	kind, data, length, next, err := readWebPChunk(f, offset, end)
	if err != nil {
		return err
	}
	if kind == "ALPH" {
		imageKind, _, _, imageEnd, err := readWebPChunk(f, next, end)
		if err != nil {
			return err
		}
		if imageKind != "VP8 " || imageEnd != end {
			return errors.New("invalid WebP animation alpha or image chunk")
		}
		var header [30]byte
		copy(header[:4], "RIFF")
		binary.LittleEndian.PutUint32(header[4:8], uint32(22+end-offset))
		copy(header[8:16], "WEBPVP8X")
		binary.LittleEndian.PutUint32(header[16:20], 10)
		header[20] = 0x10
		write24 := func(part []byte, value int) { part[0], part[1], part[2] = byte(value), byte(value>>8), byte(value>>16) }
		write24(header[24:27], width-1)
		write24(header[27:30], height-1)
		r := previewReader{ctx: ctx, Reader: io.MultiReader(bytes.NewReader(header[:]), io.NewSectionReader(f, offset, end-offset))}
		_, err = webp.Decode(r)
		return err
	}
	if (kind != "VP8 " && kind != "VP8L") || next != end {
		return errors.New("missing WebP animation image data")
	}
	return verifyWebPFrame(ctx, f, kind, data, length)
}

func verifyWebPFrame(ctx context.Context, f *os.File, kind string, offset, size int64) error {
	var header [20]byte
	copy(header[:4], "RIFF")
	copy(header[8:12], "WEBP")
	copy(header[12:16], kind)
	binary.LittleEndian.PutUint32(header[4:8], uint32(12+size+size%2))
	binary.LittleEndian.PutUint32(header[16:20], uint32(size))
	frame := func() io.Reader {
		return previewReader{ctx: ctx, Reader: io.MultiReader(bytes.NewReader(header[:]), io.NewSectionReader(f, offset, size), bytes.NewReader(make([]byte, size%2)))}
	}
	config, err := webp.DecodeConfig(frame())
	if err != nil {
		return err
	}
	if !validDimensions(config) {
		return errors.New("WebP frame exceeds preview pixel budget")
	}
	_, err = webp.Decode(frame())
	return err
}

func convertVideo(ctx context.Context, sourcePath, outputPath string, source os.FileInfo, maxBytes int64) (PreviewFile, error) {
	if outputPath == "" {
		return PreviewFile{}, errors.New("video preview requires an output path")
	}
	input, err := filepath.Abs(sourcePath)
	if err != nil {
		return PreviewFile{}, err
	}
	output, err := filepath.Abs(outputPath)
	if err != nil {
		return PreviewFile{}, err
	}
	if existing, err := os.Stat(output); err == nil && os.SameFile(source, existing) {
		return PreviewFile{}, errors.New("video preview output would replace the source")
	}

	f, err := os.CreateTemp(filepath.Dir(output), ".preview-*.mp4")
	if err != nil {
		return PreviewFile{}, fmt.Errorf("create preview staging file: %w", err)
	}
	staged := f.Name()
	defer os.Remove(staged)
	if err := f.Close(); err != nil {
		return PreviewFile{}, err
	}

	// FFmpeg can finish successfully after reaching -fs. Set its cutoff one
	// byte over budget, so that reaching it always fails the final size check.
	// The flat MP4 muxer appends packet data and faststart adds the index.
	cutoff := maxBytes
	if cutoff < math.MaxInt64 {
		cutoff++
	}
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-nostdin", "-loglevel", "error", "-y",
		"-xerror", "-abort_on", "empty_output+empty_output_stream",
		"-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0",
		"-err_detect", "explode", "-i", input,
		"-map", "0:V:0", "-map", "0:a:0?", "-map_metadata", "-1", "-map_chapters", "-1",
		"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-fps_mode", "passthrough",
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-c:a", "aac",
		"-movflags", "+faststart", "-f", "mp4", "-fs", strconv.FormatInt(cutoff, 10), staged,
	)
	log, runErr := cmd.CombinedOutput()
	if err := ctx.Err(); err != nil {
		return PreviewFile{}, err
	}
	info, statErr := os.Stat(staged)
	if statErr == nil && info.Size() > maxBytes {
		return PreviewFile{}, fmt.Errorf("preview exceeds %d byte limit", maxBytes)
	}
	if runErr != nil {
		if detail := strings.TrimSpace(string(log)); detail != "" {
			return PreviewFile{}, fmt.Errorf("convert preview with ffmpeg: %w (%s)", runErr, detail)
		}
		return PreviewFile{}, fmt.Errorf("convert preview with ffmpeg: %w", runErr)
	}
	if statErr != nil {
		return PreviewFile{}, fmt.Errorf("stat converted preview: %w", statErr)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return PreviewFile{}, errors.New("ffmpeg produced no video preview")
	}
	if err := os.Rename(staged, output); err != nil {
		return PreviewFile{}, fmt.Errorf("publish video preview: %w", err)
	}
	return PreviewFile{Path: outputPath, MIME: "video/mp4", Size: info.Size()}, nil
}
