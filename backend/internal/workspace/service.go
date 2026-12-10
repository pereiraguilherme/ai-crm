package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"ai-crm/backend/internal/identity"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type actor = identity.Membership

type service struct {
	store         *identity.Store
	driveBindings map[string]string
	reviewAccess  *reviewAccess
}

type problem struct {
	status int
	code   string
	fields map[string]any
}

func (p *problem) Error() string { return p.code }

var (
	badInput  = &problem{status: 400, code: "invalid_input"}
	forbidden = &problem{status: 403, code: "forbidden"}
	notFound  = &problem{status: 404, code: "not_found"}
	keyClash  = &problem{status: 409, code: "idempotency_conflict"}
)

type action func(context.Context, *http.Request, actor) (any, error)
type authorize func(context.Context, *http.Request, actor) error

type mutation struct {
	value  any
	record string
	id     string
	fields []string
	parent string
}

type authorizeFields func(actor, map[string]json.RawMessage) error

type change func(context.Context, *http.Request, actor, map[string]json.RawMessage) (mutation, error)

func EnsureIndexes(ctx context.Context, db *mongo.Database) error {
	for _, entry := range []struct {
		name   string
		keys   bson.D
		unique bool
	}{
		{"writes", bson.D{{Key: "agencyId", Value: 1}, {Key: "actorId", Value: 1}, {Key: "key", Value: 1}}, true},
		{"briefs", bson.D{{Key: "agencyId", Value: 1}, {Key: "clientId", Value: 1}}, true},
		{"brief_revisions", bson.D{{Key: "agencyId", Value: 1}, {Key: "clientId", Value: 1}, {Key: "number", Value: 1}}, true},
		{"tasks", bson.D{{Key: "agencyId", Value: 1}, {Key: "assigneeId", Value: 1}, {Key: "clientId", Value: 1}}, false},
		{"tasks", bson.D{{Key: "agencyId", Value: 1}, {Key: "assigneeId", Value: 1}, {Key: "contentIds", Value: 1}}, false},
		{"content", bson.D{{Key: "agencyId", Value: 1}, {Key: "clientId", Value: 1}}, false},
		{"tasks", bson.D{{Key: "agencyId", Value: 1}, {Key: "dueAt", Value: 1}}, false},
		{"tasks", bson.D{{Key: "agencyId", Value: 1}, {Key: "completedAt", Value: 1}}, false},
		{"content", bson.D{{Key: "agencyId", Value: 1}, {Key: "approvalDueAt", Value: 1}}, false},
		{"content", bson.D{{Key: "agencyId", Value: 1}, {Key: "approvedAt", Value: 1}}, false},
		{"content", bson.D{{Key: "agencyId", Value: 1}, {Key: "publishingDueAt", Value: 1}}, false},
		{"content", bson.D{{Key: "agencyId", Value: 1}, {Key: "publishedAt", Value: 1}}, false},
		{"preparations", bson.D{{Key: "status", Value: 1}, {Key: "availableAt", Value: 1}, {Key: "leaseUntil", Value: 1}}, false},
		{"preparations", bson.D{{Key: "status", Value: 1}, {Key: "expiresAt", Value: 1}, {Key: "retainedUntil", Value: 1}}, false},
		{"reviews", bson.D{{Key: "agencyId", Value: 1}, {Key: "clientId", Value: 1}}, false},
		{"review_decisions", bson.D{{Key: "reviewId", Value: 1}, {Key: "contentId", Value: 1}}, true},
		{"preview_objects", bson.D{{Key: "preparationId", Value: 1}}, false},
		{"content_versions", bson.D{{Key: "agencyId", Value: 1}, {Key: "contentId", Value: 1}}, false},
		{"task_comments", bson.D{{Key: "agencyId", Value: 1}, {Key: "taskId", Value: 1}}, false},
		{"audit", bson.D{{Key: "agencyId", Value: 1}, {Key: "recordType", Value: 1}, {Key: "recordId", Value: 1}}, false},
	} {
		_, err := db.Collection(entry.name).Indexes().CreateOne(ctx, mongo.IndexModel{
			Keys: entry.keys, Options: options.Index().SetUnique(entry.unique),
		})
		if err != nil {
			return fmt.Errorf("initialize %s index: %w", entry.name, err)
		}
	}
	_, err := db.Collection("preview_objects").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "orphaned", Value: 1}}, Options: options.Index().SetSparse(true),
	})
	if err != nil {
		return err
	}
	_, err = db.Collection("review_sessions").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0),
	})
	return err
}

func (s service) collection(name string) *mongo.Collection {
	return s.store.Database.Collection(name)
}

func id() string { return bson.NewObjectID().Hex() }

func scoped(a actor, recordID string) bson.M {
	return bson.M{"agencyId": a.AgencyID, "_id": recordID}
}

func manager(_ context.Context, _ *http.Request, a actor) error {
	if a.Role != "manager" {
		return forbidden
	}
	return nil
}

func (s service) read(handle action) func(http.ResponseWriter, *http.Request, actor) {
	return func(w http.ResponseWriter, r *http.Request, a actor) {
		value, err := handle(r.Context(), r, a)
		if err != nil {
			respondError(w, err)
			return
		}
		respond(w, 200, value)
	}
}

type storedWrite struct {
	Hash   string `bson:"hash"`
	Result []byte `bson:"result"`
}

func (s service) write(status int, check authorize, update change, validate ...authorizeFields) func(http.ResponseWriter, *http.Request, actor) {
	return func(w http.ResponseWriter, r *http.Request, a actor) {
		ctx := r.Context()
		key := r.Header.Get("Idempotency-Key")
		if key == "" || len(key) > 128 || strings.TrimSpace(key) != key {
			respond(w, 400, map[string]string{"code": "invalid_idempotency_key"})
			return
		}
		fields, fingerprint, err := decodeMutation(w, r)
		if err != nil {
			respondError(w, err)
			return
		}
		for _, validateFields := range validate {
			if err := validateFields(a, fields); err != nil {
				respondError(w, err)
				return
			}
		}
		filter := bson.M{"agencyId": a.AgencyID, "actorId": a.UserID, "key": key}
		result, err := s.transact(ctx, func(tx context.Context) ([]byte, error) {
			if err := check(tx, r, a); err != nil {
				return nil, err
			}
			if previous, err := s.replay(tx, filter, fingerprint); !errors.Is(err, mongo.ErrNoDocuments) {
				return previous, err
			}
			record, err := update(tx, r, a, fields)
			if err != nil {
				return nil, err
			}
			body, err := json.Marshal(record.value)
			if err != nil {
				return nil, err
			}
			_, err = s.collection("audit").InsertOne(tx, bson.M{
				"_id": id(), "agencyId": a.AgencyID, "actorId": a.UserID,
				"entryPoint": "web", "operation": r.Method, "recordType": record.record,
				"recordId": record.id, "parentRecordId": record.parent, "changedFields": record.fields, "createdAt": time.Now().UTC(),
			})
			if err != nil {
				return nil, err
			}
			filter["hash"], filter["result"] = fingerprint, body
			_, err = s.collection("writes").InsertOne(tx, filter)
			delete(filter, "hash")
			delete(filter, "result")
			return body, err
		})
		if mongo.IsDuplicateKeyError(err) {
			if verified := check(ctx, r, a); verified != nil {
				err = verified
			} else if previous, replayErr := s.replay(ctx, filter, fingerprint); !errors.Is(replayErr, mongo.ErrNoDocuments) {
				result, err = previous, replayErr
			} else {
				err = &problem{status: 409, code: "write_conflict"}
			}
		}
		if err != nil {
			respondError(w, err)
			return
		}
		respond(w, status, json.RawMessage(result))
	}
}

func (s service) transact(ctx context.Context, operation func(context.Context) ([]byte, error)) ([]byte, error) {
	session, err := s.store.StartSession()
	if err != nil {
		return nil, err
	}
	defer session.EndSession(ctx)
	result, err := session.WithTransaction(ctx, func(tx context.Context) (any, error) {
		return operation(tx)
	})
	if err != nil {
		return nil, err
	}
	return result.([]byte), nil
}

func (s service) replay(ctx context.Context, filter bson.M, hash string) ([]byte, error) {
	var saved storedWrite
	err := s.collection("writes").FindOne(ctx, filter).Decode(&saved)
	if err != nil {
		return nil, err
	}
	if saved.Hash != hash {
		return nil, keyClash
	}
	return saved.Result, nil
}

func decodeMutation(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, string, error) {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.UseNumber()
	var raw any
	if err := d.Decode(&raw); err != nil || d.Decode(new(any)) != io.EOF {
		return nil, "", badInput
	}
	mapped, ok := raw.(map[string]any)
	if !ok {
		return nil, "", badInput
	}
	payload, err := json.Marshal(mapped)
	if err != nil {
		return nil, "", err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, "", err
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\n%s\n", r.Method, r.URL.Path)
	_, _ = sum.Write(payload)
	return fields, fmt.Sprintf("%x", sum.Sum(nil)), nil
}

func decodeFields(fields map[string]json.RawMessage, destination any) error {
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return badInput
	}
	return nil
}

func keys(fields map[string]json.RawMessage) []string {
	list := make([]string, 0, len(fields))
	for field := range fields {
		if field != "version" {
			list = append(list, field)
		}
	}
	sort.Strings(list)
	return list
}

func versionError(expected, actual int) error {
	if expected == actual {
		return nil
	}
	return &problem{status: 409, code: "version_conflict", fields: map[string]any{"currentVersion": actual}}
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func respondError(w http.ResponseWriter, err error) {
	var p *problem
	if errors.Is(err, mongo.ErrNoDocuments) {
		p = notFound
	} else if !errors.As(err, &p) {
		p = &problem{status: 503, code: "operation_unavailable"}
	}
	body := map[string]any{"code": p.code}
	for key, value := range p.fields {
		body[key] = value
	}
	respond(w, p.status, body)
}
