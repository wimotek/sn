package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wimotek/sn/internal/auth"
	"github.com/wimotek/sn/internal/cache"
	"github.com/wimotek/sn/internal/config"
	"github.com/wimotek/sn/internal/db"
)

// ---------------------------------------------------------------------------
// Wimotek Unified SSO: full OIDC 1.0 Relying Party (Authorization Code + PKCE)
//
// This is the Go production counterpart of the dev/sim implementation in
// server.ts. All auth responses are no-store; the local session token is
// handed to the SPA through a one-time, httpOnly exchange cookie and then kept
// strictly in JS memory (never localStorage/sessionStorage).
// ---------------------------------------------------------------------------

const (
	oauthProvider         = "wimotek"
	oauthScope            = "openid profile email"
	ssoTTL                = 10 * time.Minute // login transactions & pending profiles
	exchangeTTL           = 60 * time.Second // one-time code -> local session
	sessionTTL            = 7 * 24 * time.Hour
	exchangeCookie        = "sn_sso_exchange"
	sessionCookie         = "sn_session"
	viewerPermissionsJSON = `["dashboard:read","codes:read","risk:read"]`
)

var errCSRF = errors.New("csrf validation failed")

func txnKey(state string) string       { return "sn:sso:txn:" + state }
func pendingKey(ticket string) string  { return "sn:sso:pending:" + ticket }
func exchangeKey(ticket string) string { return "sn:sso:exchange:" + ticket }

func revokedKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "sn:revoked:" + hex.EncodeToString(sum[:])
}

type loginTxn struct {
	State       string `json:"state"`
	Nonce       string `json:"nonce"`
	Verifier    string `json:"verifier"`
	ClientID    string `json:"clientId"`
	RedirectURI string `json:"redirectUri"`
	ReturnTo    string `json:"returnTo"`
	InviteToken string `json:"inviteToken,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
}

// ssoPending keeps the verified IdP profile together with the invitation that
// was presented when the OIDC flow started. Both live only in the single-use
// 10-minute cache; the raw token is never persisted to the database and is
// consumed only if the first-time user completes registration.
type ssoPending struct {
	Profile     auth.VerifiedProfile `json:"profile"`
	InviteToken string               `json:"inviteToken,omitempty"`
}

type exchangeTicket struct {
	UserID   string `json:"userId"`
	ReturnTo string `json:"returnTo"`
}

func randomID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

func (s *Server) ssoDeps() (*db.Store, *cache.Cache) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.store, s.cache
}

// ssoPut / ssoPeek / ssoTake store JSON transactions in the shared cache
// (Redis with SQL fallback), which makes them survive multi-instance setups
// and gives us true single-use semantics through Cache.Take.
func (s *Server) ssoPut(ctx context.Context, key string, value any, ttl time.Duration) error {
	_, c := s.ssoDeps()
	if c == nil {
		return errors.New("sso cache unavailable")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.Set(ctx, key, string(raw), ttl)
}

func (s *Server) ssoPeek(ctx context.Context, key string, out any) bool {
	_, c := s.ssoDeps()
	if c == nil {
		return false
	}
	raw, ok := c.Get(ctx, key)
	if !ok {
		return false
	}
	return json.Unmarshal([]byte(raw), out) == nil
}

func (s *Server) ssoTake(ctx context.Context, key string, out any) bool {
	_, c := s.ssoDeps()
	if c == nil {
		return false
	}
	raw, ok := c.Take(ctx, key)
	if !ok {
		return false
	}
	return json.Unmarshal([]byte(raw), out) == nil
}

// ---------------------------------------------------------------------------
// Cookies, origins, errors, audit
// ---------------------------------------------------------------------------

func isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return strings.EqualFold(proto, "https")
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if isSecureRequest(r) {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func readCookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	v, err := url.QueryUnescape(c.Value)
	if err != nil {
		return c.Value
	}
	return v
}

func setExchangeCookie(w http.ResponseWriter, ticket string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     exchangeCookie,
		Value:    url.QueryEscape(ticket),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Path:     "/",
		MaxAge:   int(exchangeTTL.Seconds()),
		Secure:   secure,
	})
}

func clearExchangeCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     exchangeCookie,
		Value:    "",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Path:     "/",
		MaxAge:   -1,
		Secure:   secure,
	})
}

// setSessionCookie persists the signed session token in an HttpOnly cookie so
// refreshing the page restores the authenticated session without exposing the
// token to localStorage/sessionStorage.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := isSecureRequest(r)
	attrs := []string{
		sessionCookie + "=" + url.QueryEscape(token),
		"Path=/",
		"HttpOnly",
		fmt.Sprintf("Max-Age=%d", int(sessionTTL.Seconds())),
	}
	if secure {
		attrs = append(attrs, "SameSite=None", "Secure", "Partitioned")
	} else {
		attrs = append(attrs, "SameSite=Lax")
	}
	w.Header().Add("Set-Cookie", strings.Join(attrs, "; "))
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	attrs := []string{
		sessionCookie + "=",
		"Path=/",
		"HttpOnly",
		"Max-Age=0",
		"Expires=Thu, 01 Jan 1970 00:00:00 GMT",
	}
	if secure {
		attrs = append(attrs, "SameSite=None", "Secure", "Partitioned")
	} else {
		attrs = append(attrs, "SameSite=Lax")
	}
	w.Header().Add("Set-Cookie", strings.Join(attrs, "; "))
}

// extractAuthToken reads the session token from the Authorization Bearer header
// first, falling back to the HttpOnly sn_session cookie. The second return
// value reports whether the token came from the cookie (which triggers CSRF
// verification on state-changing requests).
func extractAuthToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		if tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")); tok != "" {
			return tok, false
		}
	}
	if tok := strings.TrimSpace(readCookie(r, sessionCookie)); tok != "" {
		return tok, true
	}
	return "", false
}

// verifyCookieCsrf protects cookie-authenticated mutations against cross-site
// request forgery by requiring either a custom XMLHttpRequest header or a
// same-host Origin header.
func verifyCookieCsrf(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if strings.TrimSpace(r.Header.Get("X-Requested-With")) != "" {
		return true
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	expectedHost := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if expectedHost == "" {
		expectedHost = r.Host
	}
	return expectedHost != "" && strings.EqualFold(parsed.Host, expectedHost)
}

func ssoFailure(w http.ResponseWriter, err error) {
	var oe *auth.OIDCError
	if errors.As(err, &oe) {
		writeJSON(w, oe.Status, map[string]any{"error": oe.Message, "code": oe.Code})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "oidc_unexpected_error"})
}

func (s *Server) ssoAudit(r *http.Request, actor, role, action, target, result, detail string) {
	st, _ := s.ssoDeps()
	if st == nil {
		return
	}
	_, _ = st.DB.ExecContext(r.Context(),
		`INSERT INTO audit_logs (id, actor, actor_role, action, target, result, ip, detail, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"audit-"+randomID(), actor, role, action, target, result, extractClientIP(r), detail,
		time.Now().UTC().Format(time.RFC3339))
}

// ---------------------------------------------------------------------------
// Local users & session tokens
// ---------------------------------------------------------------------------

type rpUser struct {
	ID              string
	Username        string
	Email           string
	DisplayName     string
	Role            string
	PermissionsJSON string
	Status          string
	Provider        string
	CreatedAt       string
	LastLoginAt     string
	PasswordHash    string
	GroupID         string
	OrgID           string
	QuotaOverride   int
	CodesCreated    int
}

const rpUserColumns = `id, username, email, display_name, role, permissions_json, status, provider,
	created_at, COALESCE(last_login_at, ''), password_hash, group_id, COALESCE(org_id,''), quota_override, codes_created`

func scanRPUser(scanner interface{ Scan(...any) error }) (*rpUser, error) {
	var u rpUser
	err := scanner.Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.Role, &u.PermissionsJSON,
		&u.Status, &u.Provider, &u.CreatedAt, &u.LastLoginAt, &u.PasswordHash,
		&u.GroupID, &u.OrgID, &u.QuotaOverride, &u.CodesCreated)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Server) loadRPUser(ctx context.Context, id string) (*rpUser, error) {
	st, _ := s.ssoDeps()
	if st == nil {
		return nil, errors.New("store unavailable")
	}
	return scanRPUser(st.DB.QueryRowContext(ctx, `SELECT `+rpUserColumns+` FROM users WHERE id = ?`, id))
}

func (s *Server) loadRPUserByUsername(ctx context.Context, username string) (*rpUser, error) {
	st, _ := s.ssoDeps()
	if st == nil {
		return nil, errors.New("store unavailable")
	}
	return scanRPUser(st.DB.QueryRowContext(ctx,
		`SELECT `+rpUserColumns+` FROM users WHERE LOWER(username) = LOWER(?)`, username))
}

func (s *Server) rpIdentities(ctx context.Context, userID string) []map[string]any {
	list := []map[string]any{}
	st, _ := s.ssoDeps()
	if st == nil {
		return list
	}
	rows, err := st.DB.QueryContext(ctx,
		`SELECT id, user_id, provider, provider_sub, email, linked_at FROM user_oauth_identities WHERE user_id = ? ORDER BY linked_at`,
		userID)
	if err != nil {
		return list
	}
	defer rows.Close()
	for rows.Next() {
		var id, uid, provider, sub, email, linkedAt string
		if rows.Scan(&id, &uid, &provider, &sub, &email, &linkedAt) == nil {
			list = append(list, map[string]any{
				"id": id, "userId": uid, "provider": provider,
				"providerSub": sub, "email": email, "linkedAt": linkedAt,
			})
		}
	}
	return list
}

func (u *rpUser) permissions() []string {
	perms := []string{}
	if err := json.Unmarshal([]byte(u.PermissionsJSON), &perms); err != nil || perms == nil {
		return []string{}
	}
	return perms
}

func (s *Server) publicRPUser(ctx context.Context, u *rpUser) map[string]any {
	var lastLogin any
	if u.LastLoginAt != "" {
		lastLogin = u.LastLoginAt
	}
	q := s.resolveQuota(u.ID, u.Role, u.GroupID, u.QuotaOverride)
	orgID := u.OrgID
	if orgID == "-" {
		orgID = ""
	}
	return map[string]any{
		"id":               u.ID,
		"username":         u.Username,
		"email":            u.Email,
		"displayName":      u.DisplayName,
		"role":             u.Role,
		"permissions":      u.permissions(),
		"status":           u.Status,
		"provider":         u.Provider,
		"createdAt":        u.CreatedAt,
		"lastLoginAt":      lastLogin,
		"oauthIdentities":  s.rpIdentities(ctx, u.ID),
		"hasLocalPassword": u.PasswordHash != "",
		"groupId":          q.GroupID,
		"groupName":        q.GroupName,
		"orgId":            orgID,
		"orgName":          s.orgName(orgID),
		"quotaOverride":    u.QuotaOverride,
		"codesCreated":     q.CodesCreated,
		"quota":            q.Quota,
		"quotaLeft":        q.QuotaLeft,
	}
}

func (s *Server) issueRPToken(u *rpUser) (string, error) {
	cfg := s.cfgMgr.Get()
	now := time.Now().Unix()
	return auth.SignToken(auth.Claims{
		Sub:         u.ID,
		Username:    u.Username,
		Role:        u.Role,
		Permissions: u.permissions(),
		Iat:         now,
		Exp:         now + int64(sessionTTL.Seconds()),
		Iss:         cfg.IssuerURL,
	}, cfg.SessionSecret)
}

func (s *Server) writeRPSession(w http.ResponseWriter, r *http.Request, status int, u *rpUser, extra map[string]any) {
	token, err := s.issueRPToken(u)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Failed to issue session token", "code": "token_issue_failed"})
		return
	}
	setSessionCookie(w, r, token)
	payload := map[string]any{"token": token, "user": s.publicRPUser(r.Context(), u)}
	for k, v := range extra {
		payload[k] = v
	}
	writeJSON(w, status, payload)
}

// rpAuth validates the Bearer or HttpOnly cookie session and checks revocation.
func (s *Server) rpAuth(r *http.Request) (*auth.Claims, string, error) {
	token, fromCookie := extractAuthToken(r)
	if token == "" {
		return nil, "", errors.New("authentication required")
	}
	if fromCookie && !verifyCookieCsrf(r) {
		return nil, "", errCSRF
	}
	claims, err := auth.VerifyToken(token, s.cfgMgr.Get().SessionSecret)
	if err != nil {
		return nil, "", err
	}
	if _, c := s.ssoDeps(); c != nil {
		if _, ok := c.Get(r.Context(), revokedKey(token)); ok {
			return nil, "", errors.New("token revoked")
		}
	}
	return claims, token, nil
}

func (s *Server) requireRPAuth(w http.ResponseWriter, r *http.Request) bool {
	if _, _, err := s.rpAuth(r); err != nil {
		if errors.Is(err, errCSRF) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "Cross-site request rejected", "code": "csrf_failed"})
			return false
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Authentication required", "code": "unauthorized"})
		return false
	}
	return true
}

func (s *Server) revokeRP(ctx context.Context, token string, exp int64) {
	ttl := time.Until(time.Unix(exp, 0))
	if ttl <= 0 {
		return
	}
	_, c := s.ssoDeps()
	if c == nil {
		return
	}
	_ = c.Set(ctx, revokedKey(token), "1", ttl)
}

func (s *Server) ssoConfig() config.OAuthConfig {
	return s.cfgMgr.Get().OAuth
}

func (s *Server) ssoLogoutURL(ctx context.Context, r *http.Request, cfg config.OAuthConfig) string {
	// Mirror the /login sso_disabled guard: when Unified SSO is switched off
	// there is no IdP session to terminate, so we must not emit an external
	// logout URL — the SPA would navigate the browser to the IdP domain.
	if !cfg.WimotekEnabled {
		return ""
	}
	p, err := auth.DiscoverOIDC(ctx, cfg.IssuerURL)
	if err != nil {
		return ""
	}
	return auth.BuildEndSessionURL(p, cfg.ClientID, requestOrigin(r)+"/")
}

// ---------------------------------------------------------------------------
// GET /login — start the authorization-code flow
// ---------------------------------------------------------------------------

func (s *Server) handleRPLogin(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	cfg := s.ssoConfig()
	if !cfg.WimotekEnabled {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Unified SSO is disabled by administrator", "code": "sso_disabled"})
		return
	}
	if cfg.ClientSecret == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "OAUTH_CLIENT_SECRET is not configured on the server. Set it in the environment or Admin Settings.",
			"code":  "sso_not_configured",
		})
		return
	}
	st, c := s.ssoDeps()
	if st == nil || c == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "System is not initialized", "code": "system_not_initialized"})
		return
	}
	p, err := auth.DiscoverOIDC(r.Context(), cfg.IssuerURL)
	if err != nil {
		ssoFailure(w, err)
		return
	}
	returnTo := auth.SafeReturnTo(r.URL.Query().Get("returnTo"), "/")
	// Invitation token travels inside the server-side login transaction, not
	// through the IdP or the browser callback. Validate it up front so an
	// expired/revoked link cannot produce a misleading pending profile.
	inviteToken := strings.TrimSpace(r.URL.Query().Get("invite"))
	if inviteToken != "" {
		if _, ok := s.lookupInvitationByToken(inviteToken); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "Invitation is invalid, expired or already used", "code": "invalid_invitation",
			})
			return
		}
	}
	verifier, challenge, err := auth.NewPKCE()
	if err != nil {
		ssoFailure(w, err)
		return
	}
	state, err := auth.NewState()
	if err != nil {
		ssoFailure(w, err)
		return
	}
	nonce, err := auth.NewState()
	if err != nil {
		ssoFailure(w, err)
		return
	}
	txn := loginTxn{
		State: state, Nonce: nonce, Verifier: verifier,
		ClientID: cfg.ClientID, RedirectURI: cfg.RedirectURI,
		ReturnTo: returnTo, InviteToken: inviteToken, CreatedAt: time.Now().Unix(),
	}
	if err := s.ssoPut(r.Context(), txnKey(state), txn, ssoTTL); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "sso_store_failed"})
		return
	}

	prompt := ""
	if pr := r.URL.Query().Get("prompt"); pr == "login" || pr == "select_account" {
		prompt = pr
	}
	var maxAge *int
	if raw := r.URL.Query().Get("max_age"); raw != "" {
		if n, convErr := strconv.Atoi(raw); convErr == nil && n >= 0 {
			maxAge = &n
		}
	} else if prompt == "login" {
		// prompt=login alone must also defeat silent SSO auto-relogin.
		zero := 0
		maxAge = &zero
	}

	target, err := auth.BuildAuthorizeURL(p, auth.AuthorizeParams{
		ClientID: cfg.ClientID, RedirectURI: cfg.RedirectURI, Scope: oauthScope,
		State: state, Nonce: nonce, CodeChallenge: challenge,
		Prompt: prompt, MaxAge: maxAge,
	})
	if err != nil {
		ssoFailure(w, err)
		return
	}
	s.ssoAudit(r, "anonymous", "guest", "auth.sso.start", cfg.ClientID, "success",
		fmt.Sprintf("OIDC authorization started (issuer=%s, returnTo=%s)", cfg.IssuerURL, returnTo))
	http.Redirect(w, r, target, http.StatusFound)
}

// ---------------------------------------------------------------------------
// GET /auth/callback — single-use state, PKCE exchange, RS256 verification
// ---------------------------------------------------------------------------

func (s *Server) handleRPCallback(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	var txn loginTxn
	if state == "" || code == "" || !s.ssoTake(r.Context(), txnKey(state), &txn) {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "Invalid or expired SSO state / missing authorization code", "code": "invalid_state",
		})
		return
	}
	st, _ := s.ssoDeps()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "System is not initialized", "code": "system_not_initialized"})
		return
	}
	cfg := s.ssoConfig()
	p, err := auth.DiscoverOIDC(r.Context(), cfg.IssuerURL)
	if err != nil {
		ssoFailure(w, err)
		return
	}
	tokens, err := auth.ExchangeAuthorizationCode(r.Context(), p, auth.ExchangeParams{
		Code: code, Verifier: txn.Verifier, ClientID: txn.ClientID,
		ClientSecret: cfg.ClientSecret, RedirectURI: txn.RedirectURI,
	})
	if err != nil {
		ssoFailure(w, err)
		return
	}
	if tokens.IDToken == "" {
		ssoFailure(w, &auth.OIDCError{Message: "Token response did not include an id_token", Code: "missing_id_token", Status: 502})
		return
	}
	claims, err := auth.VerifyIDToken(r.Context(), p, tokens.IDToken, txn.ClientID, txn.Nonce)
	if err != nil {
		ssoFailure(w, err)
		return
	}
	info, err := auth.FetchUserinfo(r.Context(), p, tokens.AccessToken)
	if err != nil {
		ssoFailure(w, err)
		return
	}
	profile, err := auth.MergeVerifiedProfile(claims, info, oauthProvider)
	if err != nil {
		ssoFailure(w, err)
		return
	}

	var userID string
	err = st.DB.QueryRowContext(r.Context(),
		`SELECT user_id FROM user_oauth_identities WHERE provider = ? AND provider_sub = ?`,
		profile.Provider, profile.Sub).Scan(&userID)
	if err == nil {
		u, uerr := s.loadRPUser(r.Context(), userID)
		if uerr != nil || u.Status != "active" {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "The bound local account is locked or missing", "code": "account_unavailable",
			})
			return
		}
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = st.DB.ExecContext(r.Context(), `UPDATE users SET last_login_at = ? WHERE id = ?`, now, userID)
		ticket := randomID()
		if err := s.ssoPut(r.Context(), exchangeKey(ticket), exchangeTicket{UserID: userID, ReturnTo: txn.ReturnTo}, exchangeTTL); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "sso_store_failed"})
			return
		}
		setExchangeCookie(w, ticket, isSecureRequest(r))
		s.ssoAudit(r, u.Username, u.Role, "auth.sso.login", u.ID, "success",
			fmt.Sprintf("Authenticated via bound %s identity (%s)", profile.Provider, profile.Sub))
		http.Redirect(w, r, "/?sso=ok&returnTo="+url.QueryEscape(txn.ReturnTo), http.StatusFound)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "identity_lookup_failed"})
		return
	}

	// First-time OIDC user: verified profile lives in a single-use 10m cache.
	ticket := randomID()
	if err := s.ssoPut(r.Context(), pendingKey(ticket), ssoPending{
		Profile: *profile, InviteToken: txn.InviteToken,
	}, ssoTTL); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "sso_store_failed"})
		return
	}
	http.Redirect(w, r,
		"/?sso=pending&ticket="+url.QueryEscape(ticket)+"&returnTo="+url.QueryEscape(txn.ReturnTo),
		http.StatusFound)
}

// ---------------------------------------------------------------------------
// One-time exchange, first-time profile, bind & register
// ---------------------------------------------------------------------------

func (s *Server) handleRPExchange(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	secure := isSecureRequest(r)
	ticket := readCookie(r, exchangeCookie)
	clearExchangeCookie(w, secure)
	var hit exchangeTicket
	if ticket == "" || !s.ssoTake(r.Context(), exchangeKey(ticket), &hit) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "SSO exchange ticket is invalid or expired", "code": "invalid_exchange_ticket"})
		return
	}
	u, err := s.loadRPUser(r.Context(), hit.UserID)
	if err != nil || u.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Account is locked or missing", "code": "account_unavailable"})
		return
	}
	s.writeRPSession(w, r, http.StatusOK, u, map[string]any{"returnTo": hit.ReturnTo})
}

func (s *Server) handleRPPending(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	ticket := r.URL.Query().Get("ticket")
	var pending ssoPending
	if ticket == "" || !s.ssoPeek(r.Context(), pendingKey(ticket), &pending) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "SSO pending profile expired or already used", "code": "pending_expired"})
		return
	}
	profile := pending.Profile
	cfg := s.cfgMgr.Get()
	allowRegister := cfg.AllowAnyRegistration
	// An invitation is an explicit grant: it can open the register branch even
	// when the generic OIDC new-user toggle is off, but never overrides the
	// platform-wide kill switch.
	if allowRegister && pending.InviteToken == "" {
		allowRegister = s.ssoConfig().AllowNewUserRegistration
	}
	var preview map[string]any
	if pending.InviteToken != "" {
		if inv, ok := s.lookupInvitationByToken(pending.InviteToken); ok {
			preview = map[string]any{
				"orgName": s.orgName(inv.OrgID), "role": inv.Role, "email": inv.Email,
				"expiresAt": inv.ExpiresAt,
			}
		} else {
			preview = map[string]any{"invalid": true}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket":                   ticket,
		"allowNewUserRegistration": allowRegister,
		"invitation":               preview,
		"profile": map[string]any{
			"provider":          profile.Provider,
			"email":             profile.Email,
			"emailVerified":     profile.EmailVerified,
			"displayName":       profile.DisplayName,
			"preferredUsername": profile.PreferredUsername,
		},
	})
}

func (s *Server) handleRPBind(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	var req struct {
		Ticket   string `json:"ticket"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid payload", "code": "invalid_payload"})
		return
	}
	var pending ssoPending
	if req.Ticket == "" || !s.ssoPeek(r.Context(), pendingKey(req.Ticket), &pending) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "SSO pending profile expired or already used", "code": "pending_expired"})
		return
	}
	profile := pending.Profile
	u, err := s.loadRPUserByUsername(r.Context(), strings.TrimSpace(req.Username))
	if err != nil || u.PasswordHash == "" || !auth.VerifyPassword(req.Password, u.PasswordHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Invalid local username or password", "code": "invalid_credentials"})
		return
	}
	if u.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Account is locked by administrator", "code": "account_locked"})
		return
	}
	var count int
	st, _ := s.ssoDeps()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "System is not initialized", "code": "system_not_initialized"})
		return
	}
	if err := st.DB.QueryRowContext(r.Context(),
		`SELECT COUNT(*) FROM user_oauth_identities WHERE provider = ? AND provider_sub = ?`,
		profile.Provider, profile.Sub).Scan(&count); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "identity_lookup_failed"})
		return
	}
	if count > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "This external identity is already bound", "code": "identity_exists"})
		return
	}

	var discard ssoPending
	if !s.ssoTake(r.Context(), pendingKey(req.Ticket), &discard) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "SSO pending profile expired or already used", "code": "pending_expired"})
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	identityID := "oidc-" + randomID()
	if err := st.WithWriteTx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO user_oauth_identities (id, user_id, provider, provider_sub, email, linked_at) VALUES (?, ?, ?, ?, ?, ?)`,
			identityID, u.ID, profile.Provider, profile.Sub, profile.Email, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(r.Context(), `UPDATE users SET last_login_at = ? WHERE id = ?`, now, u.ID)
		return err
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "bind_failed"})
		return
	}
	s.ssoAudit(r, u.Username, u.Role, "auth.sso.bind", u.ID, "success",
		fmt.Sprintf("Bound %s identity %s to existing local account", profile.Provider, profile.Sub))
	fresh, _ := s.loadRPUser(r.Context(), u.ID)
	if fresh == nil {
		fresh = u
	}
	s.writeRPSession(w, r, http.StatusOK, fresh, nil)
}

func (s *Server) handleRPRegister(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	// The platform-wide kill switch always wins; the OIDC-specific and
	// default-org toggles are checked below once the invitation is known.
	if !s.cfgMgr.Get().AllowAnyRegistration {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "New user registration is disabled. Please bind an existing local account or contact an administrator.",
			"code":  "registration_disabled",
		})
		return
	}
	var req struct {
		Ticket      string `json:"ticket"`
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Password    string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid payload", "code": "invalid_payload"})
		return
	}
	var pending ssoPending
	if req.Ticket == "" || !s.ssoPeek(r.Context(), pendingKey(req.Ticket), &pending) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "SSO pending profile expired or already used", "code": "pending_expired"})
		return
	}
	profile := pending.Profile
	username := strings.TrimSpace(req.Username)
	if len(username) < 3 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Username must be at least 3 characters", "code": "invalid_username"})
		return
	}
	if req.Password != "" && len(req.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Password must be at least 8 characters", "code": "invalid_password"})
		return
	}
	if profile.Email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "The identity provider did not return an email address", "code": "email_required"})
		return
	}
	// The invitation comes from the server-side OIDC transaction; a client
	// cannot inject a different token in this request body.
	role := "viewer"
	perms := parseJSONArray(viewerPermissionsJSON)
	orgID := ""
	var inv *OrgInvitation
	if strings.TrimSpace(pending.InviteToken) != "" {
		loaded, ok := s.lookupInvitationByToken(pending.InviteToken)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invitation is invalid, expired or already used", "code": "invalid_invitation"})
			return
		}
		if loaded.Email != "" && !strings.EqualFold(loaded.Email, profile.Email) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "This invitation is bound to a different email address", "code": "invitation_email_mismatch"})
			return
		}
		inv = &loaded
		role, perms, orgID = loaded.Role, loaded.Permissions, loaded.OrgID
	} else if !s.ssoConfig().AllowNewUserRegistration || !s.cfgMgr.Get().AllowPublicDefaultOrgRegistration {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "New user registration is disabled. Please bind an existing local account or contact an administrator.",
			"code":  "registration_disabled",
		})
		return
	}
	st, _ := s.ssoDeps()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "System is not initialized", "code": "system_not_initialized"})
		return
	}
	var dup int
	if err := st.DB.QueryRowContext(r.Context(),
		`SELECT COUNT(*) FROM users WHERE LOWER(username) = LOWER(?) OR LOWER(email) = LOWER(?)`,
		username, profile.Email).Scan(&dup); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "user_lookup_failed"})
		return
	}
	if dup > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Username or email already exists", "code": "user_exists"})
		return
	}
	passwordHash := ""
	if req.Password != "" {
		h, err := auth.HashPassword(req.Password)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "hash_failed"})
			return
		}
		passwordHash = h
	}
	var discard ssoPending
	if !s.ssoTake(r.Context(), pendingKey(req.Ticket), &discard) {
		writeJSON(w, http.StatusGone, map[string]any{"error": "SSO pending profile expired or already used", "code": "pending_expired"})
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = profile.DisplayName
	}
	if displayName == "" {
		displayName = username
	}
	now := time.Now().UTC().Format(time.RFC3339)
	userID := "usr-" + randomID()
	identityID := "oidc-" + randomID()
	if err := st.WithWriteTx(r.Context(), func(tx *sql.Tx) error {
		if inv != nil {
			if err := consumeInvitationTx(r.Context(), tx, *inv, now); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, status, provider, created_at, last_login_at, org_id)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 'active', 'wimotek_oauth', ?, ?, ?)`,
			userID, username, profile.Email, displayName, passwordHash, role, marshalJSON(perms), now, now, orgID); err != nil {
			return err
		}
		_, err := tx.ExecContext(r.Context(),
			`INSERT INTO user_oauth_identities (id, user_id, provider, provider_sub, email, linked_at) VALUES (?, ?, ?, ?, ?, ?)`,
			identityID, userID, profile.Provider, profile.Sub, profile.Email, now)
		return err
	}); err != nil {
		if errors.Is(err, errInvitationUnavailable) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invitation is invalid, expired or already used", "code": "invalid_invitation"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "register_failed"})
		return
	}
	detail := fmt.Sprintf("Registered new personal %s account from %s identity", role, profile.Provider)
	if orgID != "" {
		detail = fmt.Sprintf("Registered new %s account from %s identity (org %s)", role, profile.Provider, orgID)
	}
	if inv != nil {
		detail += " via invitation " + inv.ID
	}
	s.ssoAudit(r, username, role, "auth.sso.register", userID, "success", detail)
	u, err := s.loadRPUser(r.Context(), userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "user_lookup_failed"})
		return
	}
	s.writeRPSession(w, r, http.StatusCreated, u, nil)
}

// ---------------------------------------------------------------------------
// Discovery status, legacy endpoint, logout / SLO, users & unlink protection
// ---------------------------------------------------------------------------

func (s *Server) handleRPDiscovery(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	if !s.requireRPAuth(w, r) {
		return
	}
	cfg := s.ssoConfig()
	p, err := auth.DiscoverOIDC(r.Context(), cfg.IssuerURL)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "issuer": cfg.IssuerURL, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"issuer": p.Issuer,
		"endpoints": map[string]any{
			"authorization_endpoint": p.AuthorizationEndpoint,
			"token_endpoint":         p.TokenEndpoint,
			"userinfo_endpoint":      p.UserinfoEndpoint,
			"jwks_uri":               p.JwksURI,
			"end_session_endpoint":   nullIfEmpty(p.EndSessionEndpoint),
		},
		"pkce":        p.PKCES256Supported,
		"idTokenAlgs": p.IDTokenSigningAlgs,
	})
}

func (s *Server) handleRPLegacyLogin(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	writeJSON(w, http.StatusGone, map[string]any{
		"error": "Direct token issuance is disabled. Start Unified SSO at /login.",
		"code":  "legacy_login_retired",
	})
}

func (s *Server) handleRPAuthMe(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	claims, token, err := s.rpAuth(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Authentication required", "code": "unauthorized"})
		return
	}
	u, err := s.loadRPUser(r.Context(), claims.Sub)
	if err != nil || u.Status != "active" {
		clearSessionCookie(w, isSecureRequest(r))
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Account not found or inactive", "code": "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": s.publicRPUser(r.Context(), u), "token": token})
}

func (s *Server) handleRPLogout(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	claims, token, err := s.rpAuth(r)
	if errors.Is(err, errCSRF) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Cross-site request rejected", "code": "csrf_failed"})
		return
	}
	secure := isSecureRequest(r)
	clearSessionCookie(w, secure)
	clearExchangeCookie(w, secure)
	if err == nil {
		s.revokeRP(r.Context(), token, claims.Exp)
	}
	var logoutURL any
	if err == nil {
		if u := s.ssoLogoutURL(r.Context(), r, s.ssoConfig()); u != "" {
			logoutURL = u
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logoutUrl": logoutURL})
}

func (s *Server) handleRPSLO(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	if claims, token, err := s.rpAuth(r); err == nil {
		s.revokeRP(r.Context(), token, claims.Exp)
	}
	secure := isSecureRequest(r)
	clearSessionCookie(w, secure)
	clearExchangeCookie(w, secure)
	if u := s.ssoLogoutURL(r.Context(), r, s.ssoConfig()); u != "" {
		http.Redirect(w, r, u, http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// handleRPUsers exposes the local user list (with bound identities) so the
// Users view can show and unlink Unified SSO identities.
func rpHasPerm(perms []string, want string) bool {
	for _, p := range perms {
		if p == "*" || p == want {
			return true
		}
	}
	return false
}

func (s *Server) handleRPUsers(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	claims, _, authErr := s.rpAuth(r)
	if authErr != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Authentication required", "code": "unauthorized"})
		return
	}
	me, meErr := s.loadRPUser(r.Context(), claims.Sub)
	if meErr != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Account not found", "code": "unauthorized"})
		return
	}
	// Listing every account is a privileged read: enforce users:read exactly like
	// the chainPerm-protected route does, otherwise any logged-in user could
	// enumerate the whole tenant.
	if !rpHasPerm(me.permissions(), "users:read") {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Insufficient permissions", "code": "forbidden"})
		return
	}
	st, _ := s.ssoDeps()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "System is not initialized", "code": "system_not_initialized"})
		return
	}
	rows, err := st.DB.QueryContext(r.Context(), `SELECT `+rpUserColumns+` FROM users ORDER BY created_at`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "users_lookup_failed"})
		return
	}
	// SQLite runs with a single connection: the users cursor MUST be fully
	// drained and closed before any follow-up query (identities) is issued,
	// otherwise the second query deadlocks waiting for that connection.
	loaded := []*rpUser{}
	for rows.Next() {
		u, scanErr := scanRPUser(rows)
		if scanErr == nil {
			loaded = append(loaded, u)
		}
	}
	_ = rows.Close()
	// Platform super admins see every organization. Everyone else with
	// users:read only sees accounts in their own org, so the user console is
	// not a cross-tenant directory.
	scopeAllOrgs := me.Role == "super_admin" || rpHasPerm(me.permissions(), "*")
	callerOrg := me.OrgID
	if callerOrg == "-" {
		callerOrg = ""
	}
	users := make([]map[string]any, 0, len(loaded))
	for _, u := range loaded {
		if !scopeAllOrgs {
			if callerOrg == "" {
				if u.ID != me.ID {
					continue
				}
			} else if u.OrgID != callerOrg {
				continue
			}
		}
		users = append(users, s.publicRPUser(r.Context(), u))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":             users,
		"allowRegistration": s.cfgMgr.Get().AllowRegistration,
	})
}

// handleRPUnlink refuses to remove the only login method of an OIDC-only
// account (no local password and exactly one bound identity).
func (s *Server) handleRPUnlink(w http.ResponseWriter, r *http.Request) {
	auth.NoStore(w)
	claims, _, authErr := s.rpAuth(r)
	if authErr != nil {
		if errors.Is(authErr, errCSRF) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "Cross-site request rejected", "code": "csrf_failed"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Authentication required", "code": "unauthorized"})
		return
	}
	caller, callerErr := s.loadRPUser(r.Context(), claims.Sub)
	if callerErr != nil || caller.Status != "active" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Account is no longer active", "code": "unauthorized"})
		return
	}
	callerSuper := caller.Role == "super_admin" || rpHasPerm(caller.permissions(), "*")
	if !callerSuper && !rpHasPerm(caller.permissions(), "users:manage") {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Insufficient permissions", "code": "forbidden"})
		return
	}
	userID := r.PathValue("id")
	identityID := r.PathValue("identityId")
	st, _ := s.ssoDeps()
	if st == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "System is not initialized", "code": "system_not_initialized"})
		return
	}
	var owner string
	if err := st.DB.QueryRowContext(r.Context(),
		`SELECT user_id FROM user_oauth_identities WHERE id = ?`, identityID).Scan(&owner); err != nil || owner != userID {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "OIDC identity not found", "code": "identity_not_found"})
		return
	}
	u, err := s.loadRPUser(r.Context(), userID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Account not found", "code": "account_not_found"})
		return
	}
	if !callerSuper {
		if u.Role == "super_admin" || caller.OrgID == "" || u.OrgID == "" || caller.OrgID != u.OrgID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "You may only manage users in your own organization", "code": "forbidden"})
			return
		}
	}
	var count int
	if err := st.DB.QueryRowContext(r.Context(),
		`SELECT COUNT(*) FROM user_oauth_identities WHERE user_id = ?`, userID).Scan(&count); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "identity_lookup_failed"})
		return
	}
	if u.PasswordHash == "" && count <= 1 {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "Cannot unlink the only login method of an account without a local password",
			"code":  "sole_login_method",
		})
		return
	}
	if _, err := st.DB.ExecContext(r.Context(), `DELETE FROM user_oauth_identities WHERE id = ?`, identityID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "code": "unlink_failed"})
		return
	}
	s.ssoAudit(r, caller.Username, caller.Role, "auth.sso.unlink", userID, "success",
		"Unlinked OIDC identity "+identityID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
