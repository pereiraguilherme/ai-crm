package media

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	driveAPI   = "https://www.googleapis.com/drive/v3"
	driveScope = "https://www.googleapis.com/auth/drive.readonly"
)

// Error gives preview workers a stable code and retry decision safe to report.
type Error struct {
	Code      string
	Retryable bool
}

func (e *Error) Error() string { return e.Code }

type Drive struct {
	client  *http.Client
	baseURL string
}

// DriveFile is a snapshot of the source metadata. Size is -1 when Drive omits it.
type DriveFile struct {
	ID             string
	DriveID        string
	Version        string
	MIME           string
	Size           int64
	SHA256Checksum string
	MD5Checksum    string
}

// NewDrive loads read-only service account ADC. Use a context that lives as long
// as the worker because the token source uses it when refreshing credentials.
func NewDrive(ctx context.Context) (*Drive, error) {
	credentials, err := google.FindDefaultCredentials(ctx, driveScope)
	if err != nil {
		return nil, &Error{Code: "drive_auth"}
	}
	if len(credentials.JSON) > 0 {
		var config struct {
			Type             string `json:"type"`
			ImpersonationURL string `json:"service_account_impersonation_url"`
		}
		if err := json.Unmarshal(credentials.JSON, &config); err != nil {
			return nil, &Error{Code: "drive_auth"}
		}
		switch config.Type {
		case "service_account", "impersonated_service_account":
		case "external_account":
			if config.ImpersonationURL == "" {
				return nil, &Error{Code: "drive_auth"}
			}
		default:
			return nil, &Error{Code: "drive_auth"}
		}
	}
	client := oauth2.NewClient(ctx, credentials.TokenSource)
	// The OAuth transport attaches a token to every request it makes.
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return NewDriveWithClient(client, driveAPI), nil
}

// NewDriveWithClient uses the supplied HTTP client and Drive API base URL.
func NewDriveWithClient(client *http.Client, baseURL string) *Drive {
	return &Drive{client: client, baseURL: strings.TrimRight(baseURL, "/")}
}

// Inspect verifies the file's identity, shared drive membership and version.
func (d *Drive) Inspect(ctx context.Context, sharedDriveID, fileID, version string) (DriveFile, error) {
	if strings.TrimSpace(sharedDriveID) == "" || strings.TrimSpace(fileID) == "" ||
		fileID == "." || fileID == ".." || strings.TrimSpace(version) == "" {
		return DriveFile{}, &Error{Code: "drive_invalid_reference"}
	}
	resp, err := d.get(ctx, fileID, url.Values{
		"fields": {"id,driveId,version,mimeType,size,sha256Checksum,md5Checksum,trashed"},
	})
	if err != nil {
		return DriveFile{}, err
	}
	defer resp.Body.Close()

	const maxMetadataSize = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataSize+1))
	if err != nil {
		return DriveFile{}, &Error{Code: "drive_unavailable", Retryable: true}
	}
	var metadata struct {
		ID             string `json:"id"`
		DriveID        string `json:"driveId"`
		Version        string `json:"version"`
		MIME           string `json:"mimeType"`
		Size           *int64 `json:"size,string"`
		SHA256Checksum string `json:"sha256Checksum"`
		MD5Checksum    string `json:"md5Checksum"`
		Trashed        bool   `json:"trashed"`
	}
	if len(body) > maxMetadataSize || json.Unmarshal(body, &metadata) != nil ||
		metadata.ID == "" || metadata.Version == "" || metadata.MIME == "" {
		return DriveFile{}, &Error{Code: "drive_invalid_metadata"}
	}
	if metadata.DriveID != sharedDriveID {
		return DriveFile{}, &Error{Code: "drive_wrong_drive"}
	}
	if metadata.Trashed {
		return DriveFile{}, &Error{Code: "drive_file_unavailable"}
	}
	if metadata.ID != fileID || metadata.Version != version {
		return DriveFile{}, &Error{Code: "drive_source_changed"}
	}
	size := int64(-1)
	if metadata.Size != nil {
		size = *metadata.Size
		if size < 0 {
			return DriveFile{}, &Error{Code: "drive_invalid_metadata"}
		}
	}
	return DriveFile{
		ID:             metadata.ID,
		DriveID:        metadata.DriveID,
		Version:        metadata.Version,
		MIME:           metadata.MIME,
		Size:           size,
		SHA256Checksum: strings.ToLower(metadata.SHA256Checksum),
		MD5Checksum:    strings.ToLower(metadata.MD5Checksum),
	}, nil
}

// Download verifies the inspected snapshot and streams up to limit bytes to dst.
// It returns the number of bytes written. Callers must discard dst on any error.
// The preview pipeline checks the allowed media formats.
func (d *Drive) Download(ctx context.Context, expected DriveFile, dst io.Writer, limit int64) (int64, error) {
	if limit < 0 || expected.Size > limit {
		return 0, &Error{Code: "drive_size_limit"}
	}
	expected.SHA256Checksum = strings.ToLower(expected.SHA256Checksum)
	expected.MD5Checksum = strings.ToLower(expected.MD5Checksum)
	if err := d.checkSnapshot(ctx, expected); err != nil {
		return 0, err
	}

	var digest hash.Hash
	checksum := expected.SHA256Checksum
	switch {
	case checksum != "":
		digest = sha256.New()
	case expected.MD5Checksum != "":
		checksum = expected.MD5Checksum
		digest = md5.New()
	default:
		return 0, &Error{Code: "drive_missing_checksum"}
	}
	if decoded, err := hex.DecodeString(checksum); err != nil || len(decoded) != digest.Size() {
		return 0, &Error{Code: "drive_invalid_metadata"}
	}

	n, err := d.copyMedia(ctx, expected, io.MultiWriter(driveDestination{dst}, digest), limit)
	if err != nil {
		return n, err
	}
	if err := d.checkSnapshot(ctx, expected); err != nil {
		return n, err
	}
	if hex.EncodeToString(digest.Sum(nil)) != checksum {
		return n, &Error{Code: "drive_checksum_mismatch"}
	}
	return n, nil
}

func (d *Drive) checkSnapshot(ctx context.Context, expected DriveFile) error {
	current, err := d.Inspect(ctx, expected.DriveID, expected.ID, expected.Version)
	if err != nil {
		return err
	}
	if current != expected {
		return &Error{Code: "drive_source_changed"}
	}
	return nil
}

func (d *Drive) copyMedia(ctx context.Context, expected DriveFile, dst io.Writer, limit int64) (int64, error) {
	resp, err := d.get(ctx, expected.ID, url.Values{"alt": {"media"}})
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	maximum := limit
	if expected.Size >= 0 {
		maximum = min(maximum, expected.Size)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, maximum))
	if err != nil {
		if errors.Is(err, errDriveDestination) {
			return n, &Error{Code: "drive_destination", Retryable: true}
		}
		return n, &Error{Code: "drive_unavailable", Retryable: true}
	}
	if n == maximum {
		// Probe for overflow without writing the extra byte or adding to limit.
		_, err = io.CopyN(io.Discard, resp.Body, 1)
		switch err {
		case nil:
			if n == limit {
				return n, &Error{Code: "drive_size_limit"}
			}
			return n, &Error{Code: "drive_source_changed"}
		case io.EOF:
		default:
			return n, &Error{Code: "drive_unavailable", Retryable: true}
		}
	}
	if expected.Size >= 0 && n != expected.Size {
		return n, &Error{Code: "drive_source_changed"}
	}
	return n, nil
}

var errDriveDestination = errors.New("drive destination write failed")

type driveDestination struct{ io.Writer }

func (dst driveDestination) Write(p []byte) (int, error) {
	n, err := dst.Writer.Write(p)
	if err != nil || n != len(p) {
		return n, errDriveDestination
	}
	return n, nil
}

func (d *Drive) get(ctx context.Context, fileID string, query url.Values) (*http.Response, error) {
	query.Set("supportsAllDrives", "true")
	endpoint := d.baseURL + "/files/" + url.PathEscape(fileID) + "?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &Error{Code: "drive_request_failed"}
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := d.client.Do(req)
	if err != nil {
		var tokenError *oauth2.RetrieveError
		if errors.As(err, &tokenError) && tokenError.Response != nil {
			if driveResponseError(tokenError.Response.StatusCode, nil).Retryable {
				return nil, &Error{Code: "drive_unavailable", Retryable: true}
			}
			return nil, &Error{Code: "drive_auth"}
		}
		return nil, &Error{Code: "drive_unavailable", Retryable: true}
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, driveResponseError(resp.StatusCode, resp.Body)
	}
	return resp, nil
}

func driveResponseError(status int, body io.Reader) *Error {
	switch {
	case status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500:
		return &Error{Code: "drive_unavailable", Retryable: true}
	case status == http.StatusForbidden && body != nil:
		var response struct {
			Error struct {
				Errors []struct {
					Reason string `json:"reason"`
				} `json:"errors"`
			} `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(body, 16<<10)).Decode(&response) == nil {
			for _, item := range response.Error.Errors {
				if item.Reason == "rateLimitExceeded" || item.Reason == "userRateLimitExceeded" {
					return &Error{Code: "drive_unavailable", Retryable: true}
				}
			}
		}
		return &Error{Code: "drive_access_denied"}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &Error{Code: "drive_access_denied"}
	case status == http.StatusNotFound || status == http.StatusGone:
		return &Error{Code: "drive_file_unavailable"}
	default:
		return &Error{Code: "drive_request_failed"}
	}
}
