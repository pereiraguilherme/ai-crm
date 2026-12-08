package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const staffReviewLifetime = 10 * time.Minute

// Staff responses include review metadata without private preview or link data.
// The creation response is also persisted by the idempotency wrapper.
type staffReview struct {
	ID            string             `bson:"_id" json:"id"`
	ClientID      string             `bson:"clientId" json:"clientId"`
	ManagerID     string             `bson:"managerId" json:"managerId"`
	PreparationID string             `bson:"preparationId" json:"preparationId"`
	ReplacedBy    string             `bson:"replacedBy" json:"replacedBy,omitempty"`
	Active        bool               `bson:"-" json:"active"`
	Pieces        []staffReviewPiece `bson:"pieces" json:"pieces"`
	ExpiresAt     time.Time          `bson:"expiresAt" json:"expiresAt"`
	CreatedAt     time.Time          `bson:"createdAt" json:"createdAt"`
}

type staffReviewPiece struct {
	ContentID string `bson:"contentId" json:"contentId"`
	VersionID string `bson:"versionId" json:"versionId"`
}

func (r staffReview) identifier() string { return r.ID }

func (s service) registerStaffReviews(route func(string, func(http.ResponseWriter, *http.Request, actor))) {
	route("POST /api/staff/reviews", s.write(http.StatusCreated, manager, s.activateStaffReview))
	route("GET /api/staff/reviews", s.read(s.listStaffReviews))
	link := s.read(s.staffReviewLink)
	route("GET /api/staff/reviews/{id}/link", func(w http.ResponseWriter, r *http.Request, a actor) {
		reviewHeaders(w)
		link(w, r, a)
	})
}

func (s service) listStaffReviews(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	filter := bson.M{"agencyId": a.AgencyID}
	if clientID := r.URL.Query().Get("clientId"); clientID != "" {
		filter["clientId"] = clientID
	}
	result, err := list[staffReview](ctx, r, s.collection("reviews"), filter)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for i := range result.Items {
		item := &result.Items[i]
		item.Active = (review{ReplacedBy: item.ReplacedBy, ExpiresAt: item.ExpiresAt}).active(now)
	}
	return result, nil
}

func (s service) staffReviewLink(ctx context.Context, r *http.Request, a actor) (any, error) {
	if err := manager(ctx, r, a); err != nil {
		return nil, err
	}
	var saved review
	if err := s.collection("reviews").FindOne(ctx, scoped(a, r.PathValue("id"))).Decode(&saved); err != nil {
		return nil, err
	}
	if !saved.active(time.Now().UTC()) {
		return nil, reviewExpired
	}
	if s.reviewAccess == nil {
		return nil, reviewUnavailable
	}
	return map[string]string{"url": s.reviewAccess.url(saved.ID)}, nil
}

func (s service) activateStaffReview(ctx context.Context, _ *http.Request, a actor, fields map[string]json.RawMessage) (mutation, error) {
	var input struct {
		PreparationID   string   `json:"preparationId"`
		VersionIDs      []string `json:"versionIds"`
		ReplaceReviewID string   `json:"replaceReviewId"`
	}
	if err := decodeContent(fields, &input); err != nil || input.PreparationID == "" || len(input.VersionIDs) == 0 {
		return mutation{}, badInput
	}
	selected := make(map[string]bool, len(input.VersionIDs))
	for _, versionID := range input.VersionIDs {
		if versionID == "" || selected[versionID] {
			return mutation{}, badInput
		}
		selected[versionID] = true
	}
	// s.write looks up retries before entering the mutation.
	if s.reviewAccess == nil {
		return mutation{}, reviewUnavailable
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	expiresAt := now.Add(staffReviewLifetime)
	preparations := s.collection("preparations")
	filter := scoped(a, input.PreparationID)
	filter["status"] = bson.M{"$in": bson.A{"ready", "partial"}}
	filter["expiresAt"] = bson.M{"$gt": now}
	var p preparation
	if err := preparations.FindOneAndUpdate(ctx, filter, bson.M{"$max": bson.M{"retainedUntil": expiresAt}}).Decode(&p); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			if err := preparations.FindOne(ctx, scoped(a, input.PreparationID)).Decode(&p); err != nil {
				return mutation{}, err
			}
			if p.Status == "expired" || p.Status == "cleaning" || (p.ExpiresAt != nil && !p.ExpiresAt.After(now)) {
				return mutation{}, &problem{status: http.StatusGone, code: "preparation_expired"}
			}
			return mutation{}, &problem{status: http.StatusConflict, code: "preparation_not_ready"}
		}
		return mutation{}, err
	}

	next := review{ID: id(), AgencyID: a.AgencyID, ClientID: p.ClientID, ManagerID: a.UserID,
		PreparationID: p.ID, CreatedAt: now, ExpiresAt: expiresAt}
	metadata := staffReview{ID: next.ID, ClientID: next.ClientID, ManagerID: next.ManagerID,
		PreparationID: next.PreparationID, CreatedAt: now, ExpiresAt: expiresAt, Active: true}
	ready := make(map[string]preparedPiece, len(p.Pieces))
	for _, piece := range p.Pieces {
		if piece.Status == "ready" && len(piece.Assets) > 0 {
			ready[piece.VersionID] = piece
		}
	}
	for _, versionID := range input.VersionIDs {
		if _, ok := ready[versionID]; !ok {
			return mutation{}, badInput
		}
	}

	reviews := s.collection("reviews")
	if input.ReplaceReviewID != "" {
		previous := activeReviewFilter(input.ReplaceReviewID, now)
		previous["agencyId"] = a.AgencyID
		previous["clientId"] = p.ClientID
		// Customer decisions also write this row, so both operations retry on contention.
		result, err := reviews.UpdateOne(ctx, previous, bson.M{"$set": bson.M{"replacedBy": next.ID}})
		if err != nil {
			return mutation{}, err
		}
		if result.MatchedCount == 0 {
			return mutation{}, reviewExpired
		}
	}

	contentIDs := make([]string, 0, len(input.VersionIDs))
	conflicts := []string{}
	for _, versionID := range input.VersionIDs {
		piece := ready[versionID]
		var v contentVersion
		versionFilter := scoped(a, versionID)
		versionFilter["contentId"] = piece.ContentID
		if err := s.collection("content_versions").FindOne(ctx, versionFilter).Decode(&v); err != nil {
			return mutation{}, referenceError(err)
		}
		c, err := s.findContent(ctx, a, piece.ContentID)
		if err != nil {
			return mutation{}, referenceError(err)
		}
		if c.ClientID != p.ClientID {
			return mutation{}, badInput
		}
		if c.ReviewID != "" && c.ReviewID != input.ReplaceReviewID && (c.ReviewExpiresAt == nil || c.ReviewExpiresAt.After(now)) {
			conflicts = append(conflicts, c.ID)
			continue
		}
		if err := s.reserveStaffReviewPiece(ctx, a, c, v.ID, next); err != nil {
			return mutation{}, err
		}
		contentIDs = append(contentIDs, c.ID)
		next.Pieces = append(next.Pieces, reviewPiece{ContentID: c.ID, VersionID: v.ID, Assets: piece.Assets, Creative: v.Creative})
		metadata.Pieces = append(metadata.Pieces, staffReviewPiece{ContentID: c.ID, VersionID: v.ID})
	}
	if len(conflicts) > 0 {
		return mutation{}, &problem{status: http.StatusConflict, code: "review_conflict", fields: map[string]any{"contentIds": conflicts}}
	}
	if input.ReplaceReviewID != "" {
		_, err := s.collection("content").UpdateMany(ctx,
			bson.M{"agencyId": a.AgencyID, "clientId": p.ClientID, "reviewId": input.ReplaceReviewID, "_id": bson.M{"$nin": contentIDs}},
			bson.M{"$unset": bson.M{"reviewId": "", "reviewExpiresAt": ""}})
		if err != nil {
			return mutation{}, err
		}
	}
	_, err := reviews.InsertOne(ctx, next)
	return mutation{metadata, "review", next.ID, []string{"pieces", "expiresAt"}, input.ReplaceReviewID}, err
}

func (s service) reserveStaffReviewPiece(ctx context.Context, a actor, c content, versionID string, next review) error {
	set := bson.M{"stage": "in_review", "reviewId": next.ID, "reviewExpiresAt": next.ExpiresAt}
	update := bson.M{"$set": set, "$inc": bson.M{"version": 1}}
	if c.ApprovalVersionID != versionID {
		set["approvalVersionId"] = versionID
		update["$unset"] = bson.M{"approvedAt": ""}
	}
	// This write contends with any concurrent reservation of the same piece.
	_, err := s.collection("content").UpdateOne(ctx, scoped(a, c.ID), update)
	return err
}
