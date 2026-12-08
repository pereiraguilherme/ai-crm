package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ai-crm/backend/internal/identity"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestStaffReviewActivation(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("set MONGO_TEST_URI to run with a test replica set")
	}
	conn, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := conn.Database("staff_review_test_" + id())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		if err := db.Drop(cleanup); err != nil {
			t.Error(err)
		}
		_ = conn.Disconnect(cleanup)
	})
	if err := EnsureIndexes(ctx, db); err != nil {
		t.Fatal(err)
	}

	a := actor{AgencyID: "agency", UserID: "manager", Role: "manager"}
	s := service{store: &identity.Store{Client: conn, Database: db},
		reviewAccess: &reviewAccess{origin: "https://example.test", key: make([]byte, 32)}}
	mux := http.NewServeMux()
	register := func(s service, mux *http.ServeMux) {
		s.registerStaffReviews(func(pattern string, handler func(http.ResponseWriter, *http.Request, actor)) {
			mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
				staff := a
				switch r.Header.Get("Test-Actor") {
				case "contributor":
					staff.Role = "contributor"
				case "other":
					staff.AgencyID = "other-agency"
				}
				handler(w, r, staff)
			})
		})
	}
	register(s, mux)
	unconfigured := http.NewServeMux()
	register(service{store: s.store}, unconfigured)
	send := func(mux *http.ServeMux, method, suffix, actorName, key, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/staff/reviews"+suffix, strings.NewReader(body)).WithContext(ctx)
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("Test-Actor", actorName)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int, into any) {
		t.Helper()
		if w.Code != status {
			t.Fatalf("got %d, want %d: %s", w.Code, status, w.Body.String())
		}
		if into != nil {
			if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
				t.Fatal(err)
			}
		}
	}
	insert := func(collection string, record any) {
		t.Helper()
		if _, err := db.Collection(collection).InsertOne(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	find := func(collection, recordID string, into any) {
		t.Helper()
		if err := db.Collection(collection).FindOne(ctx, scoped(a, recordID)).Decode(into); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	prepExpiry := now.Add(5 * time.Minute)
	asset := preparedAsset{Key: "private-preview", MIME: "image/png", Size: 42}
	version := func(contentID, versionID string, submittedAt time.Time) preparedPiece {
		insert("content_versions", contentVersion{ID: versionID, ContentID: contentID, AgencyID: a.AgencyID,
			CreatedAt: submittedAt, Creative: Creative{Title: "Submitted " + versionID}})
		return preparedPiece{ContentID: contentID, VersionID: versionID, Status: "ready", Assets: []preparedAsset{asset}}
	}
	prepare := func(prepID, status string, pieces ...preparedPiece) {
		insert("preparations", preparation{ID: prepID, ClientID: "client", AgencyID: a.AgencyID,
			Status: status, ExpiresAt: &prepExpiry, Pieces: pieces})
	}
	for _, pieceID := range []string{"one", "two", "three"} {
		insert("content", content{ID: pieceID, ClientID: "client", AgencyID: a.AgencyID, Stage: "draft", Version: 1})
	}
	first := version("one", "first", now)
	other := version("two", "other", now)
	older := version("one", "older", now.Add(-time.Minute))
	failed := preparedPiece{ContentID: "three", VersionID: "failed", Status: "failed"}
	prepare("batch", "partial", first, other, failed)
	prepare("older-batch", "ready", older)
	prepare("conflict-batch", "ready", other)
	payload := `{"preparationId":"batch","versionIds":["first","other"]}`
	check(send(mux, "POST", "", "contributor", "denied", payload), 403, nil)
	check(send(mux, "POST", "", "manager", "failed", `{"preparationId":"batch","versionIds":["first","failed"]}`), 400, nil)
	var p preparation
	find("preparations", "batch", &p)
	if p.RetainedUntil != nil {
		t.Fatal("failed activation changed preview retention")
	}

	var initial staffReview
	creation := send(mux, "POST", "", "manager", "share", payload)
	check(creation, 201, &initial)
	if !initial.Active || len(initial.Pieces) != 2 || initial.ExpiresAt.Sub(initial.CreatedAt) != 10*time.Minute {
		t.Fatalf("unexpected creation response: %+v", initial)
	}
	var stored review
	find("reviews", initial.ID, &stored)
	if stored.Pieces[0].Creative.Title != "Submitted first" || stored.Pieces[0].Assets[0] != asset {
		t.Fatalf("review snapshot changed: %+v", stored.Pieces[0])
	}
	find("preparations", "batch", &p)
	if p.RetainedUntil == nil || !p.RetainedUntil.Equal(initial.ExpiresAt) {
		t.Fatalf("unexpected preview retention: %v", p.RetainedUntil)
	}
	var unselected content
	find("content", "three", &unselected)
	if unselected.Stage != "draft" || unselected.ReviewID != "" {
		t.Fatalf("unselected piece changed: %+v", unselected)
	}

	var link map[string]string
	linkPath := "/" + initial.ID + "/link"
	linkResponse := send(mux, "GET", linkPath, "manager", "", "")
	check(linkResponse, 200, &link)
	if link["url"] != s.reviewAccess.url(initial.ID) || linkResponse.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("link response lacks the signed URL or private cache control")
	}
	var saved storedWrite
	if err := db.Collection("writes").FindOne(ctx, bson.M{"agencyId": a.AgencyID, "key": "share"}).Decode(&saved); err != nil {
		t.Fatal(err)
	}
	if body := string(saved.Result); body != strings.TrimSpace(creation.Body.String()) || strings.Contains(body, s.reviewAccess.secret(initial.ID)) || strings.Contains(body, asset.Key) {
		t.Fatal("idempotency result included private link or preview data")
	}
	check(send(mux, "GET", linkPath, "contributor", "", ""), 403, nil)
	check(send(mux, "GET", linkPath, "other", "", ""), 404, nil)

	var conflict struct{ ContentIDs []string }
	check(send(mux, "POST", "", "manager", "overlap", `{"preparationId":"conflict-batch","versionIds":["other"]}`), 409, &conflict)
	p = preparation{}
	find("preparations", "conflict-batch", &p)
	if len(conflict.ContentIDs) != 1 || conflict.ContentIDs[0] != "two" || p.RetainedUntil != nil {
		t.Fatal("conflict response failed to identify the piece or rolled back incompletely")
	}

	if _, err := db.Collection("content").UpdateOne(ctx, scoped(a, "one"), bson.M{"$set": bson.M{"approvedAt": now, "stage": "approved"}}); err != nil {
		t.Fatal(err)
	}
	insert("review_decisions", reviewDecision{ID: "decision", AgencyID: a.AgencyID, ReviewID: initial.ID,
		ContentID: "one", VersionID: "first", Outcome: "approved", CreatedAt: now})
	var same staffReview
	check(send(mux, "POST", "", "manager", "same-version", `{"preparationId":"batch","versionIds":["first"],"replaceReviewId":"`+initial.ID+`"}`), 201, &same)
	var one, two content
	find("content", "one", &one)
	find("content", "two", &two)
	if one.ApprovalVersionID != "first" || one.ApprovedAt == nil || !one.ApprovedAt.Equal(now) || one.Stage != "in_review" || one.ReviewID != same.ID ||
		two.Stage != "in_review" || two.ReviewID != "" || two.ReviewExpiresAt != nil {
		t.Fatalf("unexpected state after replacement: selected %+v, omitted %+v", one, two)
	}
	check(send(mux, "GET", linkPath, "manager", "", ""), 410, nil)

	var replacement staffReview
	check(send(mux, "POST", "", "manager", "older-version", `{"preparationId":"older-batch","versionIds":["older"],"replaceReviewId":"`+same.ID+`"}`), 201, &replacement)
	one = content{}
	find("content", "one", &one)
	var historical reviewDecision
	find("review_decisions", "decision", &historical)
	if one.ApprovalVersionID != "older" || one.ApprovedAt != nil || historical.VersionID != "first" {
		t.Fatal("sharing a different version failed to reset approval while retaining the earlier decision")
	}
	if _, err := db.Collection("preparations").UpdateOne(ctx, scoped(a, "batch"), bson.M{"$set": bson.M{"expiresAt": now}}); err != nil {
		t.Fatal(err)
	}
	check(send(mux, "POST", "", "manager", "expired-preparation", payload), 410, nil)
	var replay staffReview
	check(send(unconfigured, "POST", "", "manager", "share", payload), 201, &replay)
	if replay.ID != initial.ID {
		t.Fatal("retry returned a different review")
	}

	// Both batches are disjoint from the current review and compete for the omitted piece.
	prepare("second-conflict-batch", "ready", other)
	outcomes := make(chan *httptest.ResponseRecorder, 2)
	for _, batch := range []string{"conflict-batch", "second-conflict-batch"} {
		go func() {
			outcomes <- send(mux, "POST", "", "manager", batch, `{"preparationId":"`+batch+`","versionIds":["other"]}`)
		}()
	}
	firstOutcome, secondOutcome := <-outcomes, <-outcomes
	if firstOutcome.Code != 201 {
		firstOutcome, secondOutcome = secondOutcome, firstOutcome
	}
	check(firstOutcome, 201, nil)
	check(secondOutcome, 409, nil)
	check(send(mux, "POST", "", "manager", "rejected-replacement", `{"preparationId":"conflict-batch","versionIds":["other"],"replaceReviewId":"`+replacement.ID+`"}`), 409, nil)
	check(send(mux, "GET", "/"+replacement.ID+"/link", "manager", "", ""), 200, nil)

	var listing page[staffReview]
	check(send(mux, "GET", "?clientId=client", "manager", "", ""), 200, &listing)
	if len(listing.Items) != 4 {
		t.Fatalf("unexpected review list: %+v", listing)
	}
	for _, item := range listing.Items {
		if want := item.ID != same.ID && item.ID != initial.ID; item.Active != want {
			t.Fatalf("review %s active = %v, want %v", item.ID, item.Active, want)
		}
	}
	check(send(mux, "GET", "?clientId=client", "other", "", ""), 200, &listing)
	if len(listing.Items) != 0 {
		t.Fatalf("cross-tenant review list leaked records: %+v", listing)
	}
}
