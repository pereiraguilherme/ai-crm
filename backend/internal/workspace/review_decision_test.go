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

func TestCustomerDecisionRejectsInvalidInput(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"outcome":"draft"}`, `{"outcome":"approved","feedback":null}`,
		`{"outcome":"changes_requested","feedback":false}`, `{"outcome":"approved","versionId":"elsewhere"}`,
		`{"outcome":"approved"}{}`,
	} {
		t.Run(body, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/review/example/decisions/piece", strings.NewReader(body))
			service{}.customerDecision(w, r, review{})
			if w.Code != http.StatusBadRequest {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCustomerDecisionTransaction(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("set MONGO_TEST_URI to run with a test replica set")
	}
	conn, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := conn.Database("review_decision_test_" + id())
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
	s := service{store: &identity.Store{Client: conn, Database: db}}
	link := review{
		ID: "review", AgencyID: "agency", ClientID: "client", ManagerID: "manager",
		ExpiresAt: time.Now().UTC().Add(time.Minute),
		Pieces: []reviewPiece{
			{ContentID: "first", VersionID: "first-shared"},
			{ContentID: "second", VersionID: "second-shared"},
			{ContentID: "historical", VersionID: "older-shared"},
			{ContentID: "rollback", VersionID: "rollback-shared"},
		},
	}
	if _, err := db.Collection("reviews").InsertOne(ctx, link); err != nil {
		t.Fatal(err)
	}
	previousApproval := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	for _, piece := range link.Pieces {
		approvalVersionID := piece.VersionID
		if piece.ContentID == "historical" {
			approvalVersionID = "newer-shared"
		}
		if _, err := db.Collection("content").InsertOne(ctx, content{
			ID: piece.ContentID, AgencyID: link.AgencyID, ClientID: link.ClientID,
			ReviewID: link.ID, ApprovalVersionID: approvalVersionID, ReviewExpiresAt: &link.ExpiresAt,
			Stage: "scheduled", Version: 3, SubmittedVersionID: "newer-draft", ApprovedAt: &previousApproval,
		}); err != nil {
			t.Fatal(err)
		}
	}
	request := func(contentID, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/review/review/decisions/"+contentID, strings.NewReader(body)).WithContext(ctx)
		r.SetPathValue("contentId", contentID)
		s.customerDecision(w, r, link)
		return w
	}
	checkStatus := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	decodeDecision := func(w *httptest.ResponseRecorder) reviewDecision {
		t.Helper()
		checkStatus(w, http.StatusOK)
		var decision reviewDecision
		if err := json.Unmarshal(w.Body.Bytes(), &decision); err != nil {
			t.Fatal(err)
		}
		return decision
	}
	readContent := func(contentID string) content {
		t.Helper()
		c, err := s.findContent(ctx, actor{AgencyID: link.AgencyID}, contentID)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	checkCount := func(collection string, filter bson.M, want int64) {
		t.Helper()
		if count, err := db.Collection(collection).CountDocuments(ctx, filter); err != nil || count != want {
			t.Fatalf("%s: got %d, want %d: %v", collection, count, want, err)
		}
	}

	const approve = `{"outcome":"approved"}`
	const changes = `{"outcome":"changes_requested","feedback":"Change the headline"}`
	checkStatus(request("outside", approve), http.StatusNotFound)
	approved := request("first", approve)
	decision := decodeDecision(approved)
	if c := readContent("first"); decision.ID == "" || decision.VersionID != "first-shared" || c.Stage != "approved" ||
		c.ApprovedAt == nil || !c.ApprovedAt.Equal(decision.CreatedAt) || c.Version != 4 {
		t.Fatalf("approval didn't update the shared version and stage: %+v %+v", decision, c)
	}
	replay := request("first", `{"outcome":"approved","feedback":""}`)
	checkStatus(replay, http.StatusOK)
	if replay.Body.String() != approved.Body.String() || readContent("first").Version != 4 {
		t.Fatal("approval replay changed the result or content")
	}
	checkStatus(request("first", changes), http.StatusConflict)
	decision = decodeDecision(request("historical", approve))
	if c := readContent("historical"); decision.VersionID != "older-shared" || c.Stage != "approved" ||
		c.ApprovedAt == nil || !c.ApprovedAt.Equal(previousApproval) {
		t.Fatalf("older review changed the newer version's approval time: %+v %+v", decision, c)
	}

	responses := make(chan *httptest.ResponseRecorder, 2)
	go func() { responses <- request("second", changes) }()
	go func() { responses <- request("second", changes) }()
	first, second := <-responses, <-responses
	decision = decodeDecision(first)
	checkStatus(second, http.StatusOK)
	if first.Body.String() != second.Body.String() || decision.ID == "" || decision.VersionID != "second-shared" {
		t.Fatalf("concurrent requests didn't return the same shared-version decision: %s / %s", first.Body, second.Body)
	}
	if c := readContent("second"); c.Stage != "changes_requested" || c.ApprovedAt != nil || c.Version != 4 {
		t.Fatalf("revision request didn't reopen approval: %+v", c)
	}
	checkStatus(request("second", `{"outcome":"changes_requested","feedback":"Different feedback"}`), http.StatusConflict)
	checkCount("tasks", bson.M{"agencyId": link.AgencyID}, 1)
	checkCount("tasks", bson.M{
		"agencyId": link.AgencyID, "clientId": link.ClientID, "assigneeId": link.ManagerID,
		"contentIds": "second", "reviewVersionId": "second-shared", "reviewDecisionId": decision.ID,
		"reviewFeedback": "Change the headline", "instructions": "Change the headline",
	}, 1)
	checkCount("audit", bson.M{"recordType": "review_decision", "actorId": link.ID}, 3)

	if err := db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "audit"}, {Key: "validator", Value: bson.M{
		"parentRecordId": bson.M{"$ne": "rollback"},
	}}}).Err(); err != nil {
		t.Fatal(err)
	}
	checkStatus(request("rollback", changes), http.StatusServiceUnavailable)
	if c := readContent("rollback"); c.Stage != "scheduled" || c.Version != 3 || c.ApprovedAt == nil {
		t.Fatalf("content update survived the failed transaction: %+v", c)
	}
	checkCount("review_decisions", bson.M{"reviewId": link.ID}, 3)
	checkCount("tasks", bson.M{"agencyId": link.AgencyID}, 1)

	reviews := db.Collection("reviews")
	filter := bson.M{"_id": link.ID}
	if _, err := reviews.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"expiresAt": time.Now().Add(-time.Second)}}); err != nil {
		t.Fatal(err)
	}
	checkStatus(request("first", approve), http.StatusGone)
	checkStatus(request("rollback", changes), http.StatusGone)
	if _, err := reviews.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"expiresAt": link.ExpiresAt, "replacedBy": "new-review"}}); err != nil {
		t.Fatal(err)
	}
	checkStatus(request("second", changes), http.StatusGone)
	checkStatus(request("rollback", changes), http.StatusGone)
	checkCount("review_decisions", bson.M{"reviewId": link.ID}, 3)
	checkCount("audit", bson.M{"recordType": "review_decision", "actorId": link.ID}, 3)
}
