package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	previewMaxFile    = int64(500_000_000)
	previewMaxBatch   = int64(2_500_000_000)
	preparationWindow = 15 * time.Minute
)

type preparedAsset struct {
	Key  string `bson:"key" json:"-"`
	MIME string `bson:"mime" json:"mime"`
	Size int64  `bson:"size" json:"size"`
}

type preparedPiece struct {
	FailedSourceIndex int             `bson:"failedSourceIndex,omitempty" json:"failedSourceIndex,omitempty"`
	FailedSourceName  string          `bson:"failedSourceName,omitempty" json:"failedSourceName,omitempty"`
	ContentID         string          `bson:"contentId" json:"contentId"`
	VersionID         string          `bson:"versionId" json:"versionId"`
	Status            string          `bson:"status" json:"status"`
	ErrorCode         string          `bson:"errorCode,omitempty" json:"errorCode,omitempty"`
	SourceBytes       int64           `bson:"sourceBytes,omitempty" json:"sourceBytes,omitempty"`
	Assets            []preparedAsset `bson:"assets,omitempty" json:"assets,omitempty"`
}

type preparation struct {
	ID            string          `bson:"_id" json:"id"`
	AgencyID      string          `bson:"agencyId" json:"-"`
	ClientID      string          `bson:"clientId" json:"clientId"`
	ManagerID     string          `bson:"managerId" json:"managerId"`
	Status        string          `bson:"status" json:"status"`
	Pieces        []preparedPiece `bson:"pieces" json:"pieces"`
	CreatedAt     time.Time       `bson:"createdAt" json:"createdAt"`
	AvailableAt   time.Time       `bson:"availableAt" json:"-"`
	ExpiresAt     *time.Time      `bson:"expiresAt,omitempty" json:"expiresAt,omitempty"`
	RetainedUntil *time.Time      `bson:"retainedUntil,omitempty" json:"-"`
	LeaseID       string          `bson:"leaseId,omitempty" json:"-"`
	LeaseUntil    *time.Time      `bson:"leaseUntil,omitempty" json:"-"`
	Attempts      int             `bson:"attempts" json:"-"`
}

func DriveBindings() (map[string]string, error) {
	raw := strings.TrimSpace(os.Getenv("MEDIA_DRIVE_BINDINGS"))
	bindings := map[string]string{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &bindings); err != nil || bindings == nil {
			return nil, fmt.Errorf("MEDIA_DRIVE_BINDINGS must be a JSON object of agency IDs to Shared drive IDs")
		}
	}
	seen := map[string]bool{}
	for tenant, drive := range bindings {
		if strings.TrimSpace(tenant) == "" || strings.TrimSpace(drive) != drive || drive == "" || seen[drive] {
			return nil, fmt.Errorf("MEDIA_DRIVE_BINDINGS requires a distinct nonempty Shared drive ID per agency")
		}
		seen[drive] = true
	}
	return bindings, nil
}

func (s service) registerPreparations(route func(string, func(http.ResponseWriter, *http.Request, actor))) {
	route("POST /api/staff/preparations", s.write(201, manager, s.createPreparation))
	route("GET /api/staff/preparations/{preparationId}", s.read(s.getPreparation))
}

func (s service) createPreparation(ctx context.Context, r *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		VersionIDs []string `json:"versionIds"`
	}
	if err := decodeFields(fields, &input); err != nil || len(input.VersionIDs) == 0 {
		return mutation{}, badInput
	}
	if s.driveBindings[a.AgencyID] == "" {
		return mutation{}, &problem{status: 503, code: "shared_drive_unconfigured"}
	}

	now := time.Now().UTC()
	p := preparation{ID: id(), AgencyID: a.AgencyID, ManagerID: a.UserID, Status: "queued", CreatedAt: now, AvailableAt: now}
	seen := map[string]bool{}
	for _, versionID := range input.VersionIDs {
		var v contentVersion
		if err := s.collection("content_versions").FindOne(ctx, scoped(a, versionID)).Decode(&v); err != nil {
			return mutation{}, referenceError(err)
		}
		c, err := s.findContent(ctx, a, v.ContentID)
		if err != nil {
			return mutation{}, referenceError(err)
		}
		if seen[c.ID] || (p.ClientID != "" && p.ClientID != c.ClientID) {
			return mutation{}, badInput
		}
		p.ClientID = c.ClientID
		p.Pieces = append(p.Pieces, preparedPiece{ContentID: c.ID, VersionID: v.ID, Status: "pending"})
		seen[c.ID] = true
	}
	_, err := s.collection("preparations").InsertOne(ctx, p)
	return mutation{p, "preparation", p.ID, []string{"pieces", "status"}, ""}, err
}

func (s service) getPreparation(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	var p preparation
	err := s.collection("preparations").FindOne(ctx, scoped(a, r.PathValue("preparationId"))).Decode(&p)
	if err != nil {
		return nil, err
	}
	if p.ExpiresAt != nil && !p.ExpiresAt.After(time.Now().UTC()) && (p.Status == "ready" || p.Status == "partial" || p.Status == "failed") {
		p.Status = "expired"
	}
	if p.Status == "cleaning" {
		p.Status = "expired"
	}
	return p, nil
}
