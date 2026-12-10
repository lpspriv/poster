package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

func TestRequireBearerToken(t *testing.T) {
	verifier, privateKey, issuer := newTestOIDCTokenVerifier(t)
	t.Setenv("OIDC_AUDIENCE", "poster-api")
	t.Setenv("OIDC_AUTHORIZED_PARTY", "lps-fe")
	validToken := signTestToken(t, privateKey, issuer, "poster-api", "lps-fe", time.Now().Add(time.Minute))
	authorizedPartyToken := signTestToken(t, privateKey, issuer, "account", "lps-fe", time.Now().Add(time.Minute))
	wrongIssuerToken := signTestToken(t, privateKey, issuer+"/other", "poster-api", "lps-fe", time.Now().Add(time.Minute))
	expiredToken := signTestToken(t, privateKey, issuer, "poster-api", "lps-fe", time.Now().Add(-time.Minute))
	wrongAudienceToken := signTestToken(t, privateKey, issuer, "other-api", "other-client", time.Now().Add(time.Minute))
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate alternate test signing key: %v", err)
	}
	invalidSignatureToken := signTestToken(t, otherKey, issuer, "poster-api", "lps-fe", time.Now().Add(time.Minute))

	tests := []struct {
		name       string
		header     string
		wantStatus int
	}{
		{name: "missing token", wantStatus: http.StatusUnauthorized},
		{name: "wrong scheme", header: "Basic token", wantStatus: http.StatusUnauthorized},
		{name: "malformed token", header: "Bearer not-a-jwt", wantStatus: http.StatusUnauthorized},
		{name: "wrong issuer", header: "Bearer " + wrongIssuerToken, wantStatus: http.StatusUnauthorized},
		{name: "wrong audience", header: "Bearer " + wrongAudienceToken, wantStatus: http.StatusUnauthorized},
		{name: "expired token", header: "Bearer " + expiredToken, wantStatus: http.StatusUnauthorized},
		{name: "invalid signature", header: "Bearer " + invalidSignatureToken, wantStatus: http.StatusUnauthorized},
		{name: "valid token", header: "Bearer " + validToken, wantStatus: http.StatusNoContent},
		{name: "valid frontend authorized party", header: "Bearer " + authorizedPartyToken, wantStatus: http.StatusNoContent},
	}

	handler := requireBearerToken(verifier)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			if test.header != "" {
				request.Header.Set("Authorization", test.header)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Errorf("status = %d, want %d; body: %s", response.Code, test.wantStatus, response.Body)
			}
			if test.wantStatus == http.StatusUnauthorized && response.Header().Get("WWW-Authenticate") == "" {
				t.Error("unauthorized response is missing WWW-Authenticate")
			}
			if test.wantStatus == http.StatusNoContent && response.Header().Get("Cache-Control") != "private, no-store" {
				t.Errorf("Cache-Control = %q, want private, no-store", response.Header().Get("Cache-Control"))
			}
		})
	}
}

func newTestOIDCTokenVerifier(t *testing.T) (*oidc.IDTokenVerifier, *rsa.PrivateKey, string) {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate test signing key: %v", err)
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                                server.URL,
				"jwks_uri":                              server.URL + "/keys",
				"authorization_endpoint":                server.URL + "/auth",
				"token_endpoint":                        server.URL + "/token",
				"response_types_supported":              []string{"code"},
				"subject_types_supported":               []string{"public"},
				"id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA",
					"kid": "test-key",
					"use": "sig",
					"alg": "RS256",
					"n":   base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.PublicKey.E)).Bytes()),
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	verifier, err := newOIDCTokenVerifier(context.Background(), server.URL, "poster-api")
	if err != nil {
		t.Fatalf("create OIDC verifier: %v", err)
	}
	return verifier, privateKey, server.URL
}

func signTestToken(t *testing.T, privateKey *rsa.PrivateKey, issuer, audience, authorizedParty string, expiry time.Time) string {
	t.Helper()
	header, err := json.Marshal(map[string]string{"alg": "RS256", "kid": "test-key", "typ": "JWT"})
	if err != nil {
		t.Fatalf("encode test JWT header: %v", err)
	}
	now := time.Now()
	claims, err := json.Marshal(map[string]any{
		"iss": issuer,
		"sub": "test-user",
		"aud": audience,
		"azp": authorizedParty,
		"iat": now.Unix(),
		"nbf": now.Add(-time.Minute).Unix(),
		"exp": expiry.Unix(),
	})
	if err != nil {
		t.Fatalf("encode test JWT claims: %v", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign test JWT: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func TestNewOIDCTokenVerifierRequiresConfiguration(t *testing.T) {
	tests := []struct {
		name     string
		issuer   string
		audience string
		wantErr  string
	}{
		{name: "missing issuer", audience: "poster-api", wantErr: "OIDC_ISSUER is required"},
		{name: "missing audience", issuer: "https://auth.example/realms/test", wantErr: "OIDC_AUDIENCE is required"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := newOIDCTokenVerifier(context.Background(), test.issuer, test.audience)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("newOIDCTokenVerifier() error = %v, want %q", err, test.wantErr)
			}
		})
	}
}
