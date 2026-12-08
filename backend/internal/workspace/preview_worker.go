package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/media"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	previewLease       = 90 * time.Second
	previewRenew       = 30 * time.Second
	previewMaxAttempts = 3
)

type driveReader interface {
	Inspect(context.Context, string, string, string) (media.DriveFile, error)
	Download(context.Context, media.DriveFile, io.Writer, int64) (int64, error)
}

type privatePreviewStorage interface {
	Put(context.Context, string, string, io.ReadSeeker, int64) error
	Delete(context.Context, string) error
}

type previewWorker struct {
	service
	drive   driveReader
	storage privatePreviewStorage
}

func RunPreviewWorker(ctx context.Context, store *identity.Store, drive *media.Drive, storage *media.Storage, bindings map[string]string) {
	worker := previewWorker{service: service{store: store, driveBindings: bindings}, storage: storage}
	if drive != nil {
		worker.drive = drive
	}

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		worked, err := worker.next(ctx)
		if err != nil && ctx.Err() == nil {
			log.Print("preview worker could not finish a cycle")
		}
		if !worked || err != nil {
			select {
			case <-ctx.Done():
			case <-ticker.C:
			}
		}
	}
}

func (w previewWorker) next(ctx context.Context) (bool, error) {
	swept, err := w.sweepOrphan(ctx)
	if err != nil {
		return false, err
	}

	now := time.Now().UTC()
	// Clean expired copies before taking another conversion job.
	p, err := w.claim(ctx, "cleaning", bson.M{
		"$or": bson.A{
			bson.M{"status": bson.M{"$in": bson.A{"ready", "partial", "failed"}}, "expiresAt": bson.M{"$lte": now}, "$or": bson.A{
				bson.M{"retainedUntil": bson.M{"$exists": false}}, bson.M{"retainedUntil": bson.M{"$lte": now}},
			}},
			bson.M{"status": "cleaning", "leaseUntil": bson.M{"$lte": now}},
		},
	}, false)
	if err == nil {
		return true, w.withLease(ctx, p, w.cleanup)
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return false, err
	}

	p, err = w.claim(ctx, "preparing", bson.M{
		"$or": bson.A{
			bson.M{"status": "queued", "availableAt": bson.M{"$lte": now}},
			bson.M{"status": "preparing", "leaseUntil": bson.M{"$lte": now}},
		},
	}, true)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return swept, nil
	}
	if err != nil {
		return false, err
	}
	return true, w.withLease(ctx, p, w.prepare)
}

func (w previewWorker) sweepOrphan(ctx context.Context) (bool, error) {
	var orphan struct {
		Key string `bson:"_id"`
	}
	filter := bson.M{"orphaned": true, "$or": bson.A{
		bson.M{"cleanupAfter": bson.M{"$exists": false}},
		bson.M{"cleanupAfter": bson.M{"$lte": time.Now().UTC()}},
	}}
	err := w.collection("preview_objects").FindOne(ctx, filter).Decode(&orphan)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	filter = bson.M{"_id": orphan.Key, "orphaned": true}
	deleteCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.storage.Delete(deleteCtx, orphan.Key); err != nil {
		_, err = w.collection("preview_objects").UpdateOne(ctx, filter,
			bson.M{"$set": bson.M{"cleanupAfter": time.Now().UTC().Add(time.Minute)}})
		return false, err
	}
	_, err = w.collection("preview_objects").DeleteOne(ctx, filter)
	return true, err
}

func (w previewWorker) claim(ctx context.Context, status string, filter bson.M, count bool) (preparation, error) {
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	update := bson.M{"$set": bson.M{"status": status, "leaseId": id(), "leaseUntil": time.Now().UTC().Add(previewLease)}}
	if count {
		update["$inc"] = bson.M{"attempts": 1}
	}
	var p preparation
	err := w.collection("preparations").FindOneAndUpdate(deadline, filter, update,
		options.FindOneAndUpdate().SetSort(bson.D{{Key: "createdAt", Value: 1}}).SetReturnDocument(options.After)).Decode(&p)
	return p, err
}

func leaseFilter(p preparation) bson.M {
	return bson.M{"_id": p.ID, "agencyId": p.AgencyID, "status": p.Status, "leaseId": p.LeaseID,
		"leaseUntil": bson.M{"$gt": time.Now().UTC()}}
}

func (w previewWorker) withLease(ctx context.Context, p preparation, work func(context.Context, preparation) error) error {
	active, cancel := context.WithTimeout(ctx, 20*time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(previewRenew)
		defer ticker.Stop()
		for {
			select {
			case <-active.Done():
				return
			case <-ticker.C:
				renew, cancelRenew := context.WithTimeout(active, 5*time.Second)
				result, err := w.collection("preparations").UpdateOne(renew, leaseFilter(p),
					bson.M{"$set": bson.M{"leaseUntil": time.Now().UTC().Add(previewLease)}})
				cancelRenew()
				if err != nil || result.MatchedCount != 1 {
					cancel()
					return
				}
			}
		}
	}()
	err := work(active, p)
	cancel()
	<-done
	return err
}

func (w previewWorker) cleanup(ctx context.Context, p preparation) error {
	objects, err := w.collection("preview_objects").Find(ctx, bson.M{"preparationId": p.ID})
	if err != nil {
		return err
	}
	defer objects.Close(ctx)
	for objects.Next(ctx) {
		var object struct {
			Key string `bson:"_id"`
		}
		if err := objects.Decode(&object); err != nil {
			return err
		}
		if err := w.storage.Delete(ctx, object.Key); err != nil {
			return err
		}
		if _, err := w.collection("preview_objects").DeleteOne(ctx, bson.M{"_id": object.Key, "preparationId": p.ID}); err != nil {
			return err
		}
	}
	if err := objects.Err(); err != nil {
		return err
	}
	return w.finish(ctx, p, bson.M{"status": "expired"})
}

func (w previewWorker) finish(ctx context.Context, p preparation, fields bson.M) error {
	result, err := w.collection("preparations").UpdateOne(ctx, leaseFilter(p),
		bson.M{"$set": fields, "$unset": bson.M{"leaseId": "", "leaseUntil": ""}})
	if err == nil && result.MatchedCount != 1 {
		return errors.New("preview lease is no longer active")
	}
	return err
}

func (w previewWorker) prepare(ctx context.Context, p preparation) error {
	if p.Attempts > previewMaxAttempts {
		for i := range p.Pieces {
			p.Pieces[i].Status, p.Pieces[i].ErrorCode = "failed", "preview_retries_exhausted"
		}
		return w.finishPreparation(ctx, p, "failed")
	}

	remaining := previewMaxBatch
	ready := 0
	var retry bool
	for i, piece := range p.Pieces {
		prepared, err := w.preparePiece(ctx, p, piece, remaining)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		remaining -= prepared.SourceBytes
		if err != nil {
			var known *media.Error
			if errors.As(err, &known) {
				prepared.ErrorCode = known.Code
				retry = retry || known.Retryable
			} else {
				prepared.ErrorCode = "preview_preparation_failed"
				retry = true
			}
			prepared.Status = "failed"
			prepared.Assets = nil
		} else {
			ready++
			prepared.Status = "ready"
		}
		p.Pieces[i] = prepared
	}
	if retry && p.Attempts < previewMaxAttempts {
		return w.finish(ctx, p, bson.M{"status": "queued", "availableAt": time.Now().UTC().Add(time.Duration(p.Attempts) * 5 * time.Second)})
	}
	status := "ready"
	if ready == 0 {
		status = "failed"
	} else if ready != len(p.Pieces) {
		status = "partial"
	}
	return w.finishPreparation(ctx, p, status)
}

func (w previewWorker) finishPreparation(ctx context.Context, p preparation, status string) error {
	return w.finish(ctx, p, bson.M{"status": status, "pieces": p.Pieces, "expiresAt": time.Now().UTC().Add(preparationWindow)})
}

func (w previewWorker) preparePiece(ctx context.Context, p preparation, piece preparedPiece, remaining int64) (preparedPiece, error) {
	driveID := w.driveBindings[p.AgencyID]
	if w.drive == nil || driveID == "" {
		return piece, &media.Error{Code: "shared_drive_unconfigured"}
	}
	var version contentVersion
	err := w.collection("content_versions").FindOne(ctx, bson.M{
		"agencyId": p.AgencyID, "_id": piece.VersionID, "contentId": piece.ContentID,
	}).Decode(&version)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return piece, &media.Error{Code: "submitted_version_unavailable"}
	}
	if err != nil {
		return piece, err
	}
	dir, err := os.MkdirTemp("", "agency-preview-")
	if err != nil {
		return piece, err
	}
	defer os.RemoveAll(dir)
	for i, source := range version.Creative.Media {
		piece.FailedSourceIndex, piece.FailedSourceName = i+1, source.Name
		limit := min(previewMaxFile, remaining-piece.SourceBytes)
		if limit < 1 {
			return piece, &media.Error{Code: "review_size_limit"}
		}
		file, err := w.drive.Inspect(ctx, driveID, source.DriveFileID, source.DriveVersion)
		if err != nil {
			return piece, err
		}
		switch file.MIME {
		case "image/jpeg", "image/png", "image/webp", "video/mp4", "video/quicktime":
		default:
			return piece, &media.Error{Code: "unsupported_media"}
		}
		if file.Size > limit {
			if file.Size > previewMaxFile {
				return piece, &media.Error{Code: "file_size_limit"}
			}
			return piece, &media.Error{Code: "review_size_limit"}
		}
		asset, bytes, err := w.prepareAsset(ctx, p, piece, dir, file, limit, i)
		piece.SourceBytes += bytes
		if err != nil {
			return piece, err
		}
		piece.Assets = append(piece.Assets, asset)
	}
	piece.FailedSourceIndex, piece.FailedSourceName = 0, ""
	return piece, nil
}

func (w previewWorker) prepareAsset(ctx context.Context, p preparation, piece preparedPiece, dir string, metadata media.DriveFile, limit int64, i int) (preparedAsset, int64, error) {
	source := filepath.Join(dir, "source")
	target := filepath.Join(dir, "preview.mp4")
	defer os.Remove(source)
	defer os.Remove(target)
	output, err := os.Create(source)
	if err != nil {
		return preparedAsset{}, 0, err
	}
	bytes, downloadErr := w.drive.Download(ctx, metadata, output, limit)
	closeErr := output.Close()
	if downloadErr != nil {
		var known *media.Error
		if errors.As(downloadErr, &known) && known.Code == "drive_size_limit" {
			code := "file_size_limit"
			if limit < previewMaxFile {
				code = "review_size_limit"
			}
			return preparedAsset{}, bytes, &media.Error{Code: code}
		}
		return preparedAsset{}, bytes, downloadErr
	}
	if closeErr != nil {
		return preparedAsset{}, bytes, closeErr
	}
	preview, err := media.MakePreview(ctx, source, target, metadata.MIME, previewMaxFile)
	if err != nil {
		return preparedAsset{}, bytes, &media.Error{Code: "preview_conversion_failed"}
	}
	prefix := fmt.Sprintf("previews/%s/%s/%s/%s/%d", p.AgencyID, p.ID, p.LeaseID, piece.VersionID, i)
	if preview.Path != source {
		if err := w.upload(ctx, p, prefix+"/source", source, metadata.MIME, bytes); err != nil {
			return preparedAsset{}, bytes, err
		}
	}
	key := prefix + "/playable"
	if err := w.upload(ctx, p, key, preview.Path, preview.MIME, preview.Size); err != nil {
		return preparedAsset{}, bytes, err
	}
	return preparedAsset{key, preview.MIME, preview.Size}, bytes, nil
}

func (w previewWorker) upload(ctx context.Context, p preparation, key, path, mime string, size int64) error {
	// Touch the lease in the same transaction as the tracking row so expiry
	// and cleanup cannot race with registration of a new upload.
	_, err := w.transact(ctx, func(tx context.Context) ([]byte, error) {
		result, err := w.collection("preparations").UpdateOne(tx, leaseFilter(p),
			bson.M{"$inc": bson.M{"uploadRegistrations": 1}})
		if err != nil {
			return nil, err
		}
		if result.MatchedCount != 1 {
			return nil, errors.New("preview lease is no longer active")
		}
		_, err = w.collection("preview_objects").InsertOne(tx, bson.M{"_id": key, "preparationId": p.ID})
		return nil, err
	})
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	putErr := w.storage.Put(ctx, key, mime, file, size)
	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := w.collection("preparations").FindOne(check, leaseFilter(p)).Err(); err != nil {
		// Queue deletion independently of the preparation, which may already
		// have been cleaned while an upload was in flight.
		_, trackErr := w.collection("preview_objects").UpdateByID(check, key,
			bson.M{"$set": bson.M{"preparationId": p.ID, "orphaned": true}},
			options.UpdateOne().SetUpsert(true))
		return errors.Join(err, putErr, trackErr)
	}
	return putErr
}
