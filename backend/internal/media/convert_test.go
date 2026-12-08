package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMakePreviewImages(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var jpegData, pngData bytes.Buffer
	if err := jpeg.Encode(&jpegData, pixels, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngData, pixels); err != nil {
		t.Fatal(err)
	}
	webp := func(encoded string) []byte {
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, tc := range []struct {
		name, mime string
		data       []byte
	}{
		{"jpeg", "image/jpeg", jpegData.Bytes()},
		{"png", "image/png", pngData.Bytes()},
		{"lossy WebP", "image/webp", webp("UklGRjwAAABXRUJQVlA4IDAAAADQAQCdASoCAAIAAgA0JaACdLoB+AADsAD+8Oj3/yC5YXXI1/8gP+QH/ID/+PIAAAA=")},
		{"lossless WebP", "image/webp", webp("UklGRhwAAABXRUJQVlA4TA8AAAAvAUAAAAcQ9Y/+ByKi/wEA")},
		{"animated WebP", "image/webp", webp("UklGRsAAAABXRUJQVlA4WAoAAAACAAAAAQAAAQAAQU5JTQYAAAD/////AQBBTk1GSAAAAAAAAAAAAAEAAAEAAPQBAAJWUDggMAAAANABAJ0BKgIAAgACADQloAJ0ugH4AAOwAP7w6Pf/ILlhdcjX/yA/5Af8gP/48gAAAEFOTUZEAAAAAAAAAAAAAQAAAQAA9AEAAFZQOCAsAAAAlAEAnQEqAgACAAAANCWgAnS6AAOYAP75k2//kB//kB//kB//ID/iF3sgMAA=")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "source")
			output := filepath.Join(dir, "preview")
			if err := os.WriteFile(source, tc.data, 0600); err != nil {
				t.Fatal(err)
			}

			ctx := context.Background()
			size := int64(len(tc.data))
			got, err := MakePreview(ctx, source, output, tc.mime, size)
			if want := (PreviewFile{Path: source, MIME: tc.mime, Size: size}); err != nil || got != want {
				t.Fatalf("MakePreview = %+v, %v, want %+v", got, err, want)
			}
			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("image preview should reuse the source, output stat = %v", err)
			}
			if _, err := MakePreview(ctx, source, output, tc.mime, size-1); err == nil {
				t.Fatal("accepted image above the byte limit")
			}
			if tc.mime != "image/png" {
				if _, err := MakePreview(ctx, source, output, "image/png", size); err == nil {
					t.Fatal("accepted a mismatched image MIME type")
				}
			}
			if err := os.Truncate(source, size-1); err != nil {
				t.Fatal(err)
			}
			if _, err := MakePreview(ctx, source, output, tc.mime, size); err == nil {
				t.Fatal("accepted a truncated image")
			}
		})
	}
}

func TestMakePreviewRejectsInvalidRequest(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, []byte("not image data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mime  string
		limit int64
	}{{"image/jpeg", 0}, {"image/gif", 100}, {"image/jpeg", 100}, {"image/webp", 100}} {
		if _, err := MakePreview(context.Background(), source, "", tc.mime, tc.limit); err == nil {
			t.Errorf("accepted %q with limit %d", tc.mime, tc.limit)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := MakePreview(ctx, source, "", "image/jpeg", 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled MakePreview = %v", err)
	}
}

func TestMakePreviewVideo(t *testing.T) {
	requireTool(t, "ffmpeg")
	requireTool(t, "ffprobe")
	for _, tc := range []struct {
		container, mime string
		audio           bool
	}{
		{"mov", "video/quicktime", true},
		{"mp4", "video/mp4", false},
	} {
		t.Run(tc.container, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "source:"+tc.container)
			output := filepath.Join(dir, "preview")
			args := []string{"-f", "lavfi", "-i", "testsrc=size=65x49:rate=12"}
			if tc.audio {
				args = append(args, "-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=48000")
			}
			args = append(args, "-t", "2", "-c:v", "libx264", "-pix_fmt", "yuv444p")
			if tc.audio {
				args = append(args, "-c:a", "pcm_s16le")
			}
			args = append(args, "-movflags", "+faststart", "-f", tc.container, source)
			runTool(t, "ffmpeg", append([]string{"-v", "error"}, args...)...)

			ctx := context.Background()
			got, err := MakePreview(ctx, source, output, tc.mime, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			if want := (PreviewFile{Path: output, MIME: "video/mp4", Size: int64(len(data))}); got != want {
				t.Fatalf("MakePreview = %+v, want %+v", got, want)
			}
			checkFastStart(t, data)
			checkVideoStreams(t, output, tc.audio)

			if _, err := MakePreview(ctx, source, output, tc.mime, got.Size); err != nil {
				t.Fatalf("exact byte limit: %v", err)
			}
			for _, limit := range []int64{got.Size - 1, 1024} {
				if _, err := MakePreview(ctx, source, output, tc.mime, limit); err == nil || !strings.Contains(err.Error(), "byte limit") {
					t.Fatalf("oversize preview with limit %d = %v", limit, err)
				}
			}
			if actual, err := os.ReadFile(output); err != nil || !bytes.Equal(actual, data) {
				t.Fatalf("failed conversion did not preserve the prior preview, read error = %v", err)
			}
			if _, err := MakePreview(ctx, source, source, tc.mime, 1<<20); err == nil {
				t.Fatal("accepted the source as the video output")
			}
			info, err := os.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(source, info.Size()*3/4); err != nil {
				t.Fatal(err)
			}
			if _, err := MakePreview(ctx, source, output, tc.mime, 1<<20); err == nil {
				t.Fatal("converted a truncated video")
			}
			checkNoStagingFiles(t, dir)
		})
	}
}

func TestMakePreviewCancelsFFmpeg(t *testing.T) {
	dir := t.TempDir()
	ffmpeg := filepath.Join(dir, "ffmpeg")
	// The shell leaves a partial staged file and starts a process that stays
	// alive until CommandContext cancels it.
	script := "#!/bin/sh\nfor last do :; done\nprintf partial > \"$last\"\n: > \"$PREVIEW_TEST_STARTED\"\nexec sleep 30\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	source, started := filepath.Join(dir, "source"), filepath.Join(dir, "started")
	if err := os.WriteFile(source, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PREVIEW_TEST_STARTED", started)
	output := filepath.Join(dir, "preview")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := MakePreview(ctx, source, output, "video/mp4", 100)
		done <- err
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			t.Fatalf("FFmpeg exited before cancellation: %v", err)
		case <-ctx.Done():
			t.Fatal("FFmpeg did not start")
		case <-tick.C:
			if _, err := os.Stat(started); err != nil {
				continue
			}
		}
		break
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("MakePreview returned %v after cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("FFmpeg did not exit after cancellation")
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled conversion published output, stat error = %v", err)
	}
	checkNoStagingFiles(t, dir)
}

func requireTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("%s unavailable: %v", name, err)
	}
}

func runTool(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed: %v\n%s", name, err, data)
	}
	return data
}

func checkFastStart(t *testing.T, data []byte) {
	t.Helper()
	r := bytes.NewReader(data)
	seenMoov := false
	for r.Len() >= 8 {
		var header [8]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			t.Fatal(err)
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		if size < 8 || size-8 > int64(r.Len()) {
			t.Fatalf("invalid MP4 atom %q of size %d", header[4:], size)
		}
		switch string(header[4:]) {
		case "moov":
			seenMoov = true
		case "mdat":
			if !seenMoov {
				t.Fatal("MP4 media data precedes its index")
			}
			return
		}
		if _, err := r.Seek(size-8, io.SeekCurrent); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("MP4 has no media data")
}

func checkVideoStreams(t *testing.T, path string, audio bool) {
	t.Helper()
	data := runTool(t, "ffprobe", "-v", "error", "-count_frames", "-show_entries",
		"stream=codec_name,pix_fmt,width,height,nb_read_frames,duration", "-of", "json", path)
	var probe struct {
		Streams []struct {
			Codec    string `json:"codec_name"`
			Pixels   string `json:"pix_fmt"`
			Width    int
			Height   int
			Frames   string `json:"nb_read_frames"`
			Duration string
		}
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatal(err)
	}
	if len(probe.Streams) == 0 {
		t.Fatal("no preview streams")
	}
	video := probe.Streams[0]
	if video.Codec != "h264" || video.Pixels != "yuv420p" || video.Width != 66 || video.Height != 50 || video.Frames != "24" {
		t.Fatalf("unexpected preview video stream: %+v", video)
	}
	if !audio {
		if len(probe.Streams) != 1 {
			t.Fatalf("unexpected streams for silent video: %+v", probe.Streams)
		}
		return
	}
	if len(probe.Streams) != 2 || probe.Streams[1].Codec != "aac" {
		t.Fatalf("expected AAC audio: %+v", probe.Streams)
	}
	duration, err := strconv.ParseFloat(probe.Streams[1].Duration, 64)
	if err != nil || duration < 1.95 || duration > 2.05 {
		t.Fatalf("unexpected audio duration = %s, %v", probe.Streams[1].Duration, err)
	}
}

func checkNoStagingFiles(t *testing.T, dir string) {
	t.Helper()
	if staged, err := filepath.Glob(filepath.Join(dir, ".preview-*")); err != nil || len(staged) != 0 {
		t.Fatalf("left staging files %v, glob error = %v", staged, err)
	}
}

func TestMakePreviewRejectsCorruptPNGBody(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()
	chunk := bytes.Index(data, []byte("IDAT"))
	if chunk < 0 {
		t.Fatal("missing PNG pixel chunk")
	}
	data[chunk+4] ^= 0xff
	file := filepath.Join(t.TempDir(), "image.png")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := MakePreview(t.Context(), file, "", "image/png", int64(len(data))); err == nil {
		t.Fatal("corrupt image payload accepted")
	}
}
