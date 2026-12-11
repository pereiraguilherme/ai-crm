package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"ai-crm/backend/internal/identity"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestMembershipHandler(t *testing.T) {
	const issuer = "https://test.example/"
	for _, tc := range []struct {
		name, token, code string
		err               error
		want              int
	}{
		{name: "missing bearer", code: "invalid_token", want: 401},
		{name: "invalid bearer", token: "invalid", code: "invalid_token", want: 401},
		{name: "missing membership", token: "valid", err: mongo.ErrNoDocuments, code: "membership_required", want: 403},
		{name: "database outage", token: "valid", err: errors.New("database error"), code: "membership_unavailable", want: 503},
		{name: "stored membership", token: "valid", want: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := membershipHandler(issuer, func(_ context.Context, token string) (string, error) {
				if token == "valid" {
					return "known-subject", nil
				}
				return "", errors.New("invalid")
			}, func(_ context.Context, gotIssuer, subject string) (identity.Membership, error) {
				if gotIssuer != issuer || subject != "known-subject" {
					t.Fatalf("unexpected identity: %s, %s", gotIssuer, subject)
				}
				return identity.Membership{UserID: "member", AgencyID: "agency", Role: "contributor", Active: true}, tc.err
			})
			req := httptest.NewRequest("GET", "/api/staff/me?agencyId=other&role=manager", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tc.want || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("got status %d and headers %v", res.Code, res.Header())
			}
			var payload map[string]string
			if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if tc.code != "" {
				if payload["code"] != tc.code {
					t.Fatalf("unexpected error %#v", payload)
				}
				return
			}
			if payload["userId"] != "member" || payload["agencyId"] != "agency" || payload["role"] != "contributor" {
				t.Fatalf("unexpected payload %#v", payload)
			}
		})
	}
}
