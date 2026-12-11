package main

import (
	"context"
	"log"
	"os"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/workspace"
)

func main() {
	store, err := identity.Connect()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := store.EnsureIndexes(ctx); err != nil {
		log.Fatal(err)
	}
	if os.Getenv("DEV_AUTH") != "true" {
		if err := store.Seed(ctx, os.Getenv("AUTH0_ISSUER")); err != nil {
			log.Fatal(err)
		}
	}
	if err := workspace.EnsureIndexes(ctx, store.Database); err != nil {
		log.Fatal(err)
	}
	if err := workspace.SeedDemo(ctx, store.Database, time.Now()); err != nil {
		log.Fatal(err)
	}
	log.Print("Demo agency identities and workspace records are ready")
}
