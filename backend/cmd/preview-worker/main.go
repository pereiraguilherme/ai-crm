package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/media"
	"ai-crm/backend/internal/workspace"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := identity.Connect()
	if err != nil {
		log.Fatal("invalid worker database configuration")
	}
	bindings, err := workspace.DriveBindings()
	if err != nil {
		log.Fatal(err)
	}

	var drive *media.Drive
	if len(bindings) > 0 {
		drive, err = media.NewDrive(ctx)
		if err != nil {
			log.Fatal("worker could not load its Google Drive identity")
		}
	}
	storage, err := media.NewStorage(os.Getenv("PREVIEW_STORAGE_ENDPOINT"), os.Getenv("PREVIEW_STORAGE_BUCKET"),
		os.Getenv("PREVIEW_STORAGE_ACCESS_KEY"), os.Getenv("PREVIEW_STORAGE_SECRET_KEY"))
	if err != nil {
		log.Fatal("invalid private preview storage configuration")
	}
	if err := initializeStorage(ctx, storage); err != nil {
		if ctx.Err() != nil {
			return
		}
		log.Fatal("worker could not initialize its private preview bucket")
	}

	router := http.NewServeMux()
	router.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		check, done := context.WithTimeout(r.Context(), 2*time.Second)
		defer done()
		if store.Ready(check) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	health := &http.Server{Addr: ":8081", Handler: router, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := health.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print("preview worker readiness server stopped")
			stop()
		}
	}()
	workspace.RunPreviewWorker(ctx, store, drive, storage, bindings)
	shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	_ = health.Shutdown(shutdown)
	_ = store.Disconnect(shutdown)
}

func initializeStorage(ctx context.Context, storage *media.Storage) error {
	startup, done := context.WithTimeout(ctx, 60*time.Second)
	defer done()
	for {
		attempt, cancel := context.WithTimeout(startup, 5*time.Second)
		err := storage.Ensure(attempt)
		cancel()
		if err == nil {
			return nil
		}
		select {
		case <-startup.Done():
			return startup.Err()
		case <-time.After(time.Second):
		}
	}
}
