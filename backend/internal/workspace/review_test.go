package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/media"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestReviewSessionScoping(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("requires a test replica set")
	}
	conn, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := conn.Database("review_session_test_" + id())
	t.Cleanup(func() {
		ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		if err := db.Drop(ctx); err != nil {
			t.Error(err)
		}
		_ = conn.Disconnect(ctx)
	})
	ctx, done := context.WithTimeout(context.Background(), 20*time.Second)
	defer done()
	access := &reviewAccess{origin: "http://localhost:5173", key: bytes.Repeat([]byte{11}, 32), perReview: map[string]int{}}
	routes := http.NewServeMux()
	RegisterCustomerReviews(routes, &identity.Store{Client: conn, Database: db}, access)
	expires := time.Now().Add(time.Minute).UTC().Truncate(time.Millisecond)
	link := review{ID: "review-1", AgencyID: "agency", ExpiresAt: expires, Pieces: []reviewPiece{{
		ContentID: "content", VersionID: "version", Creative: Creative{Title: "Exact submitted title", Media: []mediaSource{{DriveFileID: "private-drive-file"}}},
		Assets: []preparedAsset{{Key: "private-object", MIME: "image/jpeg", Size: 20}},
	}}}
	if _, err := db.Collection("reviews").InsertOne(ctx, link); err != nil {
		t.Fatal(err)
	}

	call := func(method, path, origin string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(body)).WithContext(ctx)
		req.Header.Set("Origin", origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		routes.ServeHTTP(res, req)
		return res
	}
	path := customerPath(link.ID)
	secret, _ := json.Marshal(map[string]string{"secret": access.secret(link.ID)})
	if res := call("POST", path+"/session", "http://other.example", secret, nil); res.Code != 403 {
		t.Fatalf("cross-origin exchange returned %d", res.Code)
	}
	res := call("POST", path+"/session", access.origin, secret, nil)
	if res.Code != 204 || len(res.Result().Cookies()) != 1 {
		t.Fatalf("exchange failed: %s", res.Body)
	}
	cookie := res.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != path || cookie.Expires.After(expires) {
		t.Fatalf("unsafe review cookie: %v", cookie)
	}
	res = call("GET", path, "", nil, cookie)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "Exact submitted title") ||
		strings.Contains(res.Body.String(), "private-object") || strings.Contains(res.Body.String(), "private-drive-file") {
		t.Fatalf("invalid review response: %d %s", res.Code, res.Body)
	}
	var timing struct {
		ExpiresAt  time.Time `json:"expiresAt"`
		ServerTime time.Time `json:"serverTime"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &timing); err != nil || !timing.ExpiresAt.Equal(expires) ||
		timing.ServerTime.IsZero() || !timing.ServerTime.Before(expires) {
		t.Fatalf("invalid review timestamps: %#v (%v)", timing, err)
	}
	if res := call("GET", customerPath("other"), "", nil, cookie); res.Code != 410 {
		t.Fatalf("cross-review session returned %d", res.Code)
	}
	if _, err := db.Collection("reviews").UpdateByID(ctx, link.ID, bson.M{"$set": bson.M{"replacedBy": "replacement"}}); err != nil {
		t.Fatal(err)
	}
	if res := call("GET", path, "", nil, cookie); res.Code != 410 {
		t.Fatalf("replaced link returned %d", res.Code)
	}
}

func TestReviewStreamLimits(t *testing.T) {
	access := &reviewAccess{reviewLimit: 2, totalLimit: 4, perReview: map[string]int{}}
	for range 2 {
		if !access.claimStream("first") || !access.claimStream("second") {
			t.Fatal("stream rejected below limit")
		}
	}
	if access.claimStream("first") || access.claimStream("third") {
		t.Fatal("stream accepted above limit")
	}
	access.releaseStream("first")
	if !access.claimStream("third") {
		t.Fatal("released stream slot was not reusable")
	}
}

func TestCanonicalReviewOrigin(t *testing.T) {
	cases := map[string]string{
		"https://K.example":                   "",
		"https://Review.Example.test:443":     "https://review.example.test",
		"https://xn--bcher-kva.example":       "https://xn--bcher-kva.example",
		"https://bücher.example:443":          "",
		"https://[2001:0db8:0:0:0:0:0:1]:443": "https://[2001:db8::1]",
		"https://[fe80::1%25eth0]":            "",
		"http://LOCALHOST:05173":              "http://localhost:5173",
		"http://127.0.0.1:80":                 "http://127.0.0.1",
		"https://review.example.test:444":     "https://review.example.test:444",
		"https://review.example.test:0":       "",
		"https://review.example.test?":        "",
		"http://review.example.test":          "",
	}
	for value, want := range cases {
		got, err := canonicalReviewOrigin(value)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("canonicalReviewOrigin(%q) = %q, %v; want %q", value, got, err, want)
		}
	}
}

type reviewDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *reviewDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestCustomerMediaRange(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/preview-test/object" || r.Header.Get("Range") != "bytes=1-3" {
			t.Errorf("unexpected object request %s %s", r.URL.Path, r.Header.Get("Range"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", "bytes 1-3/5")
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "3")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("ide"))
	}))
	defer backend.Close()
	storage, err := media.NewStorage(backend.URL, "preview-test", "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	s := service{reviewAccess: &reviewAccess{storage: storage, reviewLimit: 4, totalLimit: 8, perReview: map[string]int{}}}
	link := review{ID: "link", Pieces: []reviewPiece{{ContentID: "piece",
		Assets: []preparedAsset{{Key: "object", MIME: "video/mp4", Size: 5}},
	}}}
	request := httptest.NewRequest("GET", "/api/review/link/media/piece/0", nil)
	request.SetPathValue("contentId", "piece")
	request.SetPathValue("index", "0")
	request.Header.Set("Range", "bytes=1-3")
	output := httptest.NewRecorder()
	timed := &reviewDeadlineRecorder{ResponseRecorder: output}
	s.customerMedia(timed, request, link)
	if output.Code != http.StatusPartialContent || output.Header().Get("Content-Range") != "bytes 1-3/5" || output.Body.String() != "ide" {
		t.Fatalf("wrong range response: %d %v %q", output.Code, output.Header(), output.Body.String())
	}
	if len(timed.deadlines) < 2 || timed.deadlines[0].IsZero() || !timed.deadlines[len(timed.deadlines)-1].IsZero() {
		t.Fatalf("wrong media write deadlines: %v", timed.deadlines)
	}
	request.Header.Set("Range", "bytes=5-")
	output = httptest.NewRecorder()
	s.customerMedia(output, request, link)
	if output.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("invalid range returned %d", output.Code)
	}
}
