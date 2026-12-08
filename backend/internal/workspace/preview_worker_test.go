package workspace

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"os"
	"testing"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/media"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type previewTestDrive struct {
	content   []byte
	oversized map[string]int64
}

func (d previewTestDrive) Inspect(_ context.Context, drive, file, version string) (media.DriveFile, error) {
	size := int64(len(d.content))
	if oversized, ok := d.oversized[file]; ok {
		size = oversized
	}
	if drive != "drive-a" {
		return media.DriveFile{}, &media.Error{Code: "drive_scope"}
	}
	return media.DriveFile{ID: file, DriveID: drive, Version: version, MIME: "image/png", Size: size}, nil
}

func (d previewTestDrive) Download(_ context.Context, _ media.DriveFile, out io.Writer, _ int64) (int64, error) {
	n, err := out.Write(d.content)
	return int64(n), err
}

type previewTestStorage map[string][]byte

func (s previewTestStorage) Put(_ context.Context, key, _ string, body io.ReadSeeker, size int64) error {
	data, err := io.ReadAll(body)
	if err == nil && int64(len(data)) != size {
		return io.ErrUnexpectedEOF
	}
	s[key] = data
	return err
}

func (s previewTestStorage) Delete(_ context.Context, key string) error {
	if key == "retry-delete" {
		return io.ErrClosedPipe
	}
	delete(s, key)
	return nil
}

func TestPreviewWorkerLifecycle(t *testing.T) {
	uri := os.Getenv("MONGO_TEST_URI")
	if uri == "" {
		t.Skip("set MONGO_TEST_URI to run with a test replica set")
	}
	conn, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	db := conn.Database("preview_test_" + id())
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
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	drive := previewTestDrive{content: imageBytes.Bytes(), oversized: map[string]int64{"oversize": previewMaxFile + 1}}
	storage := previewTestStorage{}
	w := previewWorker{service: service{store: &identity.Store{Client: conn, Database: db}, driveBindings: map[string]string{"agency-a": "drive-a"}},
		drive: drive, storage: storage}
	for _, file := range []string{"inside", "oversize"} {
		v := contentVersion{ID: "version-" + file, AgencyID: "agency-a", ContentID: file,
			Creative: Creative{Media: []mediaSource{{DriveFileID: file, DriveVersion: "1"}}}}
		if _, err := db.Collection("content_versions").InsertOne(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	p := preparation{ID: "prep", AgencyID: "agency-a", Status: "queued", CreatedAt: now, AvailableAt: now, Pieces: []preparedPiece{
		{ContentID: "inside", VersionID: "version-inside", Status: "pending"},
		{ContentID: "oversize", VersionID: "version-oversize", Status: "pending"},
	}}
	if _, err := db.Collection("preparations").InsertOne(ctx, p); err != nil {
		t.Fatal(err)
	}
	step := func(want bool) {
		t.Helper()
		worked, err := w.next(ctx)
		if err != nil || worked != want {
			t.Fatalf("worker step = %t, %v, want %t", worked, err, want)
		}
	}
	load := func() preparation {
		t.Helper()
		var got preparation
		if err := db.Collection("preparations").FindOne(ctx, bson.M{"_id": p.ID}).Decode(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	set := func(values bson.M) {
		t.Helper()
		if _, err := db.Collection("preparations").UpdateByID(ctx, p.ID, bson.M{"$set": values}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Collection("preview_objects").InsertOne(ctx, bson.M{"_id": "retry-delete", "preparationId": "old", "orphaned": true}); err != nil {
		t.Fatal(err)
	}
	step(true)
	if err := db.Collection("preview_objects").FindOne(ctx, bson.M{"_id": "retry-delete", "cleanupAfter": bson.M{"$gt": now}}).Err(); err != nil {
		t.Fatalf("failed orphan cleanup did not get a retry time: %v", err)
	}
	got := load()
	if got.Status != "partial" || got.ExpiresAt == nil || !got.ExpiresAt.After(now.Add(14*time.Minute)) ||
		got.Pieces[0].Status != "ready" || len(got.Pieces[0].Assets) != 1 || got.Pieces[1].ErrorCode != "file_size_limit" || got.Pieces[1].FailedSourceIndex != 1 {
		t.Fatalf("unexpected preparation: %+v", got)
	}
	if !bytes.Equal(storage[got.Pieces[0].Assets[0].Key], imageBytes.Bytes()) {
		t.Fatal("private preview bytes differ")
	}

	set(bson.M{"expiresAt": now.Add(-time.Minute), "retainedUntil": now.Add(time.Minute)})
	step(false)
	if len(storage) != 1 {
		t.Fatal("cleanup deleted a retained object")
	}
	set(bson.M{"retainedUntil": now.Add(-time.Second)})
	step(true)
	if len(storage) != 0 || load().Status != "expired" {
		t.Fatal("expired preview was not cleaned")
	}

	set(bson.M{"status": "preparing", "leaseId": "stale", "leaseUntil": now.Add(-time.Second), "attempts": 1})
	old := load()
	if err := w.upload(ctx, old, "stale-object", "unused", "image/png", 0); err == nil {
		t.Fatal("stale lease registered an upload")
	}
	if _, err := db.Collection("preview_objects").InsertOne(ctx, bson.M{"_id": "late", "preparationId": p.ID, "orphaned": true}); err != nil {
		t.Fatal(err)
	}
	storage["late"] = []byte("late upload")
	step(true)
	if _, exists := storage["late"]; exists {
		t.Fatal("late object survived orphan cleanup")
	}
	if err := w.finish(ctx, old, bson.M{"status": "stale_attempt"}); err == nil {
		t.Fatal("stale worker updated a recovered preparation")
	}
	if load().Status != "partial" {
		t.Fatal("lease recovery did not prepare previews")
	}
}
