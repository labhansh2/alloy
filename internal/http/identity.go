package http

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// VerifyIdentity validates signed OIDC identity, audience/authorized party,
// issuance time, optional nonce, and optional access-token binding. The adapter
// approves the issuer/client and enforces account continuity before persistence.
func VerifyIdentity(ctx context.Context, client *http.Client, issuerURL, raw, clientID, nonce, accessToken string) (string, string, error) {
	ctx = oidc.ClientContext(ctx, client)

	issuer, err := oidc.NewProvider(ctx, issuerURL)
	if err != nil {
		return "", "", errors.New("identity verification unavailable")
	}

	verified, err := issuer.Verifier(&oidc.Config{ClientID: clientID, SupportedSigningAlgs: []string{"RS256", "ES256"}}).Verify(ctx, raw)
	if err != nil || verified.Subject == "" || (nonce != "" && subtle.ConstantTimeCompare([]byte(verified.Nonce), []byte(nonce)) != 1) {
		return "", "", errors.New("identity verification failed")
	}

	if verified.IssuedAt.IsZero() || verified.IssuedAt.After(time.Now().Add(time.Minute)) || (verified.AccessTokenHash != "" && verified.VerifyAccessToken(accessToken) != nil) {
		return "", "", errors.New("token time or access-token binding is invalid")
	}

	var claims struct {
		Email           string `json:"email"`
		AuthorizedParty string `json:"azp"`
	}
	if err := verified.Claims(&claims); err != nil {
		return "", "", errors.New("invalid identity claims")
	}

	if (claims.AuthorizedParty != "" && claims.AuthorizedParty != clientID) || (len(verified.Audience) > 1 && claims.AuthorizedParty == "") {
		return "", "", errors.New("invalid authorized party")
	}

	return verified.Subject, claims.Email, nil
}
