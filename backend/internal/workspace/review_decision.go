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

type customerDecisionInput struct {
	Outcome  string `json:"outcome"`
	Feedback string `json:"feedback"`
}

func (s service) customerDecision(w http.ResponseWriter, r *http.Request, link review) {
	fields, _, err := decodeMutation(w, r)
	if err != nil {
		respondError(w, err)
		return
	}
	var input customerDecisionInput
	if err := decodeContent(fields, &input); err != nil || (input.Outcome != "approved" && input.Outcome != "changes_requested") {
		respondError(w, badInput)
		return
	}

	contentID := r.PathValue("contentId")
	result, err := s.transact(r.Context(), func(tx context.Context) ([]byte, error) {
		now := time.Now().UTC().Truncate(time.Millisecond)
		filter := activeReviewFilter(link.ID, now)
		filter["agencyId"] = link.AgencyID
		// Replacement writes the same review document, so the validity check
		// and the decision (including a replay) are ordered against replacement.
		var current review
		err := s.collection("reviews").FindOneAndUpdate(tx, filter,
			bson.M{"$inc": bson.M{"decisionRevision": 1}}).Decode(&current)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, reviewExpired
		}
		if err != nil {
			return nil, err
		}
		for _, piece := range current.Pieces {
			if piece.ContentID == contentID {
				return s.saveCustomerDecision(tx, current, piece, input, now)
			}
		}
		return nil, notFound
	})
	if err != nil {
		respondError(w, err)
		return
	}
	respond(w, http.StatusOK, json.RawMessage(result))
}

func (s service) saveCustomerDecision(ctx context.Context, link review, piece reviewPiece, input customerDecisionInput, now time.Time) ([]byte, error) {
	var saved reviewDecision
	err := s.collection("review_decisions").FindOne(ctx, bson.M{
		"agencyId": link.AgencyID, "reviewId": link.ID, "contentId": piece.ContentID,
	}).Decode(&saved)
	if err == nil {
		if saved.Outcome != input.Outcome || saved.Feedback != input.Feedback {
			return nil, keyClash
		}
		return json.Marshal(saved)
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, err
	}

	filter := scoped(actor{AgencyID: link.AgencyID}, piece.ContentID)
	filter["clientId"] = link.ClientID
	filter["reviewId"] = link.ID
	var c content
	if err := s.collection("content").FindOne(ctx, filter).Decode(&c); err != nil {
		return nil, err
	}
	set := bson.M{"stage": input.Outcome}
	update := bson.M{"$set": set, "$inc": bson.M{"version": 1}}
	// A review of an older version still moves the card. The approval
	// milestone belongs to the version selected by review activation.
	if c.ApprovalVersionID == piece.VersionID {
		if input.Outcome == "approved" {
			set["approvedAt"] = now
		} else {
			update["$unset"] = bson.M{"approvedAt": ""}
		}
	}
	if _, err := s.collection("content").UpdateOne(ctx, filter, update); err != nil {
		return nil, err
	}

	decision := reviewDecision{
		ID: id(), ReviewID: link.ID, AgencyID: link.AgencyID, ContentID: piece.ContentID,
		VersionID: piece.VersionID, Outcome: input.Outcome, Feedback: input.Feedback, CreatedAt: now,
	}
	if _, err := s.collection("review_decisions").InsertOne(ctx, decision); err != nil {
		return nil, err
	}
	if input.Outcome == "changes_requested" {
		if _, err := s.collection("tasks").InsertOne(ctx, bson.M{
			"_id": id(), "agencyId": link.AgencyID, "clientId": link.ClientID, "assigneeId": link.ManagerID,
			"title": "Review requested changes: " + piece.Creative.Title, "instructions": input.Feedback,
			"links": []string{}, "status": "backlog", "kind": "customer", "dueAt": nil, "version": 1,
			"contentIds": []string{piece.ContentID}, "reviewVersionId": piece.VersionID,
			"reviewDecisionId": decision.ID, "reviewFeedback": input.Feedback,
		}); err != nil {
			return nil, err
		}
	}
	if _, err := s.collection("audit").InsertOne(ctx, bson.M{
		"_id": id(), "agencyId": link.AgencyID, "actorId": link.ID, "entryPoint": "customer",
		"operation": http.MethodPost, "recordType": "review_decision", "recordId": decision.ID,
		"parentRecordId": piece.ContentID, "changedFields": []string{"outcome", "feedback"}, "createdAt": now,
	}); err != nil {
		return nil, err
	}
	return json.Marshal(decision)
}
