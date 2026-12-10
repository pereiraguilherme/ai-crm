package workspace

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// SeedDemo populates the local demo workspace once and preserves subsequent edits.
func SeedDemo(ctx context.Context, db *mongo.Database, now time.Time) error {
	const agency = "demo-agency"
	const managerID = "demo-manager"
	const contributorID = "demo-contributor"
	fixtureID := func(number int) string { return fmt.Sprintf("d3a00000000000000000%04x", number) }
	now = now.UTC().Truncate(time.Minute)
	yesterday := now.AddDate(0, 0, -1)
	recent := now.Add(-15 * time.Minute)
	tomorrow := now.AddDate(0, 0, 1)
	nextWeek := now.AddDate(0, 0, 7)

	session, err := db.Client().StartSession()
	if err != nil {
		return err
	}
	defer session.EndSession(ctx)
	_, err = session.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		put := func(collection, id string, record any) error {
			_, err := db.Collection(collection).UpdateOne(ctx, bson.M{"_id": id, "agencyId": agency},
				bson.M{"$setOnInsert": record}, options.UpdateOne().SetUpsert(true))
			if err != nil {
				return fmt.Errorf("seed %s record %s: %w", collection, id, err)
			}
			return nil
		}
		first, second := fixtureID(1), fixtureID(2)
		for _, c := range []client{
			{ID: first, AgencyID: agency, Name: "Cedar Coffee", Details: "Neighborhood coffee roaster", Visual: "Forest green, oat, and warm daylight", Version: 1},
			{ID: second, AgencyID: agency, Name: "Northline Studio", Details: "Independent ceramics studio", Visual: "Clay red, soft gray, and neutral backgrounds", Version: 1},
		} {
			if err := put("clients", c.ID, c); err != nil {
				return nil, err
			}
		}
		briefID, revisionID := fixtureID(3), fixtureID(4)
		if err := put("briefs", briefID, brief{ID: briefID, AgencyID: agency, ClientID: first, Current: revisionID, Version: 1}); err != nil {
			return nil, err
		}
		if err := put("brief_revisions", revisionID, revision{
			ID: revisionID, AgencyID: agency, ClientID: first, BriefID: briefID, Number: 1,
			Body:     "Introduce the seasonal blend, highlight its origin, and invite people to visit the shop.",
			AuthorID: managerID, CreatedAt: yesterday,
		}); err != nil {
			return nil, err
		}

		for index, fixture := range []struct {
			client, title, stage string
			approval, publishing time.Time
			approved, published  *time.Time
		}{
			{first, "Seasonal coffee launch", "published", yesterday, now, &yesterday, &now},
			{first, "Coffee tasting carousel", "in_review", tomorrow, nextWeek, nil, nil},
			{second, "Kiln studio tour", "draft", yesterday, tomorrow, nil, nil},
			{second, "Glaze color guide", "scheduled", yesterday, nextWeek, &recent, nil},
		} {
			piece := content{
				ID: fixtureID(10 + index), AgencyID: agency, ClientID: fixture.client, Stage: fixture.stage, Version: 1,
				ApprovalDueAt: fixture.approval, PublishingDueAt: fixture.publishing, ApprovedAt: fixture.approved, PublishedAt: fixture.published,
				Creative: Creative{Title: fixture.title, Layout: "feed", AspectRatio: "4:5", Media: []mediaSource{}},
			}
			if fixture.approved != nil {
				versionID, reviewID, decisionID := fixtureID(20+index), fixtureID(30+index), fixtureID(40+index)
				piece.SubmittedVersionID, piece.ApprovalVersionID = versionID, versionID
				v := contentVersion{ID: versionID, AgencyID: agency, ContentID: piece.ID,
					AuthorID: contributorID, CreatedAt: fixture.approved.Add(-time.Hour), Creative: piece.Creative}
				if err := put("content_versions", v.ID, v); err != nil {
					return nil, err
				}
				link := review{ID: reviewID, AgencyID: agency, ClientID: fixture.client, ManagerID: managerID,
					CreatedAt: fixture.approved.Add(-8 * time.Minute), ExpiresAt: fixture.approved.Add(2 * time.Minute),
					Pieces: []reviewPiece{{ContentID: piece.ID, VersionID: versionID, Creative: piece.Creative}}}
				if err := put("reviews", link.ID, link); err != nil {
					return nil, err
				}
				d := reviewDecision{ID: decisionID, ReviewID: reviewID, AgencyID: agency, ContentID: piece.ID,
					VersionID: versionID, Outcome: "approved", CreatedAt: *fixture.approved}
				if err := put("review_decisions", d.ID, d); err != nil {
					return nil, err
				}
			}
			if err := put("content", piece.ID, piece); err != nil {
				return nil, err
			}
		}
		for _, t := range []task{
			{ID: fixtureID(50), ClientID: first, Title: "Draft coffee launch caption", Status: "done", DueAt: &yesterday, CompletedAt: &yesterday, BriefRevisionID: revisionID, ContentIDs: []string{fixtureID(10)}},
			{ID: fixtureID(51), ClientID: first, Title: "Select tasting photos", Status: "in_progress", DueAt: &tomorrow, BriefRevisionID: revisionID, ContentIDs: []string{fixtureID(11)}},
			{ID: fixtureID(52), ClientID: second, Title: "Outline kiln tour", Status: "todo", DueAt: &tomorrow, ContentIDs: []string{fixtureID(12)}},
			{ID: fixtureID(53), ClientID: second, Title: "Draft glaze descriptions", Status: "backlog", ContentIDs: []string{fixtureID(13)}},
		} {
			t.AgencyID, t.AssigneeID, t.Kind, t.Version = agency, contributorID, "customer", 1
			t.Links = []string{}
			if err := put("tasks", t.ID, t); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}
