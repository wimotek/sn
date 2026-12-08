package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
)

type Claims struct {
	Sub         string   `json:"sub"`
	Username    string   `json:"username"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	Exp         int64    `json:"exp"`
	Iat         int64    `json:"iat"`
	Iss         string   `json:"iss"`
}

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scrypt$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

func VerifyPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	dk, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 32)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(dk, expected) == 1
}

func SignToken(claims Claims, secret string) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	bodyBytes, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(bodyBytes)
	signingInput := header + "." + payload
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}

func VerifyToken(token, secret string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed token")
	}
	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(expectedSig)) != 1 {
		return nil, errors.New("invalid token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims Claims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, err
	}
	if time.Now().Unix() > claims.Exp {
		return nil, errors.New("token expired")
	}
	return &claims, nil
}

// DiscoveryDocument returns the built-in OIDC Provider metadata for /.well-known/openid-configuration.
func DiscoveryDocument(issuerURL string) map[string]any {
	base := strings.TrimRight(issuerURL, "/")
	return map[string]any{
		"issuer":                                base,
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"userinfo_endpoint":                     base + "/oauth/userinfo",
		"jwks_uri":                              base + "/.well-known/jwks.json",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"HS256"},
		"scopes_supported":                      []string{"openid", "profile", "email", "sn:verify"},
	}
}

// ---------------------------------------------------------------------------
// Relying Party: Wimotek Unified SSO (OIDC 1.0 + PKCE S256)
// Endpoints are ALWAYS auto-discovered; only 4 parameters are configurable.
// ---------------------------------------------------------------------------

// OIDCProvider is the cached, auto-discovered provider metadata.
type OIDCProvider struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	UserinfoEndpoint      string
	JwksURI               string
	EndSessionEndpoint    string
	PKCES256Supported     bool
	IDTokenSigningAlgs    []string
}

type cachedDiscovery struct {
	provider  OIDCProvider
	expiresAt time.Time
}

var (
	discoveryMu    sync.Mutex
	discoveryStore = map[string]cachedDiscovery{}
)

const discoveryTTL = 10 * time.Minute

// DiscoverOIDC fetches and validates /.well-known/openid-configuration.
// It enforces HTTPS, exact issuer equality and all required endpoints.
func DiscoverOIDC(ctx context.Context, rawIssuer string) (*OIDCProvider, error) {
	issuer := strings.TrimRight(strings.TrimSpace(rawIssuer), "/")
	if !strings.HasPrefix(issuer, "https://") {
		return nil, errors.New("OAUTH_ISSUER must be an HTTPS URL")
	}

	discoveryMu.Lock()
	if hit, ok := discoveryStore[issuer]; ok && time.Now().Before(hit.expiresAt) {
		p := hit.provider
		discoveryMu.Unlock()
		return &p, nil
	}
	discoveryMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := rpHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC discovery returned HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Issuer                           string   `json:"issuer"`
		AuthorizationEndpoint            string   `json:"authorization_endpoint"`
		TokenEndpoint                    string   `json:"token_endpoint"`
		UserinfoEndpoint                 string   `json:"userinfo_endpoint"`
		JwksURI                          string   `json:"jwks_uri"`
		EndSessionEndpoint               string   `json:"end_session_endpoint"`
		CodeChallengeMethods             []string `json:"code_challenge_methods_supported"`
		IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("invalid discovery document: %w", err)
	}
	if doc.Issuer != issuer {
		return nil, errors.New("discovered issuer does not match OAUTH_ISSUER")
	}
	for name, value := range map[string]string{
		"authorization_endpoint": doc.AuthorizationEndpoint,
		"token_endpoint":         doc.TokenEndpoint,
		"userinfo_endpoint":      doc.UserinfoEndpoint,
		"jwks_uri":               doc.JwksURI,
	} {
		if !strings.HasPrefix(value, "https://") {
			return nil, fmt.Errorf("discovery document has invalid %s", name)
		}
	}
	p := OIDCProvider{
		Issuer:                issuer,
		AuthorizationEndpoint: doc.AuthorizationEndpoint,
		TokenEndpoint:         doc.TokenEndpoint,
		UserinfoEndpoint:      doc.UserinfoEndpoint,
		JwksURI:               doc.JwksURI,
		EndSessionEndpoint:    doc.EndSessionEndpoint,
		IDTokenSigningAlgs:    doc.IDTokenSigningAlgValuesSupported,
	}
	for _, method := range doc.CodeChallengeMethods {
		if method == "S256" {
			p.PKCES256Supported = true
			break
		}
	}
	discoveryMu.Lock()
	discoveryStore[issuer] = cachedDiscovery{provider: p, expiresAt: time.Now().Add(discoveryTTL)}
	discoveryMu.Unlock()
	return &p, nil
}

// NewPKCE returns an RFC 7636 S256 verifier/challenge pair.
func NewPKCE() (verifier string, challenge string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func NewState() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// SafeReturnTo allows only validated relative paths (no //, no scheme,
// no backslashes, no control characters). Prevents open redirects.
func SafeReturnTo(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/\\") {
		return fallback
	}
	if strings.ContainsAny(raw, "\\\r\n\t\x00") {
		return fallback
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return fallback
	}
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	if raw == "" {
		return fallback
	}
	return raw
}

// AuthorizeParams carries only values that belong in the authorization request.
type AuthorizeParams struct {
	ClientID      string
	RedirectURI   string
	Scope         string
	State         string
	Nonce         string
	CodeChallenge string
	Prompt        string // "login" / "select_account" forces fresh authentication
	MaxAge        *int   // 0 forces re-authentication
}

func BuildAuthorizeURL(p *OIDCProvider, params AuthorizeParams) (string, error) {
	u, err := url.Parse(p.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", params.ClientID)
	q.Set("redirect_uri", params.RedirectURI)
	q.Set("scope", params.Scope)
	q.Set("state", params.State)
	q.Set("nonce", params.Nonce)
	q.Set("code_challenge", params.CodeChallenge)
	q.Set("code_challenge_method", "S256")
	if params.Prompt != "" {
		q.Set("prompt", params.Prompt)
	}
	if params.MaxAge != nil {
		q.Set("max_age", fmt.Sprintf("%d", *params.MaxAge))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// BuildEndSessionURL produces the IdP single-logout URL (SLO).
func BuildEndSessionURL(p *OIDCProvider, clientID, postLogoutRedirectURI string) string {
	if p.EndSessionEndpoint == "" {
		return ""
	}
	u, err := url.Parse(p.EndSessionEndpoint)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("post_logout_redirect_uri", postLogoutRedirectURI)
	if clientID != "" {
		q.Set("client_id", clientID)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// NoStore marks auth responses as non-cacheable (also asks CDN/ESA to bypass).
func NoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Vary", "Cookie")
}

// BuildWimotekAuthorizeURL is a legacy compatibility helper.
// Deprecated: use DiscoverOIDC + BuildAuthorizeURL (adds PKCE S256 and nonce).
func BuildWimotekAuthorizeURL(issuerURL, clientID, redirectURI, scopes, state string) string {
	p, err := DiscoverOIDC(context.Background(), issuerURL)
	if err != nil {
		return ""
	}
	nonce, _ := NewState()
	verifier, challenge, _ := NewPKCE()
	_ = verifier // caller must persist the verifier for the token exchange
	target, err := BuildAuthorizeURL(p, AuthorizeParams{
		ClientID:      clientID,
		RedirectURI:   redirectURI,
		Scope:         scopes,
		State:         state,
		Nonce:         nonce,
		CodeChallenge: challenge,
	})
	if err != nil {
		return ""
	}
	return target
}
