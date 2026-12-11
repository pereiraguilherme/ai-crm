package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type task struct {
	ReviewVersionID  string     `bson:"reviewVersionId,omitempty" json:"reviewVersionId,omitempty"`
	ReviewDecisionID string     `bson:"reviewDecisionId,omitempty" json:"reviewDecisionId,omitempty"`
	ReviewFeedback   string     `bson:"reviewFeedback,omitempty" json:"reviewFeedback,omitempty"`
	ID               string     `bson:"_id" json:"id"`
	AgencyID         string     `bson:"agencyId" json:"-"`
	Title            string     `bson:"title" json:"title"`
	Instructions     string     `bson:"instructions" json:"instructions"`
	Links            []string   `bson:"links" json:"links"`
	Status           string     `bson:"status" json:"status"`
	Kind             string     `bson:"kind" json:"kind"`
	ClientID         string     `bson:"clientId" json:"clientId,omitempty"`
	AssigneeID       string     `bson:"assigneeId" json:"assigneeId,omitempty"`
	DueAt            *time.Time `bson:"dueAt" json:"dueAt"`
	BriefRevisionID  string     `bson:"briefRevisionId" json:"briefRevisionId,omitempty"`
	ContentIDs       []string   `bson:"contentIds,omitempty" json:"contentIds,omitempty"`
	CompletedAt      *time.Time `bson:"completedAt" json:"completedAt,omitempty"`
	Version          int        `bson:"version" json:"version"`
}

func (t task) identifier() string { return t.ID }

type taskView struct {
	task
	Client *clientSummary `json:"client,omitempty"`
}

type clientSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type taskFields struct {
	Title           *string          `json:"title"`
	Instructions    *string          `json:"instructions"`
	Links           *[]string        `json:"links"`
	Status          *string          `json:"status"`
	Kind            *string          `json:"kind"`
	ClientID        *string          `json:"clientId"`
	AssigneeID      *string          `json:"assigneeId"`
	DueAt           *json.RawMessage `json:"dueAt"`
	BriefRevisionID *string          `json:"briefRevisionId"`
	ContentIDs      *[]string        `json:"contentIds"`
	Version         int              `json:"version"`
}

func (s service) registerTasks(route func(string, func(http.ResponseWriter, *http.Request, actor))) {
	route("GET /api/staff/tasks", s.read(s.tasks))
	route("GET /api/staff/tasks/{taskId}", s.read(s.taskDetails))
	route("POST /api/staff/tasks", s.write(201, manager, s.createTask))
	route("PATCH /api/staff/tasks/{taskId}", s.write(200, s.taskAccess, s.editTask, taskPatchPermission))
	route("GET /api/staff/tasks/{taskId}/comments", s.read(s.comments))
	route("POST /api/staff/tasks/{taskId}/comments", s.write(201, s.taskAccess, s.addComment))
	route("GET /api/staff/audit", s.read(s.audit))
}

func taskScope(a actor) bson.M {
	filter := bson.M{"agencyId": a.AgencyID}
	if a.Role != "manager" {
		filter["assigneeId"] = a.UserID
	}
	return filter
}

func (s service) findTask(ctx context.Context, r *http.Request, a actor) (task, error) {
	var t task
	filter := taskScope(a)
	filter["_id"] = r.PathValue("taskId")
	err := s.collection("tasks").FindOne(ctx, filter).Decode(&t)
	return t, err
}

func (s service) taskAccess(ctx context.Context, r *http.Request, a actor) error {
	_, err := s.findTask(ctx, r, a)
	return err
}

func (s service) tasks(ctx context.Context, r *http.Request, a actor) (any, error) {
	filter := taskScope(a)
	for _, field := range []string{"clientId", "status"} {
		if value := r.URL.Query().Get(field); value != "" {
			filter[field] = value
		}
	}
	result, err := list[task](ctx, r, s.collection("tasks"), filter)
	if err != nil {
		return nil, err
	}
	items := make([]taskView, 0, len(result.Items))
	summaries := map[string]*clientSummary{}
	for _, t := range result.Items {
		if t.ClientID != "" && summaries[t.ClientID] == nil {
			c, err := s.findClient(ctx, a, t.ClientID)
			if err != nil {
				return nil, err
			}
			summaries[t.ClientID] = &clientSummary{c.ID, c.Name}
		}
		items = append(items, taskView{t, summaries[t.ClientID]})
	}
	return bson.M{"items": items, "nextCursor": result.NextCursor}, nil
}

func (s service) taskDetails(ctx context.Context, r *http.Request, a actor) (any, error) {
	t, err := s.findTask(ctx, r, a)
	if err != nil {
		return nil, err
	}
	return s.taskView(ctx, a, t)
}

func (s service) taskView(ctx context.Context, a actor, t task) (taskView, error) {
	v := taskView{task: t}
	if t.ClientID == "" {
		return v, nil
	}
	c, err := s.findClient(ctx, a, t.ClientID)
	v.Client = &clientSummary{c.ID, c.Name}
	return v, err
}

func (s service) createTask(ctx context.Context, _ *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	if fields["version"] != nil {
		return mutation{}, badInput
	}
	t := task{ID: id(), AgencyID: a.AgencyID, Status: "backlog", Links: []string{}, Version: 1}
	if err := applyTask(&t, fields); err != nil {
		return mutation{}, err
	}
	if err := s.validateTask(ctx, a, t); err != nil {
		return mutation{}, err
	}
	view, err := s.taskView(ctx, a, t)
	if err != nil {
		return mutation{}, err
	}
	_, err = s.collection("tasks").InsertOne(ctx, t)
	return mutation{view, "task", t.ID, taskChanges(task{Links: []string{}}, t), ""}, err
}

func taskPatchPermission(a actor, fields map[string]json.RawMessage) error {
	if a.Role == "manager" {
		return nil
	}
	for _, field := range keys(fields) {
		switch field {
		case "title", "instructions", "links", "status":
		case "kind", "clientId", "assigneeId", "dueAt", "briefRevisionId", "contentIds":
			return forbidden
		default:
			return badInput
		}
	}
	return nil
}

func (s service) editTask(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input taskFields
	if err := decodeFields(fields, &input); err != nil || input.Version < 1 || len(keys(fields)) == 0 {
		return mutation{}, badInput
	}
	t, err := s.findTask(ctx, r, a)
	if err != nil {
		return mutation{}, err
	}
	if err := versionError(input.Version, t.Version); err != nil {
		return mutation{}, err
	}
	original := t
	if err := applyTask(&t, fields); err != nil {
		return mutation{}, err
	}
	if err := s.validateTask(ctx, a, t); err != nil {
		return mutation{}, err
	}
	filter := scoped(a, t.ID)
	filter["version"] = t.Version
	t.Version++
	view, err := s.taskView(ctx, a, t)
	if err != nil {
		return mutation{}, err
	}
	_, err = s.collection("tasks").ReplaceOne(ctx, filter, t)
	return mutation{view, "task", t.ID, taskChanges(original, t), ""}, err
}

func taskChanges(before, after task) []string {
	changed := []string{}
	for _, field := range []struct {
		name     string
		old, new any
	}{
		{"title", before.Title, after.Title}, {"instructions", before.Instructions, after.Instructions},
		{"links", before.Links, after.Links}, {"status", before.Status, after.Status},
		{"kind", before.Kind, after.Kind}, {"clientId", before.ClientID, after.ClientID},
		{"assigneeId", before.AssigneeID, after.AssigneeID}, {"dueAt", before.DueAt, after.DueAt},
		{"briefRevisionId", before.BriefRevisionID, after.BriefRevisionID}, {"contentIds", before.ContentIDs, after.ContentIDs}, {"completedAt", before.CompletedAt, after.CompletedAt},
	} {
		if !reflect.DeepEqual(field.old, field.new) {
			changed = append(changed, field.name)
		}
	}
	return changed
}

func applyTask(t *task, fields map[string]json.RawMessage) error {
	for key, value := range fields {
		if key != "dueAt" && string(value) == "null" {
			return badInput
		}
	}
	var input taskFields
	if err := decodeFields(fields, &input); err != nil {
		return err
	}
	for _, pair := range []struct {
		dest *string
		in   *string
	}{
		{&t.Title, input.Title}, {&t.Instructions, input.Instructions}, {&t.Kind, input.Kind},
		{&t.ClientID, input.ClientID}, {&t.AssigneeID, input.AssigneeID}, {&t.BriefRevisionID, input.BriefRevisionID},
	} {
		if pair.in != nil {
			*pair.dest = strings.TrimSpace(*pair.in)
		}
	}
	if input.ContentIDs != nil {
		t.ContentIDs = *input.ContentIDs
	}
	if input.Links != nil {
		t.Links = *input.Links
	}
	if input.Status != nil && *input.Status != t.Status {
		t.Status = *input.Status
		if t.Status == "done" {
			now := time.Now().UTC()
			t.CompletedAt = &now
		} else {
			t.CompletedAt = nil
		}
	}
	if raw, present := fields["dueAt"]; present {
		if string(raw) == "null" {
			t.DueAt = nil
		} else {
			var parsed time.Time
			if err := json.Unmarshal(raw, &parsed); err != nil || parsed.IsZero() {
				return badInput
			}
			utc := parsed.UTC()
			t.DueAt = &utc
		}
	}
	return nil
}

func (s service) validateTask(ctx context.Context, a actor, t task) error {
	if t.Title == "" || (t.Kind != "customer" && t.Kind != "internal") || (t.Kind == "customer") != (t.ClientID != "") {
		return badInput
	}
	switch t.Status {
	case "backlog", "todo", "in_progress", "done":
	default:
		return badInput
	}
	for _, link := range t.Links {
		u, err := url.Parse(link)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return badInput
		}
	}
	if t.ClientID != "" {
		if _, err := s.findClient(ctx, a, t.ClientID); err != nil {
			return referenceError(err)
		}
	}
	if t.AssigneeID != "" {
		err := s.collection("staff").FindOne(ctx, bson.M{"agencyId": a.AgencyID, "userId": t.AssigneeID, "active": true}).Err()
		if err != nil {
			return referenceError(err)
		}
	}
	seenContent := map[string]bool{}
	for _, contentID := range t.ContentIDs {
		if contentID == "" || t.ClientID == "" || seenContent[contentID] {
			return badInput
		}
		seenContent[contentID] = true
		c, err := s.findContent(ctx, a, contentID)
		if err != nil {
			return referenceError(err)
		}
		if c.ClientID != t.ClientID {
			return badInput
		}
	}
	if t.BriefRevisionID != "" {
		filter := scoped(a, t.BriefRevisionID)
		filter["clientId"] = t.ClientID
		if err := s.collection("brief_revisions").FindOne(ctx, filter).Err(); err != nil {
			return referenceError(err)
		}
	}
	return nil
}

func referenceError(err error) error {
	if errors.Is(err, mongo.ErrNoDocuments) {
		return badInput
	}
	return err
}

type comment struct {
	ID        string    `bson:"_id" json:"id"`
	AgencyID  string    `bson:"agencyId" json:"-"`
	TaskID    string    `bson:"taskId" json:"taskId"`
	Body      string    `bson:"body" json:"body"`
	AuthorID  string    `bson:"authorId" json:"authorId"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt"`
}

func (c comment) identifier() string { return c.ID }

func (s service) comments(ctx context.Context, r *http.Request, a actor) (any, error) {
	t, err := s.findTask(ctx, r, a)
	if err != nil {
		return nil, err
	}
	return list[comment](ctx, r, s.collection("task_comments"), bson.M{"agencyId": a.AgencyID, "taskId": t.ID})
}

func (s service) addComment(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		Body string `json:"body"`
	}
	if err := decodeFields(fields, &input); err != nil || strings.TrimSpace(input.Body) == "" {
		return mutation{}, badInput
	}
	if a.Role != "manager" {
		filter := taskScope(a)
		filter["_id"] = r.PathValue("taskId")
		if err := s.lockAssignment(ctx, filter); err != nil {
			return mutation{}, err
		}
	}
	c := comment{id(), a.AgencyID, r.PathValue("taskId"), input.Body, a.UserID, time.Now().UTC()}
	_, err := s.collection("task_comments").InsertOne(ctx, c)
	return mutation{c, "task_comment", c.ID, keys(fields), c.TaskID}, err
}

type auditEntry struct {
	ID         string    `bson:"_id" json:"id"`
	ActorID    string    `bson:"actorId" json:"actorId"`
	EntryPoint string    `bson:"entryPoint" json:"entryPoint"`
	Operation  string    `bson:"operation" json:"operation"`
	RecordType string    `bson:"recordType" json:"recordType"`
	RecordID   string    `bson:"recordId" json:"recordId"`
	ParentID   string    `bson:"parentRecordId" json:"parentRecordId,omitempty"`
	Fields     []string  `bson:"changedFields" json:"changedFields"`
	CreatedAt  time.Time `bson:"createdAt" json:"createdAt"`
}

func (e auditEntry) identifier() string { return e.ID }

func (s service) audit(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	filter := bson.M{"agencyId": a.AgencyID}
	for _, field := range []string{"recordId", "recordType"} {
		if value := r.URL.Query().Get(field); value != "" {
			filter[field] = value
		}
	}
	return list[auditEntry](ctx, r, s.collection("audit"), filter)
}

// A contributor write that depends on an assignment touches that task in the
// same transaction so that concurrent reassignment forces authorization to retry.
func (s service) lockAssignment(ctx context.Context, filter bson.M) error {
	return s.collection("tasks").FindOneAndUpdate(ctx, filter, bson.M{"$inc": bson.M{"accessRevision": 1}}).Err()
}
