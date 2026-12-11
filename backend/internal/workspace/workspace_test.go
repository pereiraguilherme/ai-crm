package workspace

import (
	"context"
	"encoding/json"
	"errors"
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

func TestWorkspaceJourneys(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("set MONGO_TEST_URI to run with a test replica set")
	}
	conn, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := conn.Database("workspace_test_" + id())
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
	managerActor := identity.Membership{UserID: "manager", AgencyID: "agency", Role: "manager", Active: true}
	contributor := identity.Membership{UserID: "worker", AgencyID: "agency", Role: "contributor", Active: true}
	other := identity.Membership{UserID: "other", AgencyID: "other-agency", Role: "manager", Active: true}
	actors := map[string]identity.Membership{"manager": managerActor, "worker": contributor, "other": other}
	for _, a := range actors {
		if _, err := db.Collection("staff").InsertOne(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	routes := http.NewServeMux()
	store := &identity.Store{Client: conn, Database: db}
	worker, access := releasePreviewFixture(t, store)
	Register(func(pattern string, operation func(http.ResponseWriter, *http.Request, actor)) {
		routes.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			operation(w, r.WithContext(ctx), actors[r.Header.Get("Test-Actor")])
		})
	}, store, worker.driveBindings, access)
	RegisterCustomerReviews(routes, store, access)
	request := func(method, path, user, key, payload string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "/api/staff"+path, strings.NewReader(payload))
		req.Header.Set("Test-Actor", user)
		req.Header.Set("Idempotency-Key", key)
		res := httptest.NewRecorder()
		routes.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s as %s: got %d, want %d: %s", method, path, user, res.Code, want, res.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	c := request("POST", "/clients", "manager", "client", `{"name":"Brand","details":"Internal notes"}`, 201)
	clientID := c["id"].(string)
	clientPath := "/clients/" + clientID
	request("GET", clientPath, "other", "", "", 404)
	r1 := request("POST", clientPath+"/brief/revisions", "manager", "brief-1", `{"version":0,"body":"First brief"}`, 201)
	revisionID := r1["currentRevision"].(map[string]any)["id"].(string)
	taskInput := `{"kind":"customer","title":"Draft post","clientId":"` + clientID + `","assigneeId":"worker","instructions":"First assignment","briefRevisionId":"` + revisionID + `","dueAt":"2027-01-08T18:00:00Z"}`
	t1 := request("POST", "/tasks", "manager", "task-1", taskInput, 201)
	taskID := t1["id"].(string)
	taskPath := "/tasks/" + taskID
	replay := request("POST", "/tasks", "manager", "task-1", taskInput, 201)
	if taskID != replay["id"] {
		t.Fatal("idempotent task creation returned a different ID")
	}
	request("POST", "/tasks", "manager", "task-1", `{"title":"different"}`, 409)
	request("POST", "/tasks", "other", "outside", taskInput, 400)
	request("GET", taskPath, "other", "", "", 404)
	request("GET", clientPath, "worker", "", "", 403)
	request("GET", clientPath+"/brief", "worker", "", "", 403)
	found := request("GET", taskPath, "worker", "", "", 200)
	if found["dueAt"] != "2027-01-08T18:00:00Z" || found["client"].(map[string]any)["name"] != "Brand" {
		t.Fatalf("assigned task context missing: %#v", found)
	}
	request("PATCH", taskPath, "worker", "protected", `{"version":1,"dueAt":null}`, 403)
	request("PATCH", taskPath, "worker", "bad-link", `{"version":1,"contentIds":["ignored"]}`, 403)
	request("PATCH", clientPath+"/visual-identity", "worker", "brand", `{"version":1,"visualIdentity":"Brand blue"}`, 200)
	request("POST", clientPath+"/brief/revisions", "manager", "brief-2", `{"version":1,"body":"Second brief"}`, 201)
	retained := request("GET", taskPath, "worker", "", "", 200)
	if retained["instructions"] != "First assignment" || retained["briefRevisionId"] != revisionID ||
		request("GET", clientPath+"/brief/revisions/"+revisionID, "manager", "", "", 200)["body"] != "First brief" {
		t.Fatal("new brief changed existing revision or task instructions")
	}
	request("PATCH", taskPath, "worker", "status", `{"version":1,"status":"in_progress"}`, 200)
	request("PATCH", taskPath, "manager", "stale", `{"version":1,"assigneeId":"manager"}`, 409)
	request("POST", taskPath+"/comments", "worker", "comment", `{"body":"Ready to work"}`, 201)
	checkAssignmentWriteConflict(t, ctx, &identity.Store{Client: conn, Database: db}, contributor, taskID)
	request("PATCH", taskPath, "manager", "reassign", `{"version":2,"assigneeId":"manager"}`, 200)
	actors["manager"] = identity.Membership{UserID: "manager", AgencyID: "agency", Role: "contributor", Active: true}
	request("PATCH", taskPath, "manager", "reassign", `{"version":2,"assigneeId":"manager"}`, 403)
	actors["manager"] = managerActor
	auditedBrief := request("GET", "/audit?recordType=brief_revision&recordId="+revisionID, "manager", "", "", 200)
	briefAudit := auditedBrief["items"].([]any)
	if len(briefAudit) != 1 || briefAudit[0].(map[string]any)["parentRecordId"] != r1["currentRevision"].(map[string]any)["briefId"] {
		t.Fatalf("brief and revision references missing: %#v", auditedBrief)
	}
	request("GET", taskPath, "worker", "", "", 404)
	request("PATCH", taskPath, "worker", "status", `{"version":1,"status":"in_progress"}`, 404)
	request("GET", taskPath+"/comments", "worker", "", "", 404)
	request("GET", clientPath+"/visual-identity", "worker", "", "", 404)
	if len(request("GET", "/tasks", "worker", "", "", 200)["items"].([]any)) != 0 {
		t.Fatal("previous assignee can still list the task")
	}
	audit := request("GET", "/audit?recordType=task&recordId="+taskID, "manager", "", "", 200)
	if len(audit["items"].([]any)) != 3 {
		t.Fatalf("expected one audit entry per successful task mutation: %#v", audit)
	}
	request("GET", "/audit", "worker", "", "", 403)

	pieceID, versionID, preparationID := testContentJourney(t, request, clientID)
	testReviewedMilestone(t, ctx, worker, access, routes, request, clientID, pieceID, versionID, preparationID)

	if err := db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "audit"}, {Key: "validator", Value: bson.M{
		"recordType": bson.M{"$ne": "client"},
	}}}).Err(); err != nil {
		t.Fatal(err)
	}
	request("POST", "/clients", "manager", "rollback", `{"name":"Rolled back"}`, 503)
	count, err := db.Collection("clients").CountDocuments(ctx, bson.M{"name": "Rolled back"})
	if err != nil || count != 0 {
		t.Fatalf("business write leaked from failed transaction: %d %v", count, err)
	}
	count, err = db.Collection("writes").CountDocuments(ctx, bson.M{"key": "rollback"})
	if err != nil || count != 0 {
		t.Fatalf("idempotency write leaked from failed transaction: %d %v", count, err)
	}
}

func checkAssignmentWriteConflict(t *testing.T, ctx context.Context, store *identity.Store, contributor actor, taskID string) {
	t.Helper()
	session, err := store.StartSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.EndSession(ctx)
	if err := session.StartTransaction(); err != nil {
		t.Fatal(err)
	}
	s := service{store: store}
	err = mongo.WithSession(ctx, session, func(snapshot context.Context) error {
		filter := taskScope(contributor)
		filter["_id"] = taskID
		if err := s.collection("tasks").FindOne(snapshot, filter).Err(); err != nil {
			return err
		}
		_, err := s.collection("tasks").UpdateByID(ctx, taskID, bson.M{"$set": bson.M{"assigneeId": "manager"}})
		if err != nil {
			return err
		}
		guardErr := s.lockAssignment(snapshot, filter)
		var commandErr mongo.CommandError
		if !errors.As(guardErr, &commandErr) || !commandErr.HasErrorLabel("TransientTransactionError") {
			t.Fatalf("stale assignment did not cause a transaction retry: %v", guardErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = session.AbortTransaction(ctx)
	// Restore the fixture before exercising reassignment through the HTTP API.
	if _, err := s.collection("tasks").UpdateByID(ctx, taskID, bson.M{"$set": bson.M{"assigneeId": contributor.UserID}}); err != nil {
		t.Fatal(err)
	}
}

func testContentJourney(t *testing.T, request func(method, path, user, key, payload string, want int) map[string]any, clientID string) (string, string, string) {
	t.Helper()
	input := `{"title":"Social post","clientId":"` + clientID + `","approvalDueAt":"2027-01-10T11:00:00Z","publishingDueAt":"2027-01-10T12:00:00Z"}`
	request("POST", "/content", "worker", "contributor-create", input, 403)
	request("POST", "/content", "manager", "missing-deadlines", `{"title":"Social post","clientId":"`+clientID+`"}`, 400)
	request("POST", "/content", "manager", "reversed-deadlines", strings.Replace(input, "T12:00", "T10:00", 1), 400)
	submillisecond := strings.ReplaceAll(input, "T11:00:00Z", "T11:00:00.0009Z")
	submillisecond = strings.ReplaceAll(submillisecond, "T12:00:00Z", "T11:00:00.0001Z")
	request("POST", "/content", "manager", "reversed-precision", submillisecond, 400)
	piece := request("POST", "/content", "manager", "piece", input, 201)
	contentID := piece["id"].(string)
	piecePath := "/content/" + contentID
	if piece["title"] != "Social post" || piece["stage"] != "draft" {
		t.Fatalf("creative fields missing from created card: %#v", piece)
	}
	request("GET", piecePath, "other", "", "", 404)
	request("GET", piecePath, "worker", "", "", 404)
	request("GET", "/content?limit=0", "worker", "", "", 400)
	otherClient := request("POST", "/clients", "manager", "second-content-client", `{"name":"Other brand"}`, 201)
	otherClientID := otherClient["id"].(string)
	request("POST", "/tasks", "manager", "cross-client-link", `{"kind":"customer","title":"Invalid link","clientId":"`+otherClientID+`","assigneeId":"worker","contentIds":["`+contentID+`"]}`, 400)
	request("POST", "/content", "manager", "private-piece", strings.Replace(input, "T12:00", "T11:00", 1), 201)
	link := request("POST", "/tasks", "manager", "linked-task", `{"kind":"customer","title":"Produce post","clientId":"`+clientID+`","assigneeId":"worker","contentIds":["`+contentID+`"]}`, 201)
	linkPath := "/tasks/" + link["id"].(string)
	request("PATCH", linkPath, "worker", "relink", `{"version":1,"contentIds":[]}`, 403)
	if got := len(request("GET", "/content", "worker", "", "", 200)["items"].([]any)); got != 1 {
		t.Fatalf("expected one authorized content card, got %d", got)
	}
	scopedPage := request("GET", "/content?cursor=ffffffffffffffffffffffff", "worker", "", "", 200)
	items := scopedPage["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != contentID {
		t.Fatalf("cursor bypassed content scope: %#v", scopedPage)
	}
	request("PATCH", piecePath, "worker", "deadline", `{"version":1,"approvalDueAt":"2027-01-10T11:00:00Z"}`, 403)
	request("PATCH", piecePath, "worker", "deadline-capitalized", `{"version":1,"ApprovalDueAt":"2027-01-10T11:00:00Z"}`, 403)
	request("PATCH", piecePath, "manager", "deadline-reverse", `{"version":1,"publishingDueAt":"2027-01-10T10:00:00Z"}`, 400)
	request("PATCH", piecePath, "worker", "draft", `{"version":1,"caption":"First caption","media":[{"driveFileId":"file-a","driveVersion":"20","name":"a.png"}]}`, 200)
	submission := request("POST", piecePath+"/versions", "worker", "submit", `{"version":2}`, 201)
	if submission["content"].(map[string]any)["submittedVersionId"] == "" {
		t.Fatal("submission did not update the content's current version")
	}
	submittedID := submission["submittedVersion"].(map[string]any)["id"].(string)
	prepareBody := `{"versionIds":["` + submittedID + `"]}`
	request("POST", "/preparations", "worker", "prepare-denied", prepareBody, 403)
	request("POST", "/preparations", "manager", "duplicate-piece", `{"versionIds":["`+submittedID+`","`+submittedID+`"]}`, 400)
	prep := request("POST", "/preparations", "manager", "prepare", prepareBody, 201)
	if prep["status"] != "queued" || prep["clientId"] != clientID ||
		request("POST", "/preparations", "manager", "prepare", prepareBody, 201)["id"] != prep["id"] {
		t.Fatalf("unexpected preview preparation: %#v", prep)
	}
	prepPath := "/preparations/" + prep["id"].(string)
	request("GET", prepPath, "worker", "", "", 403)
	request("GET", prepPath, "other", "", "", 404)
	request("GET", prepPath, "manager", "", "", 200)
	request("PATCH", piecePath, "worker", "draft-again", `{"version":3,"caption":"Second caption"}`, 200)
	versions := request("GET", piecePath+"/versions", "worker", "", "", 200)["items"].([]any)
	if len(versions) != 1 {
		t.Fatalf("expected one submitted version: %#v", versions)
	}
	versionCreative := versions[0].(map[string]any)["creative"].(map[string]any)
	if versionCreative["caption"] != "First caption" || versionCreative["media"].([]any)[0].(map[string]any)["driveVersion"] != "20" {
		t.Fatalf("submitted version was not preserved: %#v", versions)
	}
	request("PATCH", piecePath+"/stage", "worker", "move", `{"version":4,"stage":"scheduled"}`, 200)
	request("PATCH", piecePath+"/publication", "worker", "publish-denied", `{"version":5,"publishedAt":"2027-01-10T12:00:00Z"}`, 403)
	recorded := request("PATCH", piecePath+"/publication", "manager", "published", `{"version":5,"publishedAt":"2027-01-10T12:00:00Z"}`, 200)
	if recorded["stage"] != "scheduled" || recorded["publishedAt"] != "2027-01-10T12:00:00Z" {
		t.Fatalf("unexpected publication outcome: %#v", recorded)
	}
	request("PATCH", linkPath, "manager", "unlink", `{"version":1,"contentIds":[]}`, 200)
	contentAudit := request("GET", "/audit?recordType=content&recordId="+contentID, "manager", "", "", 200)
	if len(contentAudit["items"].([]any)) != 5 {
		t.Fatalf("expected a single audited entry for each successful content edit: %#v", contentAudit)
	}
	request("GET", piecePath, "worker", "", "", 404)
	request("PATCH", piecePath+"/stage", "worker", "move", `{"version":4,"stage":"scheduled"}`, 404)
	return contentID, submittedID, prep["id"].(string)
}
