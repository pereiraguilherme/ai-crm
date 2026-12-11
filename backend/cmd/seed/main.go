package main

import (
	"context"
	"log"
	"os"
	"time"

	"ai-crm/backend/internal/identity"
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
	if err := store.Seed(ctx, os.Getenv("AUTH0_ISSUER")); err != nil {
		log.Fatal(err)
	}
	log.Print("Demo agency identities are ready")
}
