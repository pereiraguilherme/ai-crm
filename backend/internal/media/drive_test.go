package media

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

func requireDriveError(t *testing.T, err error, code string, retryable bool) {
	t.Helper()
	var driveErr *Error
	if !errors.As(err, &driveErr) || driveErr.Code != code || driveErr.Retryable != retryable ||
		err.Error() != code || errors.Unwrap(err) != nil {
		t.Fatalf("error = %v, want safe %s (retryable %t)", err, code, retryable)
	}
}

func TestDriveInspect(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(map[string]any)
		size   int64
		code   string
	}{
		{name: "metadata", size: 500000000},
		{name: "missing size", change: func(m map[string]any) { delete(m, "size") }, size: -1},
		{name: "empty file", change: func(m map[string]any) { m["size"] = "0" }},
		{name: "large size", change: func(m map[string]any) { m["size"] = "9223372036854775807" }, size: math.MaxInt64},
		{name: "size overflow", change: func(m map[string]any) { m["size"] = "9223372036854775808" }, code: "drive_invalid_metadata"},
		{name: "negative size", change: func(m map[string]any) { m["size"] = "-1" }, code: "drive_invalid_metadata"},
		{name: "My Drive", change: func(m map[string]any) { delete(m, "driveId") }, code: "drive_wrong_drive"},
		{name: "another shared drive", change: func(m map[string]any) { m["driveId"] = "another" }, code: "drive_wrong_drive"},
		{name: "wrong ID", change: func(m map[string]any) { m["id"] = "another" }, code: "drive_source_changed"},
		{name: "wrong version", change: func(m map[string]any) { m["version"] = "43" }, code: "drive_source_changed"},
		{name: "trashed", change: func(m map[string]any) { m["trashed"] = true }, code: "drive_file_unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const fileID = "file/with?special#chars"
			metadata := map[string]any{
				"id": fileID, "driveId": "shared", "version": "42", "mimeType": "video/quicktime",
				"size": "500000000", "sha256Checksum": strings.Repeat("AB", 32), "md5Checksum": strings.Repeat("CD", 16),
			}
			if tt.change != nil {
				tt.change(metadata)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/drive/v3/files/file%2Fwith%3Fspecial%23chars" ||
					q.Get("supportsAllDrives") != "true" || q.Get("alt") != "" || r.Header.Get("Cache-Control") != "no-cache" ||
					q.Get("fields") != "id,driveId,version,mimeType,size,sha256Checksum,md5Checksum,trashed" {
					t.Errorf("unexpected metadata request %s %s", r.Method, r.URL)
				}
				_ = json.NewEncoder(w).Encode(metadata)
			}))
			defer server.Close()

			drive := NewDriveWithClient(server.Client(), server.URL+"/drive/v3/")
			got, err := drive.Inspect(t.Context(), "shared", fileID, "42")
			if tt.code != "" {
				requireDriveError(t, err, tt.code, false)
				return
			}
			want := DriveFile{
				ID: fileID, DriveID: "shared", Version: "42", MIME: "video/quicktime", Size: tt.size,
				SHA256Checksum: strings.Repeat("ab", 32), MD5Checksum: strings.Repeat("cd", 16),
			}
			if err != nil || got != want {
				t.Fatalf("Inspect = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestDriveDownload(t *testing.T) {
	const payload = "original"
	const differentPayload = "modified"
	sha := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	md := fmt.Sprintf("%x", md5.Sum([]byte(payload)))
	for _, tt := range []struct {
		name       string
		sha        string
		md5        string
		stream     string
		size       int64
		limit      int64
		changeAt   int
		change     func(map[string]any)
		code       string
		sequence   string
		output     string
		dstFailure bool
	}{
		{name: "SHA256 preferred at exact limit", sha: sha, md5: strings.Repeat("0", 32), size: 8, limit: 8, stream: payload, sequence: "IMI", output: payload},
		{name: "MD5 with missing size", md5: md, size: -1, limit: 8, stream: payload, sequence: "IMI", output: payload},
		{name: "zero limit accepts empty stream", sha: fmt.Sprintf("%x", sha256.Sum256(nil)), size: 0, sequence: "IMI"},
		{name: "largest limit", sha: sha, size: -1, limit: math.MaxInt64, stream: payload, sequence: "IMI", output: payload},
		{name: "known size over limit", sha: sha, size: 8, limit: 7, code: "drive_size_limit"},
		{name: "unknown size over limit", sha: sha, size: -1, limit: 7, stream: payload, code: "drive_size_limit", sequence: "IM", output: "origina"},
		{name: "stream over advertised size", sha: sha, size: 7, limit: 8, stream: payload, code: "drive_source_changed", sequence: "IM", output: "origina"},
		{name: "stream under advertised size", sha: sha, size: 9, limit: 10, stream: payload, code: "drive_source_changed", sequence: "IM", output: payload},
		{name: "missing checksum", size: 8, limit: 8, code: "drive_missing_checksum", sequence: "I"},
		{name: "malformed SHA256", sha: "badhex", md5: md, size: 8, limit: 8, code: "drive_invalid_metadata", sequence: "I"},
		{name: "SHA256 mismatch even with good MD5", sha: strings.Repeat("0", 64), md5: md, size: 8, limit: 8, stream: payload, code: "drive_checksum_mismatch", sequence: "IMI", output: payload},
		{name: "MD5 mismatch", md5: md, size: 8, limit: 8, stream: differentPayload, code: "drive_checksum_mismatch", sequence: "IMI", output: differentPayload},
		{name: "size changed before", sha: sha, size: 8, limit: 8, changeAt: 1, change: func(m map[string]any) { m["size"] = "7" }, code: "drive_source_changed", sequence: "I"},
		{name: "checksum changed before", sha: sha, size: 8, limit: 8, changeAt: 1, change: func(m map[string]any) { delete(m, "sha256Checksum") }, code: "drive_source_changed", sequence: "I"},
		{name: "version changed after", sha: sha, size: 8, limit: 8, stream: payload, changeAt: 3, change: func(m map[string]any) { m["version"] = "43" }, code: "drive_source_changed", sequence: "IMI", output: payload},
		{name: "drive changed after", sha: sha, size: 8, limit: 8, stream: payload, changeAt: 3, change: func(m map[string]any) { m["driveId"] = "another" }, code: "drive_wrong_drive", sequence: "IMI", output: payload},
		{name: "MIME changed after", sha: sha, size: 8, limit: 8, stream: payload, changeAt: 3, change: func(m map[string]any) { m["mimeType"] = "video/quicktime" }, code: "drive_source_changed", sequence: "IMI", output: payload},
		{name: "writer failure", sha: sha, size: 8, limit: 8, stream: payload, dstFailure: true, code: "drive_destination", sequence: "IM", output: "o"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := make(chan byte, 8)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.Method != http.MethodGet || r.URL.Path != "/drive/v3/files/file" || q.Get("supportsAllDrives") != "true" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if q.Get("alt") == "media" {
					calls <- 'M'
					if q.Has("fields") {
						t.Error("media request has a metadata projection")
					}
					w.(http.Flusher).Flush() // Exercise streaming without Content-Length.
					_, _ = io.WriteString(w, tt.stream)
					return
				}
				calls <- 'I'
				metadata := map[string]any{
					"id": "file", "driveId": "shared", "version": "42", "mimeType": "image/png",
					"sha256Checksum": tt.sha, "md5Checksum": tt.md5,
				}
				if tt.size != -1 {
					metadata["size"] = strconv.FormatInt(tt.size, 10)
				}
				if len(calls) == tt.changeAt {
					tt.change(metadata)
				}
				_ = json.NewEncoder(w).Encode(metadata)
			}))
			defer server.Close()

			expected := DriveFile{
				ID: "file", DriveID: "shared", Version: "42", MIME: "image/png", Size: tt.size,
				SHA256Checksum: tt.sha, MD5Checksum: tt.md5,
			}
			var dst bytes.Buffer
			var writer io.Writer = &dst
			if tt.dstFailure {
				writer = failingDriveWriter{&dst}
			}
			drive := NewDriveWithClient(server.Client(), server.URL+"/drive/v3")
			n, err := drive.Download(t.Context(), expected, writer, tt.limit)
			if tt.code != "" {
				requireDriveError(t, err, tt.code, tt.dstFailure)
			} else if err != nil {
				t.Fatal(err)
			}
			if n != int64(len(tt.output)) || dst.String() != tt.output {
				t.Errorf("wrote %d bytes %q, want %q", n, dst.String(), tt.output)
			}
			server.Close()
			close(calls)
			var sequence []byte
			for call := range calls {
				sequence = append(sequence, call)
			}
			if string(sequence) != tt.sequence {
				t.Errorf("request sequence = %q, want %q", sequence, tt.sequence)
			}
		})
	}
}

type failingDriveWriter struct{ *bytes.Buffer }

func (w failingDriveWriter) Write(p []byte) (int, error) {
	n, _ := w.Buffer.Write(p[:1])
	return n, errors.New("private destination error")
}

func TestDriveProviderErrorsAreSafe(t *testing.T) {
	for _, tt := range []struct {
		status    int
		reason    string
		code      string
		retryable bool
	}{
		{200, "", "drive_invalid_metadata", false},
		{401, "", "drive_access_denied", false},
		{403, "insufficientFilePermissions", "drive_access_denied", false},
		{403, "userRateLimitExceeded", "drive_unavailable", true},
		{403, "rateLimitExceeded", "drive_unavailable", true},
		{404, "", "drive_file_unavailable", false},
		{408, "", "drive_unavailable", true},
		{429, "", "drive_unavailable", true},
		{503, "", "drive_unavailable", true},
	} {
		t.Run(fmt.Sprintf("%d/%s", tt.status, tt.reason), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = fmt.Fprintf(w, `{"error":{"message":"private provider response","errors":[{"reason":%q}]}}`, tt.reason)
			}))
			defer server.Close()
			_, err := NewDriveWithClient(server.Client(), server.URL).Inspect(t.Context(), "shared", "file", "42")
			requireDriveError(t, err, tt.code, tt.retryable)
		})
	}
}

func TestNewDriveServiceAccountADC(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	credentials, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "preview-worker@example.invalid",
		"private_key": string(privateKey), "token_uri": "https://token.example.invalid/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "adc.json")
	if err := os.WriteFile(path, credentials, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
	client := &http.Client{Transport: driveRoundTripper(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Host {
		case "token.example.invalid":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			parts := strings.Split(r.Form.Get("assertion"), ".")
			if len(parts) != 3 {
				t.Fatal("OAuth token request lacks a JWT assertion")
			}
			payload, err := base64.RawURLEncoding.DecodeString(parts[1])
			if err != nil {
				t.Fatal(err)
			}
			var claims struct{ Scope string }
			if err := json.Unmarshal(payload, &claims); err != nil {
				t.Fatal(err)
			}
			if claims.Scope != "https://www.googleapis.com/auth/drive.readonly" {
				t.Errorf("unexpected scope %q", claims.Scope)
			}
			body = `{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`
		case "www.googleapis.com":
			if r.URL.Path != "/drive/v3/files/file" || r.Header.Get("Authorization") != "Bearer test-token" {
				t.Error("Drive request lacks the expected path or OAuth token")
			}
			body = `{"id":"file","driveId":"shared","version":"42","mimeType":"image/png"}`
		default:
			t.Fatalf("unexpected host %q", r.URL.Host)
		}
		return &http.Response{
			StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)),
			Header: http.Header{"Content-Type": {"application/json"}},
		}, nil
	})}
	ctx := context.WithValue(t.Context(), oauth2.HTTPClient, client)
	drive, err := NewDrive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drive.Inspect(ctx, "shared", "file", "42"); err != nil {
		t.Fatal(err)
	}

	for _, contents := range []string{
		`{"type":"authorized_user","client_id":"unused","client_secret":"private","refresh_token":"private"}`,
		`{"type":"private invalid credential type"}`,
	} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := NewDrive(ctx)
		requireDriveError(t, err, "drive_auth", false)
	}
}

type driveRoundTripper func(*http.Request) (*http.Response, error)

func (f driveRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
