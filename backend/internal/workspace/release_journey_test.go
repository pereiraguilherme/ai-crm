package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/media"
)

func releasePreviewFixture(t *testing.T, store *identity.Store) (previewWorker, *reviewAccess) {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	objects := previewTestStorage{}
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/previews/")
		content, ok := objects[key]
		if !ok || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(content)
	}))
	t.Cleanup(fixture.Close)
	storage, err := media.NewStorage(fixture.URL, "previews", "fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	access := &reviewAccess{origin: "https://review.example.test", key: bytes.Repeat([]byte{9}, 32),
		storage: storage, reviewLimit: 4, totalLimit: 8, perReview: map[string]int{}}
	worker := previewWorker{service: service{store: store, driveBindings: map[string]string{"agency": "drive-a"}},
		drive: previewTestDrive{content: data.Bytes()}, storage: objects}
	return worker, access
}

func testReviewedMilestone(t *testing.T, ctx context.Context, worker previewWorker, access *reviewAccess, routes *http.ServeMux,
	staff func(method, path, user, key, payload string, want int) map[string]any, clientID, pieceID, versionID, preparationID string,
) {
	t.Helper()
	if worked, err := worker.next(ctx); err != nil || !worked {
		t.Fatalf("fixture worker did not finish the queued preparation: %v", err)
	}
	if prep := staff("GET", "/preparations/"+preparationID, "manager", "", "", http.StatusOK); prep["status"] != "ready" {
		t.Fatalf("unexpected preparation: %v", prep)
	}
	activation, _ := json.Marshal(map[string]any{"preparationId": preparationID, "versionIds": []string{versionID}})
	link := staff("POST", "/reviews", "manager", "share-release-journey", string(activation), http.StatusCreated)
	linkID := link["id"].(string)
	signed := staff("GET", "/reviews/"+linkID+"/link", "manager", "", "", http.StatusOK)
	shared, err := url.Parse(signed["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	path := customerPath(linkID)
	var cookie *http.Cookie
	customer := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Origin", access.origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("customer %s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w
	}
	secret, _ := json.Marshal(map[string]string{"secret": shared.Fragment})
	exchange := customer("POST", path+"/session", string(secret), http.StatusNoContent)
	cookies := exchange.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("customer exchange did not issue a review cookie")
	}
	cookie = cookies[0]
	page := customer("GET", path, "", http.StatusOK)
	if !strings.Contains(page.Body.String(), "First caption") || strings.Contains(page.Body.String(), "Second caption") {
		t.Fatalf("opened review did not render the submitted snapshot: %s", page.Body)
	}
	image := customer("GET", path+"/media/"+pieceID+"/0", "", http.StatusOK)
	if _, err := png.Decode(image.Body); err != nil {
		t.Fatalf("could not render private preview: %v", err)
	}
	result := customer("POST", path+"/decisions/"+pieceID, `{"outcome":"approved"}`, http.StatusOK)
	var saved reviewDecision
	if err := json.Unmarshal(result.Body.Bytes(), &saved); err != nil || saved.VersionID != versionID {
		t.Fatalf("approval did not retain the reviewed version: %+v (%v)", saved, err)
	}

	deadline := time.Date(2027, time.January, 10, 11, 0, 0, 0, time.UTC)
	status := "on_time"
	if saved.CreatedAt.After(deadline) {
		status = "late"
	}
	day := saved.CreatedAt.Format(time.DateOnly)
	query := url.Values{"clientId": {clientID},
		"mode": {"completed"}, "timeZone": {"UTC"}, "start": {day}, "end": {day}}
	summary := staff("GET", "/dashboard?"+query.Encode(), "manager", "", "", http.StatusOK)
	if summary["approval"].(map[string]any)[status] != float64(1) {
		t.Fatalf("dashboard approval count did not include the new decision: %+v", summary)
	}
	query.Set("metric", "approval")
	query.Set("status", status)
	query.Set("asOf", summary["asOf"].(string))
	report := staff("GET", "/dashboard/records?"+query.Encode(), "manager", "", "", http.StatusOK)
	items := report["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != pieceID {
		t.Fatalf("dashboard did not report the completed approval: %+v", report)
	}
}
