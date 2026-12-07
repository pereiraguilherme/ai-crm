package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"gopkg.in/go-jose/go-jose.v2"
	"gopkg.in/go-jose/go-jose.v2/jwt"
)

func TestSignedAccessToken(t *testing.T) {
	const issuer = "https://test.example/"
	const audience = "https://agency.example/api"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	verify, err := tokenVerifier(issuer, audience, func(context.Context) (any, error) {
		return &key.PublicKey, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	future := jwt.NewNumericDate(time.Now().Add(time.Hour))
	past := jwt.NewNumericDate(time.Now().Add(-time.Hour))
	for _, tc := range []struct {
		name, iss, aud, sub string
		expiry              *jwt.NumericDate
		valid               bool
	}{
		{"valid", issuer, audience, "user-1", future, true},
		{"wrong issuer", "https://wrong.example/", audience, "user-1", future, false},
		{"MCP audience", issuer, "https://agency.example/mcp", "user-1", future, false},
		{"expired", issuer, audience, "user-1", past, false},
		{"no expiry", issuer, audience, "user-1", nil, false},
		{"no subject", issuer, audience, "", future, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, err := jwt.Signed(signer).Claims(jwt.Claims{
				Issuer: tc.iss, Audience: jwt.Audience{tc.aud}, Subject: tc.sub, Expiry: tc.expiry,
			}).CompactSerialize()
			if err != nil {
				t.Fatal(err)
			}
			subject, err := verify(context.Background(), token)
			if tc.valid && (err != nil || subject != tc.sub) {
				t.Fatalf("got subject %q and error %v", subject, err)
			}
			if !tc.valid && err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}
