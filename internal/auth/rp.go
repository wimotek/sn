package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Relying Party protocol helpers (Authorization Code + PKCE S256).
// These mirror the reference implementation in server/oidc.ts (dev/sim backend)
// so the embedded SPA talks to exactly the same API contract in production.
// ---------------------------------------------------------------------------

// rpHTTPClient is shared by discovery, token, JWKS and userinfo requests.
// SN_OIDC_CA_FILE lets operators trust a private CA / self-signed IdP
// certificate (common for on-premise OIDC providers) without weakening TLS:
// verification stays on, only the trust store is extended.
var rpHTTPClient = newRPHTTPClient()

func newRPHTTPClient() *http.Client {
	caFile := strings.TrimSpace(os.Getenv("SN_OIDC_CA_FILE"))
	if caFile == "" {
		return &http.Client{Timeout: 10 * time.Second}
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return &http.Client{Timeout: 10 * time.Second}
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM(pem)
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		},
	}
}

// OIDCError carries a stable machine-readable code and the HTTP status that
// should be returned to the browser for a failed OIDC operation.
type OIDCError struct {
	Message string
	Code    string
	Status  int
}

func (e *OIDCError) Error() string { return e.Message }

// TokenResponse is the subset of the OAuth2 token endpoint response we consume.
type TokenResponse struct {
	AccessToken      string `json:"access_token"`
	IDToken          string `json:"id_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int    `json:"expires_in"`
	RefreshToken     string `json:"refresh_token"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type ExchangeParams struct {
	Code         string
	Verifier     string
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

// uriEncode matches encodeURIComponent closely enough for OAuth2 client
// credentials used in HTTP Basic auth (spaces must be %20, not +).
func uriEncode(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// ExchangeAuthorizationCode trades the authorization code for tokens.
// The client secret is sent via HTTP Basic and never reaches the browser.
func ExchangeAuthorizationCode(ctx context.Context, p *OIDCProvider, ep ExchangeParams) (*TokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", ep.Code)
	form.Set("redirect_uri", ep.RedirectURI)
	form.Set("code_verifier", ep.Verifier)
	if ep.ClientSecret == "" {
		// Public client fallback: PKCE only, client id in the form body.
		form.Set("client_id", ep.ClientID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, &OIDCError{Message: err.Error(), Code: "token_unreachable", Status: 502}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if ep.ClientSecret != "" {
		cred := uriEncode(ep.ClientID) + ":" + uriEncode(ep.ClientSecret)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(cred)))
	}

	resp, err := rpHTTPClient.Do(req)
	if err != nil {
		return nil, &OIDCError{Message: "Token endpoint unreachable: " + err.Error(), Code: "token_unreachable", Status: 502}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out TokenResponse
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || out.AccessToken == "" {
		detail := out.ErrorDescription
		if detail == "" {
			detail = out.Error
		}
		if detail == "" {
			detail = "invalid response"
		}
		return nil, &OIDCError{
			Message: fmt.Sprintf("Token exchange failed (HTTP %d): %s", resp.StatusCode, detail),
			Code:    "token_exchange_failed",
			Status:  502,
		}
	}
	return &out, nil
}

// ---------------------------------------------------------------------------
// JWKS / RS256 ID token verification (OIDC Core 1.0 §3.1.3.7)
// ---------------------------------------------------------------------------

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type cachedJWKS struct {
	keys      []jwk
	expiresAt time.Time
}

var (
	jwksMu    sync.Mutex
	jwksStore = map[string]cachedJWKS{}
)

func getJWKS(ctx context.Context, uri string) ([]jwk, error) {
	if !strings.HasPrefix(uri, "https://") {
		return nil, &OIDCError{Message: "JWKS URI must be HTTPS", Code: "jwks_failed", Status: 502}
	}
	jwksMu.Lock()
	if hit, ok := jwksStore[uri]; ok && time.Now().Before(hit.expiresAt) {
		keys := hit.keys
		jwksMu.Unlock()
		return keys, nil
	}
	jwksMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, &OIDCError{Message: err.Error(), Code: "jwks_failed", Status: 502}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := rpHTTPClient.Do(req)
	if err != nil {
		return nil, &OIDCError{Message: "JWKS fetch failed: " + err.Error(), Code: "jwks_failed", Status: 502}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &OIDCError{Message: fmt.Sprintf("JWKS fetch failed (HTTP %d)", resp.StatusCode), Code: "jwks_failed", Status: 502}
	}
	var doc struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil || len(doc.Keys) == 0 {
		return nil, &OIDCError{Message: "JWKS document contains no keys", Code: "jwks_empty", Status: 502}
	}
	jwksMu.Lock()
	jwksStore[uri] = cachedJWKS{keys: doc.Keys, expiresAt: time.Now().Add(discoveryTTL)}
	jwksMu.Unlock()
	return doc.Keys, nil
}

// IDTokenClaims uses RawMessage for aud (string or array) and a pointer for
// nonce so we can distinguish "absent" from "present but empty".
type IDTokenClaims struct {
	Iss               string          `json:"iss"`
	Sub               string          `json:"sub"`
	Aud               json.RawMessage `json:"aud"`
	Exp               int64           `json:"exp"`
	Iat               int64           `json:"iat"`
	Nonce             *string         `json:"nonce"`
	Email             string          `json:"email"`
	EmailVerified     *bool           `json:"email_verified"`
	Name              string          `json:"name"`
	PreferredUsername string          `json:"preferred_username"`
}

func claimAudiences(raw json.RawMessage) []string {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return []string{single}
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err == nil {
		return many
	}
	return nil
}

func (c *IDTokenClaims) audienceContains(clientID string) bool {
	for _, a := range claimAudiences(c.Aud) {
		if a == clientID {
			return true
		}
	}
	return false
}

// VerifyIDToken performs full RS256 signature verification via JWKS plus
// issuer / audience / expiry / nonce / sub validation.
func VerifyIDToken(ctx context.Context, p *OIDCProvider, raw, clientID, nonce string) (*IDTokenClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, &OIDCError{Message: "Malformed ID token", Code: "invalid_id_token", Status: 401}
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, &OIDCError{Message: "Malformed ID token header", Code: "invalid_id_token", Status: 401}
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil || header.Alg != "RS256" {
		return nil, &OIDCError{
			Message: fmt.Sprintf("Unsupported ID token alg: %s", header.Alg),
			Code:    "invalid_id_token_alg",
			Status:  401,
		}
	}

	keys, err := getJWKS(ctx, p.JwksURI)
	if err != nil {
		return nil, err
	}
	var key *jwk
	for i := range keys {
		if keys[i].Kty == "RSA" && keys[i].N != "" && keys[i].E != "" && (header.Kid == "" || keys[i].Kid == header.Kid) {
			key = &keys[i]
			break
		}
	}
	if key == nil {
		for i := range keys {
			if keys[i].Kty == "RSA" && keys[i].N != "" && keys[i].E != "" {
				key = &keys[i]
				break
			}
		}
	}
	if key == nil {
		return nil, &OIDCError{Message: "No matching RSA signing key in JWKS", Code: "jwks_no_key", Status: 401}
	}
	nBytes, err1 := base64.RawURLEncoding.DecodeString(key.N)
	eBytes, err2 := base64.RawURLEncoding.DecodeString(key.E)
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, &OIDCError{Message: "Malformed JWKS key or signature", Code: "invalid_id_token", Status: 401}
	}
	pub := &rsa.PublicKey{
		N: new(big.Int).SetBytes(nBytes),
		E: int(new(big.Int).SetBytes(eBytes).Int64()),
	}
	hashed := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, hashed[:], sig); err != nil {
		return nil, &OIDCError{Message: "ID token signature verification failed", Code: "invalid_id_token_signature", Status: 401}
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, &OIDCError{Message: "Malformed ID token payload", Code: "invalid_id_token", Status: 401}
	}
	var claims IDTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, &OIDCError{Message: "Invalid ID token claims", Code: "invalid_id_token", Status: 401}
	}
	if claims.Iss != p.Issuer {
		return nil, &OIDCError{Message: "ID token issuer mismatch", Code: "invalid_id_token_iss", Status: 401}
	}
	if !claims.audienceContains(clientID) {
		return nil, &OIDCError{Message: "ID token audience mismatch", Code: "invalid_id_token_aud", Status: 401}
	}
	if claims.Exp == 0 || time.Now().Unix() >= claims.Exp {
		return nil, &OIDCError{Message: "ID token expired", Code: "invalid_id_token_exp", Status: 401}
	}
	if claims.Nonce != nil && *claims.Nonce != nonce {
		return nil, &OIDCError{Message: "ID token nonce mismatch", Code: "invalid_id_token_nonce", Status: 401}
	}
	if claims.Sub == "" {
		return nil, &OIDCError{Message: "ID token missing sub", Code: "invalid_id_token_sub", Status: 401}
	}
	return &claims, nil
}

// FetchUserinfo retrieves the userinfo document with the access token.
func FetchUserinfo(ctx context.Context, p *OIDCProvider, accessToken string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.UserinfoEndpoint, nil)
	if err != nil {
		return nil, &OIDCError{Message: err.Error(), Code: "userinfo_failed", Status: 502}
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := rpHTTPClient.Do(req)
	if err != nil {
		return nil, &OIDCError{Message: "Userinfo endpoint unreachable: " + err.Error(), Code: "userinfo_failed", Status: 502}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &OIDCError{
			Message: fmt.Sprintf("Userinfo endpoint returned HTTP %d", resp.StatusCode),
			Code:    "userinfo_failed",
			Status:  502,
		}
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, &OIDCError{Message: "Invalid userinfo document", Code: "userinfo_failed", Status: 502}
	}
	return out, nil
}

// VerifiedProfile is a normalized, server-side-only external identity.
// The raw provider subject is never returned by the pending-profile endpoint.
type VerifiedProfile struct {
	Provider          string `json:"provider"`
	Sub               string `json:"sub"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"emailVerified"`
	DisplayName       string `json:"displayName"`
	PreferredUsername string `json:"preferredUsername"`
}

func strField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func boolField(m map[string]any, key string) (bool, bool) {
	switch v := m[key].(type) {
	case bool:
		return v, true
	case string:
		return strings.EqualFold(v, "true"), true
	default:
		return false, false
	}
}

func localPart(email string) string {
	if i := strings.IndexByte(email, '@'); i > 0 {
		return email[:i]
	}
	return ""
}

// MergeVerifiedProfile merges ID token claims with userinfo and rejects a
// subject mismatch between the two sources.
func MergeVerifiedProfile(claims *IDTokenClaims, info map[string]any, provider string) (*VerifiedProfile, error) {
	if provider == "" {
		provider = "wimotek"
	}
	if infoSub := strField(info, "sub"); infoSub != "" && infoSub != claims.Sub {
		return nil, &OIDCError{Message: "userinfo sub does not match ID token sub", Code: "sub_mismatch", Status: 401}
	}
	email := strField(info, "email")
	if email == "" {
		email = strings.TrimSpace(claims.Email)
	}
	emailVerified, ok := boolField(info, "email_verified")
	if !ok {
		emailVerified = claims.EmailVerified != nil && *claims.EmailVerified
	}
	name := strField(info, "name")
	if name == "" {
		name = strings.TrimSpace(claims.Name)
	}
	preferred := strField(info, "preferred_username")
	if preferred == "" {
		preferred = strings.TrimSpace(claims.PreferredUsername)
	}
	displayName := name
	if displayName == "" {
		displayName = preferred
	}
	if displayName == "" {
		displayName = localPart(email)
	}
	if displayName == "" {
		displayName = "OIDC User"
	}
	username := preferred
	if username == "" {
		username = localPart(email)
	}
	if username == "" {
		username = claims.Sub
	}
	return &VerifiedProfile{
		Provider:          provider,
		Sub:               claims.Sub,
		Email:             email,
		EmailVerified:     emailVerified,
		DisplayName:       displayName,
		PreferredUsername: username,
	}, nil
}
