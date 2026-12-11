package media

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testStorageKey    = "storage-test-key"
	testStorageSecret = "storage-test-secret"
	testStorageBucket = "storage-test-previews"
)

func TestNewStorageRejectsInvalidSettings(t *testing.T) {
	for _, endpoint := range []string{"", "seaweedfs:8333", "ftp://seaweedfs", "https:///missing", "http://user@seaweedfs", "http://seaweedfs?a=b", "http://seaweedfs#part"} {
		if _, err := NewStorage(endpoint, testStorageBucket, testStorageKey, testStorageSecret); err == nil {
			t.Errorf("accepted endpoint %q", endpoint)
		}
	}
	for _, args := range [][3]string{{"", testStorageKey, testStorageSecret}, {testStorageBucket, "", testStorageSecret}, {testStorageBucket, testStorageKey, ""}} {
		if _, err := NewStorage("http://seaweedfs:8333", args[0], args[1], args[2]); err == nil {
			t.Error("accepted incomplete bucket or credentials")
		}
	}
}

func TestStorageEnsure(t *testing.T) {
	const (
		privateACL = `<AccessControlPolicy><Owner><ID>owner</ID></Owner><AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser"><ID>owner</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>`
		publicACL  = `<AccessControlPolicy><Owner><ID>owner</ID></Owner><AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="Group"><URI>http://acs.amazonaws.com/groups/global/AllUsers</URI></Grantee><Permission>READ</Permission></Grant></AccessControlList></AccessControlPolicy>`
		lifecycle  = `<LifecycleConfiguration><Rule><ID>existing-expiration</ID><Status>Enabled</Status><Filter><Prefix></Prefix></Filter><Expiration><Days>7</Days></Expiration></Rule></LifecycleConfiguration>`
		rulePart   = `<Expiration><Days>1</Days></Expiration>`
	)
	check := storageStep{method: "HEAD", status: 200}
	missing := storageStep{method: "HEAD", status: 404}
	create := storageStep{method: "PUT", status: 200}
	createRace := storageStep{method: "PUT", status: 409, body: s3TestError("BucketAlreadyOwnedByYou")}
	claimConflict := storageStep{method: "PUT", status: 409, body: s3TestError("BucketAlreadyExists")}
	unsigned := storageStep{method: "HEAD", unsigned: true, status: 403}
	acl := storageStep{method: "GET", query: "acl", status: 200, body: privateACL}
	policy := storageStep{method: "GET", query: "policy", status: 404, body: s3TestError("NoSuchBucketPolicy")}
	versioning := storageStep{method: "GET", query: "versioning", status: 200, body: `<VersioningConfiguration/>`}
	readRules := storageStep{method: "GET", query: "lifecycle", status: 200, body: lifecycle}
	noRules := storageStep{method: "GET", query: "lifecycle", status: 404, body: s3TestError("NoSuchLifecycleConfiguration")}
	writeRules := storageStep{method: "PUT", query: "lifecycle", status: 200, requestBody: rulePart}
	installedRules := storageStep{method: "GET", query: "lifecycle", status: 200, body: strings.Replace(lifecycle, "<Days>7</Days>", "<Days>1</Days>", 1)}
	for _, tc := range []struct {
		name  string
		steps []storageStep
		want  string
	}{
		{"create private bucket", []storageStep{missing, create, unsigned, acl, policy, versioning, noRules, writeRules, installedRules}, ""},
		{"concurrent create", []storageStep{missing, createRace, unsigned, acl, policy, versioning, noRules, writeRules, installedRules}, ""},
		{"name taken", []storageStep{missing, claimConflict}, "BucketAlreadyExists"},
		{"existing lifecycle preserved", []storageStep{check, unsigned, acl, policy, versioning, readRules}, ""},
		{"recover uninitialized lifecycle", []storageStep{check, unsigned, acl, policy, versioning, noRules, writeRules, installedRules}, ""},
		{"missing readback", []storageStep{check, unsigned, acl, policy, versioning, noRules, writeRules, noRules}, "NoSuchLifecycleConfiguration"},
		{"head denied", []storageStep{{method: "HEAD", status: 403}}, "check preview bucket"},
		{"anonymous access", []storageStep{check, {method: "HEAD", unsigned: true, status: 200}}, "anonymous access"},
		{"public ACL", []storageStep{check, unsigned, {method: "GET", query: "acl", status: 200, body: publicACL}}, "ACL grants access"},
		{"attached policy", []storageStep{check, unsigned, acl, {method: "GET", query: "policy", status: 200, body: `{}`}}, "attached bucket policy"},
		{"suspended versioning", []storageStep{check, unsigned, acl, policy, {method: "GET", query: "versioning", status: 200, body: `<VersioningConfiguration><Status>Suspended</Status></VersioningConfiguration>`}}, "retain deleted previews"},
		{"unsupported lifecycle API", []storageStep{check, unsigned, acl, policy, versioning, {method: "GET", query: "lifecycle", status: 501, body: s3TestError("NotImplemented")}}, "NotImplemented"},
		{"unrelated lifecycle preserved", []storageStep{check, unsigned, acl, policy, versioning, {method: "GET", query: "lifecycle", status: 200, body: strings.Replace(lifecycle, "<Prefix></Prefix>", "<Prefix>other/</Prefix>", 1)}}, "no enabled bucket-wide expiration"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := mockStorage(t, tc.steps...)
			err := storage.Ensure(t.Context())
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("Ensure() = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestStorageObjects(t *testing.T) {
	const key = "attempt/preview +?.mp4"
	storage := mockStorage(t,
		storageStep{method: "PUT", key: key, status: 200, requestBody: "video"},
		storageStep{method: "GET", key: key, status: 200, body: "video"},
		storageStep{method: "GET", key: key, byteRange: "bytes=1-3", status: 206, body: "ide", contentRange: "bytes 1-3/5"},
		storageStep{method: "GET", key: key, byteRange: "bytes=-2", status: 206, body: "eo", contentRange: "bytes 3-4/5"},
		storageStep{method: "GET", key: key, byteRange: "bytes=7-", status: 416, body: s3TestError("InvalidRange")},
		storageStep{method: "DELETE", key: key, status: 204},
		storageStep{method: "DELETE", key: key, status: 404, body: s3TestError("NoSuchKey")},
		storageStep{method: "DELETE", key: key, status: 403, body: s3TestError("AccessDenied")},
		storageStep{method: "GET", key: key, status: 404, body: s3TestError("NoSuchKey")},
	)
	ctx := t.Context()
	data := strings.NewReader("skipvideo")
	if _, err := data.Seek(4, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := storage.Put(ctx, key, "video/mp4", data, 5); err != nil {
		t.Fatal(err)
	}
	checkStorageObject(t, ctx, storage, key, "", "video", "")
	checkStorageObject(t, ctx, storage, key, "bytes=1-3", "ide", "bytes 1-3/5")
	checkStorageObject(t, ctx, storage, key, "bytes=-2", "eo", "bytes 3-4/5")
	if _, err := storage.Open(ctx, key, "bytes=7-"); !storageHTTPStatus(err, 416) {
		t.Fatalf("Open() error = %v, want 416", err)
	}
	for range 2 {
		if err := storage.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.Delete(ctx, key); !storageErrorCode(err, "AccessDenied") {
		t.Fatalf("Delete() error = %v, want AccessDenied", err)
	}
	if _, err := storage.Open(ctx, key, ""); !storageErrorCode(err, "NoSuchKey") {
		t.Fatalf("Open() error = %v, want NoSuchKey", err)
	}
}

// Run against a disposable SeaweedFS gateway using testStorageKey and
// testStorageSecret. To exercise a precreated bucket, set S3_BUCKET on the gateway
// to storage-test-precreated.
func TestStorageSeaweedFS(t *testing.T) {
	endpoint := os.Getenv("TEST_SEAWEEDFS_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_SEAWEEDFS_ENDPOINT is unset")
	}
	for _, bucket := range []string{testStorageBucket, "storage-test-precreated"} {
		t.Run(bucket, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			storage, err := NewStorage(endpoint, bucket, testStorageKey, testStorageSecret)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := storage.Ensure(ctx); err != nil {
					t.Fatal(err)
				}
			}
			const key = "attempt/test +?.mp4"
			if err := storage.Put(ctx, key, "video/mp4", strings.NewReader("video"), 5); err != nil {
				t.Fatal(err)
			}
			checkStorageObject(t, ctx, storage, key, "", "video", "")
			checkStorageObject(t, ctx, storage, key, "bytes=1-3", "ide", "bytes 1-3/5")
			for range 2 {
				if err := storage.Delete(ctx, key); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := storage.Open(ctx, key, ""); !storageErrorCode(err, "NoSuchKey") {
				t.Fatalf("Open() error = %v, want NoSuchKey", err)
			}
		})
	}
}

func checkStorageObject(t *testing.T, ctx context.Context, storage *Storage, key, byteRange, wantBody, wantRange string) {
	t.Helper()
	obj, err := storage.Open(ctx, key, byteRange)
	if err != nil {
		t.Fatal(err)
	}
	defer obj.Body.Close()
	if obj.ContentType != "video/mp4" || obj.ContentLength != int64(len(wantBody)) || obj.ContentRange != wantRange {
		t.Errorf("Open(%q) metadata = %q, %d, %q; want video/mp4, %d, %q", byteRange, obj.ContentType, obj.ContentLength, obj.ContentRange, len(wantBody), wantRange)
	}
	body, err := io.ReadAll(obj.Body)
	if err != nil || string(body) != wantBody {
		t.Errorf("Open(%q) body = %q, %v; want %q", byteRange, body, err, wantBody)
	}
}

type storageStep struct {
	method, query, key, byteRange   string
	unsigned                        bool
	status                          int
	body, contentRange, requestBody string
}

func mockStorage(t *testing.T, steps ...storageStep) *Storage {
	t.Helper()
	pending := make(chan storageStep, len(steps))
	for _, step := range steps {
		pending <- step
	}
	close(pending)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step, ok := <-pending
		if !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(400)
			return
		}
		wantPath := "/" + testStorageBucket
		if step.key != "" {
			wantPath += "/" + step.key
		}
		query := r.URL.Query()
		query.Del("x-id")
		if r.Method != step.method || r.URL.Path != wantPath || step.query == "" && len(query) != 0 || step.query != "" && (!query.Has(step.query) || len(query) != 1) {
			t.Errorf("request = %s %s, want %s %s with query %q", r.Method, r.URL, step.method, wantPath, step.query)
		}
		auth := r.Header.Get("Authorization")
		if step.unsigned && auth != "" || !step.unsigned && !strings.Contains(auth, "Credential="+testStorageKey+"/") {
			t.Error("request signature does not match the expected credentials")
		}
		if r.Header.Get("X-Amz-Acl") != "" || r.Header.Get("X-Amz-Sdk-Checksum-Algorithm") != "" && step.key != "" {
			t.Error("request unexpectedly sets an ACL or optional object checksum")
		}
		if got := r.Header.Get("Range"); got != step.byteRange {
			t.Errorf("Range = %q, want %q", got, step.byteRange)
		}
		if step.requestBody != "" {
			body, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(body), step.requestBody) {
				t.Errorf("request body = %q, %v; want %q", body, err, step.requestBody)
			}
			if step.key != "" && (r.ContentLength != int64(len(step.requestBody)) || r.Header.Get("Content-Type") != "video/mp4" || r.Header.Get("Content-Encoding") != "") {
				t.Errorf("upload headers = %v, ContentLength = %d", r.Header, r.ContentLength)
			}
		}
		w.Header().Set("Content-Type", "application/xml")
		if step.key != "" && step.method == "GET" && step.status < 300 {
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", fmt.Sprint(len(step.body)))
			if step.contentRange != "" {
				w.Header().Set("Content-Range", step.contentRange)
			}
		}
		w.WriteHeader(step.status)
		if step.body != "" {
			_, _ = io.WriteString(w, step.body)
		}
	}))
	t.Cleanup(func() {
		server.Close()
		if len(pending) > 0 {
			t.Errorf("%d expected S3 requests were not made", len(pending))
		}
	})
	storage, err := NewStorage(server.URL, testStorageBucket, testStorageKey, testStorageSecret)
	if err != nil {
		t.Fatal(err)
	}
	return storage
}

func s3TestError(code string) string {
	return "<Error><Code>" + code + "</Code></Error>"
}
