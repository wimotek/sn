package api

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/wimotek/sn/internal/auth"
)

func (s *Server) issueToken(u UserAccount) (string, error) {
	cfg := s.cfgMgr.Get()
	now := time.Now().Unix()
	return auth.SignToken(auth.Claims{
		Sub:         u.ID,
		Username:    u.Username,
		Role:        u.Role,
		Permissions: u.Permissions,
		Iat:         now,
		Exp:         now + int64(sessionTTL.Seconds()),
		Iss:         cfg.IssuerURL,
	}, cfg.SessionSecret)
}

func scanUser(row interface{ Scan(...any) error }) (UserAccount, string, error) {
	var u UserAccount
	var permsJSON, lastLogin string
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &permsJSON, &u.Role, &u.Status, &u.Provider, &u.CreatedAt, &lastLogin)
	if err != nil {
		return u, "", err
	}
	u.Permissions = parseJSONArray(permsJSON)
	u.LastLoginAt = nullIfEmpty(lastLogin)
	return u, "", nil
}

func (s *Server) findUserByUsername(username string) (UserAccount, string, error) {
	var u UserAccount
	var permsJSON, lastLogin, hash string
	err := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT id, username, email, display_name, permissions_json, role, status, provider, created_at, COALESCE(last_login_at,''), COALESCE(group_id,'default'), COALESCE(org_id,''), quota_override, codes_created, password_hash FROM users WHERE LOWER(username) = LOWER(?)`, username).
			Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &permsJSON, &u.Role, &u.Status, &u.Provider, &u.CreatedAt, &lastLogin, &u.GroupID, &u.OrgID, &u.QuotaOverride, &u.CodesCreated, &hash)
	})
	if err != nil {
		return u, "", err
	}
	u.Permissions = parseJSONArray(permsJSON)
	u.LastLoginAt = nullIfEmpty(lastLogin)
	s.enrichUser(&u)
	return u, hash, nil
}

// emailTaken reports whether an active account already owns the (case-insensitive)
// email. Emails are a unique login identity, so every creation path must reject
// duplicates to prevent two accounts colliding on the same inbox.
func (s *Server) emailTaken(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false
	}
	var n int
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM users WHERE LOWER(email) = ?`, email).Scan(&n)
	})
	return n > 0
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.cfgMgr.IsInitialized() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "system not initialized"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	u, hash, err := s.findUserByUsername(strings.TrimSpace(req.Username))
	if err != nil || !auth.VerifyPassword(req.Password, hash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid username or password"})
		return
	}
	if u.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Account is locked by administrator"})
		return
	}
	now := nowISO()
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(), `UPDATE users SET last_login_at = ? WHERE id = ?`, now, u.ID)
		return err
	})
	u.LastLoginAt = &now
	s.writeAudit(r, &AuthedRequest{UserID: u.ID, Username: u.Username, Role: u.Role, GroupID: u.GroupID, Permissions: u.Permissions}, "auth.login", u.ID, "success", "Authenticated via local credentials")
	token, err := s.issueToken(u)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to issue session token"})
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": u})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgMgr.Get()
	// The global kill switch blocks every new-account path, including
	// invitations. The legacy local-registration toggle and the default-org
	// switch are checked after token validation so invites remain usable.
	if !cfg.AllowAnyRegistration {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Public user registration is disabled by administrator"})
		return
	}
	var req struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"displayName"`
		OrgID       string `json:"orgId"`
		InviteToken string `json:"inviteToken"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	cleanUser := strings.TrimSpace(req.Username)
	cleanEmail := strings.TrimSpace(req.Email)
	if len(cleanUser) < 3 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Username must be at least 3 characters"})
		return
	}
	if !validEmail(cleanEmail) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please provide a valid email address"})
		return
	}
	if len(req.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password must be at least 8 characters"})
		return
	}
	// GitHub-style registration: without an invitation token a registrant
	// creates a personal account (org_id = "") and can later create their own
	// organization in the console or accept an invitation link.
	orgID := ""
	role := "viewer"
	perms := rolePermissions[role]
	var inv *OrgInvitation
	if strings.TrimSpace(req.InviteToken) != "" {
		loaded, ok := s.lookupInvitationByToken(req.InviteToken)
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invitation is invalid, expired or already used"})
			return
		}
		if loaded.Email != "" && !strings.EqualFold(loaded.Email, cleanEmail) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "This invitation is bound to a different email address"})
			return
		}
		inv = &loaded
		orgID, role, perms = loaded.OrgID, loaded.Role, loaded.Permissions
	} else if t := strings.TrimSpace(req.OrgID); t != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Direct organization selection is disabled; use an invitation link or create an organization after signing in"})
		return
	}
	// An invitation is an explicit authorization to create an account, so it
	// still works when anonymous signup into the default org is switched off.
	if inv == nil && (!cfg.AllowRegistration || !cfg.AllowPublicDefaultOrgRegistration) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "Public registration is disabled by administrator; an invitation is required",
			"code":  "public_registration_disabled",
		})
		return
	}
	if _, _, err := s.findUserByUsername(cleanUser); err == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Username already exists"})
		return
	}
	if s.emailTaken(cleanEmail) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Email address is already in use"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
		return
	}
	u := UserAccount{
		ID: newID("usr"), Username: cleanUser, Email: cleanEmail,
		DisplayName: strings.TrimSpace(req.DisplayName), Role: role,
		Permissions: perms, Status: "active", Provider: "local",
		CreatedAt: nowISO(), LastLoginAt: strPtr(nowISO()), OrgID: orgID,
	}
	if u.DisplayName == "" {
		u.DisplayName = cleanUser
	}
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if inv != nil {
			if err := consumeInvitationTx(r.Context(), tx, *inv, nowISO()); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(r.Context(),
			`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, status, provider, created_at, last_login_at, org_id) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			u.ID, u.Username, u.Email, u.DisplayName, hash, u.Role, marshalJSON(perms), u.Status, u.Provider, u.CreatedAt, *u.LastLoginAt, orgID)
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	if err == errInvitationUnavailable {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invitation is invalid, expired or already used"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create user"})
		return
	}
	s.enrichUser(&u)
	detail := "Registered new personal user account"
	if orgID != "" {
		detail = "Registered new user account (org " + orgID + ")"
	}
	if inv != nil {
		detail += " via invitation " + inv.ID
	}
	s.writeAudit(r, &AuthedRequest{UserID: u.ID, Username: u.Username, Role: u.Role, GroupID: u.GroupID, OrgID: u.OrgID, Permissions: u.Permissions}, "auth.register", u.ID, "success", detail)
	token, _ := s.issueToken(u)
	if token != "" {
		setSessionCookie(w, r, token)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "user": u})
}

func (s *Server) handleWimotekLogin(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgMgr.Get()
	if !cfg.OAuth.WimotekEnabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Wimotek OAuth login is currently disabled"})
		return
	}
	queryUser := func(where string) (UserAccount, error) {
		var u UserAccount
		var permsJSON, lastLogin string
		err := s.withStore(func(db *sql.DB) error {
			return db.QueryRow(`SELECT id, username, email, display_name, permissions_json, role, status, provider, created_at, COALESCE(last_login_at,''), COALESCE(group_id,'default'), COALESCE(org_id,''), quota_override, codes_created FROM users WHERE `+where+` ORDER BY created_at LIMIT 1`).
				Scan(&u.ID, &u.Username, &u.Email, &u.DisplayName, &permsJSON, &u.Role, &u.Status, &u.Provider, &u.CreatedAt, &lastLogin, &u.GroupID, &u.OrgID, &u.QuotaOverride, &u.CodesCreated)
		})
		if err == nil {
			u.Permissions = parseJSONArray(permsJSON)
			u.LastLoginAt = nullIfEmpty(lastLogin)
			s.enrichUser(&u)
		}
		return u, err
	}
	u, err := queryUser("provider = 'wimotek_oauth' AND status = 'active'")
	if err != nil {
		u, err = queryUser("role = 'super_admin' AND status = 'active'")
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No active Wimotek OAuth user found"})
		return
	}
	now := nowISO()
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(), `UPDATE users SET last_login_at = ? WHERE id = ?`, now, u.ID)
		return err
	})
	u.LastLoginAt = &now
	s.writeAudit(r, &AuthedRequest{UserID: u.ID, Username: u.Username, Role: u.Role, GroupID: u.GroupID, OrgID: u.OrgID, Permissions: u.Permissions}, "auth.wimotek_oauth", cfg.OAuth.IssuerURL, "success", "Signed in via Wimotek OIDC")
	token, _ := s.issueToken(u)
	if token != "" {
		setSessionCookie(w, r, token)
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": u})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var account UserAccount
	err := s.withStore(func(db *sql.DB) error {
		var permsJSON, lastLogin string
		err := db.QueryRow(`SELECT id, username, email, display_name, permissions_json, role, status, provider, created_at, COALESCE(last_login_at,''), COALESCE(group_id,'default'), COALESCE(org_id,''), quota_override, codes_created FROM users WHERE id = ?`, u.UserID).
			Scan(&account.ID, &account.Username, &account.Email, &account.DisplayName, &permsJSON, &account.Role, &account.Status, &account.Provider, &account.CreatedAt, &lastLogin, &account.GroupID, &account.OrgID, &account.QuotaOverride, &account.CodesCreated)
		if err == nil {
			account.Permissions = parseJSONArray(permsJSON)
			account.LastLoginAt = nullIfEmpty(lastLogin)
			s.enrichUser(&account)
		}
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "User not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": account})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	clearSessionCookie(w, isSecureRequest(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
