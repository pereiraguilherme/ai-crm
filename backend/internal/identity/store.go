package identity

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Store struct {
	*mongo.Client
	Database *mongo.Database
}

type Membership struct {
	UserID   string `bson:"userId" json:"userId"`
	AgencyID string `bson:"agencyId" json:"agencyId"`
	Role     string `bson:"role" json:"role"`
	Active   bool   `bson:"active" json:"-"`
}

func Connect() (*Store, error) {
	uri := os.Getenv("MONGO_URI")
	name := os.Getenv("MONGO_DATABASE")
	if uri == "" || name == "" {
		return nil, fmt.Errorf("MONGO_URI and MONGO_DATABASE are required")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return nil, err
	}
	return &Store{Client: client, Database: client.Database(name)}, nil
}

const (
	staffIdentityIndex = "issuer_1_subject_1"
	staffUserIndex     = "userId_1"
)

func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := s.Database.Collection("staff").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "issuer", Value: 1}, {Key: "subject", Value: 1}},
			Options: options.Index().SetName(staffIdentityIndex).SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "userId", Value: 1}},
			Options: options.Index().SetName(staffUserIndex).SetUnique(true),
		},
	})
	return err
}

func (s *Store) Ready(ctx context.Context) error {
	var replica struct {
		SetName  string `bson:"setName"`
		Writable bool   `bson:"isWritablePrimary"`
	}
	err := s.Database.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&replica)
	if err != nil {
		return err
	}
	if replica.SetName == "" || !replica.Writable {
		return fmt.Errorf("MongoDB replica primary is unavailable")
	}
	indexes, err := s.Database.Collection("staff").Indexes().ListSpecifications(ctx)
	if err != nil {
		return err
	}
	required := map[string]bool{staffIdentityIndex: false, staffUserIndex: false}
	for _, index := range indexes {
		if _, ok := required[index.Name]; ok && index.Unique != nil && *index.Unique {
			required[index.Name] = true
		}
	}
	for name, present := range required {
		if !present {
			return fmt.Errorf("required unique staff index %s is unavailable", name)
		}
	}
	return nil
}

func (s *Store) Membership(ctx context.Context, issuer, subject string) (Membership, error) {
	var membership Membership
	err := s.Database.Collection("staff").FindOne(ctx, bson.M{
		"issuer": issuer, "subject": subject, "active": true,
	}).Decode(&membership)
	return membership, err
}

func (s *Store) Seed(ctx context.Context, issuer string) error {
	fixtures := []struct {
		membership Membership
		subject    string
	}{
		{Membership{"demo-manager", "demo-agency", "manager", true}, os.Getenv("DEMO_MANAGER_SUB")},
		{Membership{"demo-contributor", "demo-agency", "contributor", true}, os.Getenv("DEMO_CONTRIBUTOR_SUB")},
		{Membership{"demo-other-manager", "demo-other-agency", "manager", true}, os.Getenv("DEMO_OTHER_MANAGER_SUB")},
	}
	if issuer == "" {
		return fmt.Errorf("AUTH0_ISSUER is required to seed identities")
	}
	subjects := make(map[string]bool)
	for _, f := range fixtures {
		if strings.TrimSpace(f.subject) == "" || strings.TrimSpace(f.subject) != f.subject || subjects[f.subject] {
			return fmt.Errorf("seed requires three distinct, nonempty, trimmed subjects")
		}
		subjects[f.subject] = true
	}

	session, err := s.StartSession()
	if err != nil {
		return err
	}
	defer session.EndSession(ctx)
	_, err = session.WithTransaction(ctx, func(ctx context.Context) (any, error) {
		staff := s.Database.Collection("staff")
		agencies := s.Database.Collection("agencies")
		for _, f := range fixtures {
			m := f.membership
			_, err := staff.UpdateOne(ctx, bson.M{"_id": m.UserID, "issuer": issuer, "subject": f.subject, "agencyId": m.AgencyID},
				bson.M{"$setOnInsert": bson.M{"userId": m.UserID, "role": m.Role, "active": m.Active}},
				options.UpdateOne().SetUpsert(true))
			if err != nil {
				return nil, fmt.Errorf("seed staff fixture %s: %w", m.UserID, err)
			}
			_, err = agencies.UpdateOne(ctx, bson.M{"_id": m.AgencyID}, bson.M{"$setOnInsert": bson.M{"name": m.AgencyID}}, options.UpdateOne().SetUpsert(true))
			if err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}
