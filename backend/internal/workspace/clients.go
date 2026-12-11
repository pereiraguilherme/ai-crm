package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ai-crm/backend/internal/identity"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type client struct {
	ID       string `bson:"_id" json:"id"`
	AgencyID string `bson:"agencyId" json:"-"`
	Name     string `bson:"name" json:"name"`
	Details  string `bson:"details" json:"details"`
	Visual   string `bson:"visualIdentity" json:"visualIdentity"`
	Version  int    `bson:"version" json:"version"`
}

type page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

type listItem interface{ identifier() string }

func (c client) identifier() string { return c.ID }

func list[T listItem](ctx context.Context, r *http.Request, c *mongo.Collection, filter bson.M) (page[T], error) {
	result := page[T]{Items: []T{}}
	limit := 50
	if input := r.URL.Query().Get("limit"); input != "" {
		var err error
		limit, err = strconv.Atoi(input)
		if err != nil || limit < 1 || limit > 100 {
			return result, badInput
		}
	}
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		if _, err := bson.ObjectIDFromHex(cursor); err != nil {
			return result, badInput
		}
		if base, ok := filter["_id"].(bson.M); ok {
			base["$lt"] = cursor
		} else {
			filter["_id"] = bson.M{"$lt": cursor}
		}
	}
	rows, err := c.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "_id", Value: -1}}).SetLimit(int64(limit+1)))
	if err != nil {
		return result, err
	}
	defer rows.Close(ctx)
	if err := rows.All(ctx, &result.Items); err != nil {
		return result, err
	}
	if len(result.Items) > limit {
		result.Items = result.Items[:limit]
		result.NextCursor = result.Items[limit-1].identifier()
	}
	return result, nil
}

func Register(route func(string, func(http.ResponseWriter, *http.Request, actor)), store *identity.Store, bindings map[string]string, accesses ...*reviewAccess) {
	s := service{store: store, driveBindings: bindings}
	if len(accesses) > 0 {
		s.reviewAccess = accesses[0]
	}
	route("GET /api/staff/members", s.read(s.members))
	route("GET /api/staff/dashboard", s.read(s.dashboard))
	route("GET /api/staff/dashboard/records", s.read(s.dashboardRecords))
	route("GET /api/staff/clients", s.read(s.clients))
	route("GET /api/staff/clients/{clientId}", s.read(s.clientDetails))
	route("POST /api/staff/clients", s.write(201, manager, s.createClient))
	route("PATCH /api/staff/clients/{clientId}", s.write(200, s.manageClient, s.editClient))
	route("GET /api/staff/clients/{clientId}/visual-identity", s.read(s.visual))
	route("PATCH /api/staff/clients/{clientId}/visual-identity", s.write(200, s.clientAccess, s.editVisual))
	route("GET /api/staff/clients/{clientId}/brief", s.read(s.getBrief))
	route("GET /api/staff/clients/{clientId}/brief/revisions", s.read(s.listRevisions))
	route("GET /api/staff/clients/{clientId}/brief/revisions/{revisionId}", s.read(s.getRevision))
	route("POST /api/staff/clients/{clientId}/brief/revisions", s.write(201, s.manageClient, s.saveBrief))
	s.registerTasks(route)
	s.registerContent(route)
	s.registerPreparations(route)
	s.registerStaffReviews(route)
}

func (s service) members(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	rows, err := s.collection("staff").Find(ctx, bson.M{"agencyId": a.AgencyID, "active": true})
	if err != nil {
		return nil, err
	}
	defer rows.Close(ctx)
	members := []identity.Membership{}
	if err := rows.All(ctx, &members); err != nil {
		return nil, err
	}
	return bson.M{"items": members}, nil
}

func (s service) clients(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	return list[client](ctx, r, s.collection("clients"), bson.M{"agencyId": a.AgencyID})
}

func (s service) findClient(ctx context.Context, a actor, clientID string) (client, error) {
	var c client
	err := s.collection("clients").FindOne(ctx, scoped(a, clientID)).Decode(&c)
	return c, err
}

func (s service) manageClient(ctx context.Context, r *http.Request, a actor) error {
	if err := manager(ctx, r, a); err != nil {
		return err
	}
	return s.clientAccess(ctx, r, a)
}

func (s service) clientAccess(ctx context.Context, r *http.Request, a actor) error {
	clientID := r.PathValue("clientId")
	if _, err := s.findClient(ctx, a, clientID); err != nil {
		return err
	}
	if a.Role == "manager" {
		return nil
	}
	return s.collection("tasks").FindOne(ctx, bson.M{
		"agencyId": a.AgencyID, "assigneeId": a.UserID, "clientId": clientID,
	}).Err()
}

func (s service) clientDetails(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	return s.findClient(ctx, a, r.PathValue("clientId"))
}

type clientFields struct {
	Name    *string `json:"name"`
	Details *string `json:"details"`
	Version int     `json:"version"`
}

func (s service) createClient(ctx context.Context, _ *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input clientFields
	if err := decodeFields(fields, &input); err != nil || input.Name == nil || strings.TrimSpace(*input.Name) == "" || fields["version"] != nil {
		return mutation{}, badInput
	}
	c := client{ID: id(), AgencyID: a.AgencyID, Name: strings.TrimSpace(*input.Name), Version: 1}
	if input.Details != nil {
		c.Details = *input.Details
	}
	_, err := s.collection("clients").InsertOne(ctx, c)
	return mutation{c, "client", c.ID, keys(fields), ""}, err
}

func (s service) editClient(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input clientFields
	if err := decodeFields(fields, &input); err != nil || input.Version < 1 || (input.Name == nil && input.Details == nil) {
		return mutation{}, badInput
	}
	c, err := s.findClient(ctx, a, r.PathValue("clientId"))
	if err != nil {
		return mutation{}, err
	}
	if err := versionError(input.Version, c.Version); err != nil {
		return mutation{}, err
	}
	if input.Name != nil {
		c.Name = strings.TrimSpace(*input.Name)
		if c.Name == "" {
			return mutation{}, badInput
		}
	}
	if input.Details != nil {
		c.Details = *input.Details
	}
	return s.saveClient(ctx, a, c, fields, c)
}

func (s service) visual(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := s.clientAccess(ctx, r, a); err != nil {
		return nil, err
	}
	c, err := s.findClient(ctx, a, r.PathValue("clientId"))
	return visualView(c), err
}

func visualView(c client) map[string]any {
	return map[string]any{"clientId": c.ID, "visualIdentity": c.Visual, "version": c.Version}
}

func (s service) editVisual(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		Visual  *string `json:"visualIdentity"`
		Version int     `json:"version"`
	}
	if err := decodeFields(fields, &input); err != nil || input.Visual == nil || input.Version < 1 {
		return mutation{}, badInput
	}
	c, err := s.findClient(ctx, a, r.PathValue("clientId"))
	if err != nil {
		return mutation{}, err
	}
	if err := versionError(input.Version, c.Version); err != nil {
		return mutation{}, err
	}
	if a.Role != "manager" {
		filter := taskScope(a)
		filter["clientId"] = c.ID
		if err := s.lockAssignment(ctx, filter); err != nil {
			return mutation{}, err
		}
	}
	c.Visual = *input.Visual
	view := visualView(c)
	view["version"] = c.Version + 1
	return s.saveClient(ctx, a, c, fields, view)
}

func (s service) saveClient(ctx context.Context, a actor, c client, fields map[string]json.RawMessage, result any) (mutation, error) {
	filter := scoped(a, c.ID)
	filter["version"] = c.Version
	c.Version++
	_, err := s.collection("clients").ReplaceOne(ctx, filter, c)
	if _, ok := result.(client); ok {
		result = c
	}
	return mutation{result, "client", c.ID, keys(fields), ""}, err
}

type revision struct {
	ID        string    `bson:"_id" json:"id"`
	AgencyID  string    `bson:"agencyId" json:"-"`
	ClientID  string    `bson:"clientId" json:"clientId"`
	BriefID   string    `bson:"briefId" json:"briefId"`
	Body      string    `bson:"body" json:"body"`
	Number    int       `bson:"number" json:"number"`
	AuthorID  string    `bson:"authorId" json:"authorId"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt"`
}

func (v revision) identifier() string { return v.ID }

type brief struct {
	ID       string `bson:"_id"`
	AgencyID string `bson:"agencyId"`
	ClientID string `bson:"clientId"`
	Current  string `bson:"currentRevisionId"`
	Version  int    `bson:"version"`
}

func (s service) findBrief(ctx context.Context, a actor, clientID string) (brief, error) {
	var b brief
	err := s.collection("briefs").FindOne(ctx, bson.M{"agencyId": a.AgencyID, "clientId": clientID}).Decode(&b)
	return b, err
}

func (s service) getBrief(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := s.manageClient(ctx, r, a); err != nil {
		return nil, err
	}
	b, err := s.findBrief(ctx, a, r.PathValue("clientId"))
	if errors.Is(err, mongo.ErrNoDocuments) {
		return bson.M{"version": 0}, nil
	}
	if err != nil {
		return nil, err
	}
	var rev revision
	err = s.collection("brief_revisions").FindOne(ctx, scoped(a, b.Current)).Decode(&rev)
	return bson.M{"version": b.Version, "currentRevision": rev}, err
}

func (s service) listRevisions(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := s.manageClient(ctx, r, a); err != nil {
		return nil, err
	}
	return list[revision](ctx, r, s.collection("brief_revisions"), bson.M{"agencyId": a.AgencyID, "clientId": r.PathValue("clientId")})
}

func (s service) getRevision(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := s.manageClient(ctx, r, a); err != nil {
		return nil, err
	}
	var rev revision
	filter := scoped(a, r.PathValue("revisionId"))
	filter["clientId"] = r.PathValue("clientId")
	err := s.collection("brief_revisions").FindOne(ctx, filter).Decode(&rev)
	return rev, err
}

func (s service) saveBrief(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		Body    string `json:"body"`
		Version *int   `json:"version"`
	}
	if err := decodeFields(fields, &input); err != nil || input.Version == nil || strings.TrimSpace(input.Body) == "" {
		return mutation{}, badInput
	}
	clientID := r.PathValue("clientId")
	b, err := s.findBrief(ctx, a, clientID)
	fresh := errors.Is(err, mongo.ErrNoDocuments)
	if fresh {
		b = brief{ID: id(), AgencyID: a.AgencyID, ClientID: clientID}
	} else if err != nil {
		return mutation{}, err
	}
	if err := versionError(*input.Version, b.Version); err != nil {
		return mutation{}, err
	}
	rev := revision{id(), a.AgencyID, clientID, b.ID, input.Body, b.Version + 1, a.UserID, time.Now().UTC()}
	if _, err := s.collection("brief_revisions").InsertOne(ctx, rev); err != nil {
		return mutation{}, err
	}
	b.Current, b.Version = rev.ID, rev.Number
	if fresh {
		_, err = s.collection("briefs").InsertOne(ctx, b)
	} else {
		_, err = s.collection("briefs").ReplaceOne(ctx, scoped(a, b.ID), b)
	}
	return mutation{bson.M{"version": b.Version, "currentRevision": rev}, "brief_revision", rev.ID, keys(fields), rev.BriefID}, err
}
