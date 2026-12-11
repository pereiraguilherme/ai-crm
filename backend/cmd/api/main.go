package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"ai-crm/backend/internal/identity"
	"ai-crm/backend/internal/workspace"

	"github.com/auth0/go-jwt-middleware/v2/jwks"
	"github.com/auth0/go-jwt-middleware/v2/validator"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type verifySubject func(context.Context, string) (string, error)
type findMembership func(context.Context, string, string) (identity.Membership, error)

func main() {
	store, err := identity.Connect()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	err = store.EnsureIndexes(ctx)
	if err == nil {
		err = workspace.EnsureIndexes(ctx, store.Database)
	}
	cancel()
	if err != nil {
		log.Fatalf("initialize staff indexes: %v", err)
	}

	devAuth := os.Getenv("DEV_AUTH") == "true"
	issuer, audience := os.Getenv("AUTH0_ISSUER"), os.Getenv("AUTH0_AUDIENCE")
	verify, err := newVerifier(issuer, audience)
	if devAuth {
		verify = developmentTokenSubject
		err = nil
	}
	if err != nil {
		log.Fatal(err)
	}
	router := http.NewServeMux()
	router.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	router.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if store.Ready(ctx) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	registerStaff := func(pattern string, handle func(http.ResponseWriter, *http.Request, identity.Membership)) {
		lookup := findMembership(store.Membership)
		if devAuth {
			lookup = developmentMembership
		}
		router.HandleFunc(pattern, staffHandler(issuer, verify, lookup, handle))
	}
	registerStaff("GET /api/staff/me", respondMembership)
	bindings, err := workspace.DriveBindings()
	if err != nil {
		log.Fatal(err)
	}
	reviewAccess, err := workspace.NewReviewAccess()
	if err != nil {
		log.Fatal(err)
	}
	workspace.Register(registerStaff, store, bindings, reviewAccess)
	workspace.RegisterCustomerReviews(router, store, reviewAccess)
	server := &http.Server{Addr: ":8080", Handler: router, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func developmentTokenSubject(_ context.Context, token string) (string, error) {
	switch token {
	case "local-demo-manager":
		return token, nil
	case "local-demo-contributor":
		return token, nil
	default:
		return "", errors.New("invalid local demo token")
	}
}

func developmentMembership(_ context.Context, _ string, subject string) (identity.Membership, error) {
	switch subject {
	case "local-demo-manager":
		return identity.Membership{UserID: "demo-manager", AgencyID: "demo-agency", Role: "manager", Active: true}, nil
	case "local-demo-contributor":
		return identity.Membership{UserID: "demo-contributor", AgencyID: "demo-agency", Role: "contributor", Active: true}, nil
	default:
		return identity.Membership{}, mongo.ErrNoDocuments
	}
}

func newVerifier(issuer, audience string) (verifySubject, error) {
	if issuer == "" && audience == "" {
		return func(context.Context, string) (string, error) {
			return "", errors.New("staff sign-in is unconfigured")
		}, nil
	}
	issuerURL, err := url.Parse(issuer)
	if err != nil || issuerURL.Scheme != "https" || issuerURL.Host == "" ||
		issuerURL.User != nil || issuerURL.Path != "/" || issuerURL.RawQuery != "" || issuerURL.Fragment != "" || audience == "" {
		return nil, errors.New("AUTH0_ISSUER must be an HTTPS issuer URL with a trailing slash and AUTH0_AUDIENCE must be set")
	}
	provider := jwks.NewCachingProvider(issuerURL, 5*time.Minute)
	return tokenVerifier(issuer, audience, provider.KeyFunc)
}

func tokenVerifier(issuer, audience string, keyFunc func(context.Context) (any, error)) (verifySubject, error) {
	tokenValidator, err := validator.New(keyFunc, validator.RS256, issuer, []string{audience})
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, token string) (string, error) {
		validated, err := tokenValidator.ValidateToken(ctx, token)
		if err != nil {
			return "", err
		}
		claims, ok := validated.(*validator.ValidatedClaims)
		if !ok || strings.TrimSpace(claims.RegisteredClaims.Subject) == "" || claims.RegisteredClaims.Expiry == 0 {
			return "", errors.New("required token claims missing")
		}
		return claims.RegisteredClaims.Subject, nil
	}, nil
}

func membershipHandler(issuer string, verify verifySubject, lookup findMembership) http.HandlerFunc {
	return staffHandler(issuer, verify, lookup, respondMembership)
}

func respondMembership(w http.ResponseWriter, _ *http.Request, member identity.Membership) {
	writeJSON(w, http.StatusOK, member)
}

func staffHandler(issuer string, verify verifySubject, lookup findMembership, handle func(http.ResponseWriter, *http.Request, identity.Membership)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		parts := strings.Fields(r.Header.Get("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			writeJSON(w, 401, map[string]string{"code": "invalid_token"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		subject, err := verify(ctx, parts[1])
		if err != nil {
			writeJSON(w, 401, map[string]string{"code": "invalid_token"})
			return
		}
		member, err := lookup(ctx, issuer, subject)
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeJSON(w, 403, map[string]string{"code": "membership_required"})
			return
		}
		if err != nil {
			writeJSON(w, 503, map[string]string{"code": "membership_unavailable"})
			return
		}
		handle(w, r.WithContext(ctx), member)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("write JSON response: %v", err)
	}
}
