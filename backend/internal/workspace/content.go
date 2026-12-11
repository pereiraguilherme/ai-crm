package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readconcern"
)

type mediaSource struct {
	DriveFileID  string `bson:"driveFileId" json:"driveFileId"`
	DriveVersion string `bson:"driveVersion" json:"driveVersion"`
	Name         string `bson:"name" json:"name"`
}

type Creative struct {
	Title       string        `bson:"title" json:"title"`
	Caption     string        `bson:"caption" json:"caption"`
	Layout      string        `bson:"layout" json:"layout"`
	AspectRatio string        `bson:"aspectRatio" json:"aspectRatio"`
	Media       []mediaSource `bson:"media" json:"media"`
}

type content struct {
	ReviewID           string     `bson:"reviewId,omitempty" json:"-"`
	ReviewExpiresAt    *time.Time `bson:"reviewExpiresAt,omitempty" json:"-"`
	ApprovalVersionID  string     `bson:"approvalVersionId,omitempty" json:"-"`
	ApprovedAt         *time.Time `bson:"approvedAt,omitempty" json:"approvedAt,omitempty"`
	Creative           `bson:",inline"`
	ID                 string     `bson:"_id" json:"id"`
	AgencyID           string     `bson:"agencyId" json:"-"`
	ClientID           string     `bson:"clientId" json:"clientId"`
	ApprovalDueAt      time.Time  `bson:"approvalDueAt" json:"approvalDueAt"`
	PublishingDueAt    time.Time  `bson:"publishingDueAt" json:"publishingDueAt"`
	PublishedAt        *time.Time `bson:"publishedAt,omitempty" json:"publishedAt,omitempty"`
	Stage              string     `bson:"stage" json:"stage"`
	SubmittedVersionID string     `bson:"submittedVersionId,omitempty" json:"submittedVersionId,omitempty"`
	Version            int        `bson:"version" json:"version"`
}

func (c content) identifier() string { return c.ID }

type contentVersion struct {
	ID        string    `bson:"_id" json:"id"`
	AgencyID  string    `bson:"agencyId" json:"-"`
	ContentID string    `bson:"contentId" json:"contentId"`
	AuthorID  string    `bson:"authorId" json:"authorId"`
	CreatedAt time.Time `bson:"createdAt" json:"createdAt"`
	Creative  Creative  `bson:"creative" json:"creative"`
}

func (v contentVersion) identifier() string { return v.ID }

type draftInput struct {
	Title           *string        `json:"title"`
	Caption         *string        `json:"caption"`
	Layout          *string        `json:"layout"`
	AspectRatio     *string        `json:"aspectRatio"`
	Media           *[]mediaSource `json:"media"`
	ApprovalDueAt   *time.Time     `json:"approvalDueAt"`
	PublishingDueAt *time.Time     `json:"publishingDueAt"`
}

var aspectRatioPattern = regexp.MustCompile(`^[1-9][0-9]{0,3}:[1-9][0-9]{0,3}$`)

func (i draftInput) apply(c *content) error {
	if i.Title != nil {
		c.Title = strings.TrimSpace(*i.Title)
	}
	if i.Caption != nil {
		c.Caption = *i.Caption
	}
	if i.Layout != nil {
		c.Layout = *i.Layout
	}
	if i.AspectRatio != nil {
		c.AspectRatio = *i.AspectRatio
	}
	if i.Media != nil {
		c.Media = *i.Media
	}
	if i.ApprovalDueAt != nil {
		c.ApprovalDueAt = i.ApprovalDueAt.UTC()
	}
	if i.PublishingDueAt != nil {
		c.PublishingDueAt = i.PublishingDueAt.UTC()
	}
	if c.Title == "" || c.ApprovalDueAt.IsZero() || c.PublishingDueAt.IsZero() ||
		c.PublishingDueAt.Before(c.ApprovalDueAt) || !aspectRatioPattern.MatchString(c.AspectRatio) {
		return badInput
	}
	c.ApprovalDueAt = c.ApprovalDueAt.Truncate(time.Millisecond)
	c.PublishingDueAt = c.PublishingDueAt.Truncate(time.Millisecond)
	switch c.Layout {
	case "feed", "carousel", "reel", "story":
	default:
		return badInput
	}
	for _, asset := range c.Media {
		if strings.TrimSpace(asset.DriveFileID) == "" || strings.TrimSpace(asset.DriveVersion) == "" {
			return badInput
		}
	}
	return nil
}

func (s service) registerContent(route func(string, func(http.ResponseWriter, *http.Request, actor))) {
	route("GET /api/staff/content", s.read(s.contentSnapshot(s.listContent)))
	route("GET /api/staff/content/{contentId}", s.read(s.contentSnapshot(s.contentDetails)))
	route("POST /api/staff/content", s.write(201, manager, s.createContent))
	route("PATCH /api/staff/content/{contentId}", s.write(200, s.contentAccess, s.editContent, contentFieldPermission))
	route("PATCH /api/staff/content/{contentId}/stage", s.write(200, s.contentAccess, s.moveContent))
	route("GET /api/staff/content/{contentId}/versions", s.read(s.contentSnapshot(s.versions)))
	route("POST /api/staff/content/{contentId}/versions", s.write(201, s.contentAccess, s.submitContent))
	route("PATCH /api/staff/content/{contentId}/publication", s.write(200, s.manageContent, s.recordPublication))
}

// Read assignments and their content from one snapshot. An in-flight read
// authorized before reassignment should see only the records from that snapshot.
func (s service) contentSnapshot(read action) action {
	return func(ctx context.Context, r *http.Request, a actor) (any, error) {
		if a.Role == "manager" {
			return read(ctx, r, a)
		}
		session, err := s.store.StartSession()
		if err != nil {
			return nil, err
		}
		defer session.EndSession(ctx)
		return session.WithTransaction(ctx, func(tx context.Context) (any, error) {
			return read(tx, r, a)
		}, options.Transaction().SetReadConcern(readconcern.Snapshot()))
	}
}

func (s service) findContent(ctx context.Context, a actor, contentID string) (content, error) {
	var c content
	err := s.collection("content").FindOne(ctx, scoped(a, contentID)).Decode(&c)
	return c, err
}

func (s service) contentAccess(ctx context.Context, r *http.Request, a actor) error {
	contentID := r.PathValue("contentId")
	if _, err := s.findContent(ctx, a, contentID); err != nil {
		return err
	}
	if a.Role == "manager" {
		return nil
	}
	filter := taskScope(a)
	filter["contentIds"] = contentID
	return s.collection("tasks").FindOne(ctx, filter).Err()
}

func (s service) manageContent(ctx context.Context, r *http.Request, a actor) error {
	if err := manager(ctx, r, a); err != nil {
		return err
	}
	return s.contentAccess(ctx, r, a)
}

func (s service) listContent(ctx context.Context, r *http.Request, a actor) (any, error) {
	filter := bson.M{"agencyId": a.AgencyID}
	if clientID := r.URL.Query().Get("clientId"); clientID != "" {
		filter["clientId"] = clientID
	}
	if a.Role != "manager" {
		allowed := []string{}
		if err := s.collection("tasks").Distinct(ctx, "contentIds", taskScope(a)).Decode(&allowed); err != nil {
			return nil, err
		}
		if allowed == nil {
			allowed = []string{}
		}
		filter["_id"] = bson.M{"$in": allowed}
	}
	return list[content](ctx, r, s.collection("content"), filter)
}

func (s service) contentDetails(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := s.contentAccess(ctx, r, a); err != nil {
		return nil, err
	}
	return s.findContent(ctx, a, r.PathValue("contentId"))
}

func (s service) createContent(ctx context.Context, _ *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		draftInput
		ClientID string `json:"clientId"`
	}
	if err := decodeContent(fields, &input); err != nil || input.ClientID == "" {
		return mutation{}, badInput
	}
	if _, err := s.findClient(ctx, a, input.ClientID); err != nil {
		return mutation{}, referenceError(err)
	}
	c := content{ID: id(), AgencyID: a.AgencyID, ClientID: input.ClientID, Stage: "draft", Version: 1,
		Creative: Creative{Layout: "feed", AspectRatio: "1:1", Media: []mediaSource{}}}
	if err := input.apply(&c); err != nil {
		return mutation{}, err
	}
	_, err := s.collection("content").InsertOne(ctx, c)
	return mutation{c, "content", c.ID, keys(fields), ""}, err
}

func contentFieldPermission(a actor, fields map[string]json.RawMessage) error {
	if a.Role == "manager" {
		return nil
	}
	for field := range fields {
		switch field {
		case "version", "title", "caption", "layout", "aspectRatio", "media":
		default:
			if strings.EqualFold(field, "approvalDueAt") || strings.EqualFold(field, "publishingDueAt") {
				return forbidden
			}
			return badInput
		}
	}
	return nil
}

func decodeContent(fields map[string]json.RawMessage, destination any) error {
	for _, raw := range fields {
		if string(raw) == "null" {
			return badInput
		}
	}
	return decodeFields(fields, destination)
}

func (s service) contentForMutation(ctx context.Context, r *http.Request, a actor, version int) (content, error) {
	if version < 1 {
		return content{}, badInput
	}
	c, err := s.findContent(ctx, a, r.PathValue("contentId"))
	if err != nil {
		return content{}, err
	}
	if err := versionError(version, c.Version); err != nil {
		return content{}, err
	}
	if a.Role != "manager" {
		filter := taskScope(a)
		filter["contentIds"] = c.ID
		if err := s.lockAssignment(ctx, filter); err != nil {
			return content{}, err
		}
	}
	return c, nil
}

func (s service) saveContent(ctx context.Context, a actor, c content, changed []string) (mutation, error) {
	filter := scoped(a, c.ID)
	filter["version"] = c.Version
	c.Version++
	_, err := s.collection("content").ReplaceOne(ctx, filter, c)
	return mutation{c, "content", c.ID, changed, ""}, err
}

func (s service) editContent(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		draftInput
		Version int `json:"version"`
	}
	if err := decodeContent(fields, &input); err != nil || len(keys(fields)) == 0 {
		return mutation{}, badInput
	}
	c, err := s.contentForMutation(ctx, r, a, input.Version)
	if err != nil {
		return mutation{}, err
	}
	before := c
	if err := input.apply(&c); err != nil {
		return mutation{}, err
	}
	changed := []string{}
	for _, field := range []struct {
		name         string
		old, current any
	}{
		{"title", before.Title, c.Title}, {"caption", before.Caption, c.Caption},
		{"layout", before.Layout, c.Layout}, {"aspectRatio", before.AspectRatio, c.AspectRatio},
		{"media", before.Media, c.Media},
		{"approvalDueAt", before.ApprovalDueAt, c.ApprovalDueAt},
		{"publishingDueAt", before.PublishingDueAt, c.PublishingDueAt},
	} {
		if !reflect.DeepEqual(field.old, field.current) {
			changed = append(changed, field.name)
		}
	}
	return s.saveContent(ctx, a, c, changed)
}

func (s service) moveContent(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		Version int    `json:"version"`
		Stage   string `json:"stage"`
	}
	if err := decodeContent(fields, &input); err != nil {
		return mutation{}, err
	}
	switch input.Stage {
	case "draft", "in_review", "changes_requested", "approved", "scheduled", "published":
	default:
		return mutation{}, badInput
	}
	c, err := s.contentForMutation(ctx, r, a, input.Version)
	if err != nil {
		return mutation{}, err
	}
	c.Stage = input.Stage
	return s.saveContent(ctx, a, c, []string{"stage"})
}

func (s service) versions(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := s.contentAccess(ctx, r, a); err != nil {
		return nil, err
	}
	return list[contentVersion](ctx, r, s.collection("content_versions"), bson.M{"agencyId": a.AgencyID, "contentId": r.PathValue("contentId")})
}

func (s service) submitContent(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		Version int `json:"version"`
	}
	if err := decodeContent(fields, &input); err != nil {
		return mutation{}, err
	}
	c, err := s.contentForMutation(ctx, r, a, input.Version)
	if err != nil {
		return mutation{}, err
	}
	if len(c.Media) == 0 {
		return mutation{}, badInput
	}
	v := contentVersion{id(), a.AgencyID, c.ID, a.UserID, time.Now().UTC(), c.Creative}
	if _, err := s.collection("content_versions").InsertOne(ctx, v); err != nil {
		return mutation{}, err
	}
	c.SubmittedVersionID = v.ID
	saved, err := s.saveContent(ctx, a, c, []string{"submittedVersionId"})
	return mutation{bson.M{"content": saved.value, "submittedVersion": v}, "content_version", v.ID, []string{"submittedVersionId"}, c.ID}, err
}

func (s service) recordPublication(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		Version     int       `json:"version"`
		PublishedAt time.Time `json:"publishedAt"`
	}
	if err := decodeContent(fields, &input); err != nil || input.PublishedAt.IsZero() {
		return mutation{}, badInput
	}
	c, err := s.contentForMutation(ctx, r, a, input.Version)
	if err != nil {
		return mutation{}, err
	}
	utc := input.PublishedAt.UTC().Truncate(time.Millisecond)
	c.PublishedAt = &utc
	return s.saveContent(ctx, a, c, []string{"publishedAt"})
}
