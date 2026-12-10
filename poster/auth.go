package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

func newOIDCTokenVerifier(ctx context.Context, issuer, audience string) (*oidc.IDTokenVerifier, error) {
	issuer = strings.TrimSpace(issuer)
	audience = strings.TrimSpace(audience)
	if issuer == "" {
		return nil, errors.New("OIDC_ISSUER is required")
	}
	if audience == "" {
		return nil, errors.New("OIDC_AUDIENCE is required")
	}

	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("discover OIDC provider: %w", err)
	}
	return provider.Verifier(&oidc.Config{SkipClientIDCheck: true}), nil
}

func requireBearerToken(verifier *oidc.IDTokenVerifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parts := strings.Fields(r.Header.Get("Authorization"))
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || len(parts[1]) > 16*1024 {
				writeUnauthorized(w)
				return
			}
			token, err := verifier.Verify(r.Context(), parts[1])
			if err != nil {
				writeUnauthorized(w)
				return
			}
			audience := strings.TrimSpace(os.Getenv("OIDC_AUDIENCE"))
			authorizedParty := strings.TrimSpace(os.Getenv("OIDC_AUTHORIZED_PARTY"))
			if authorizedParty == "" {
				authorizedParty = "lps-fe"
			}
			var claims struct {
				Audience        json.RawMessage `json:"aud"`
				AuthorizedParty string          `json:"azp"`
			}
			if err := token.Claims(&claims); err != nil {
				writeUnauthorized(w)
				return
			}
			validAudience := false
			var audiences []string
			if err := json.Unmarshal(claims.Audience, &audiences); err != nil {
				var singleAudience string
				if err := json.Unmarshal(claims.Audience, &singleAudience); err == nil {
					audiences = []string{singleAudience}
				}
			}
			for _, candidate := range audiences {
				if candidate == audience {
					validAudience = true
					break
				}
			}
			if !validAudience && claims.AuthorizedParty != authorizedParty {
				writeUnauthorized(w)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			next.ServeHTTP(w, r)
		})
	}
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="poster-api"`)
	w.Header().Set("Cache-Control", "no-store")
	writeAPIError(w, http.StatusUnauthorized, "valid bearer token required")
}
