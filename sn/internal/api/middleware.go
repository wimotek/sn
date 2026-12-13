package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/wimotek/sn/internal/auth"
)

type contextKey string

const userContextKey contextKey = "authUser"

type AuthedRequest struct {
	UserID      string
	Username    string
	Role        string
	GroupID     string // quota tier (lifetime code cap) — NOT an isolation boundary
	OrgID       string // organization (company/team) — the code-scheme isolation boundary
	Permissions []string
}

// hasPermission returns true when the caller holds the required permission.
// A "*" permission (super admin bootstrap) grants everything.
func (u *AuthedRequest) hasPermission(perm string) bool {
	for _, p := range u.Permissions {
		if p == "*" || p == perm {
			return true
		}
	}
	return false
}

// isPlatformSuper reports whether the caller has platform-level (cross-org)
// authority: the super_admin role OR the "*" permission. The seeded super admin
// carries ["*"] while a super admin created through the console carries the
// explicit super_admin permission set (no "*"), so BOTH forms must qualify.
// This is the single source of truth for platform-super decisions so the
// backend and the frontend agree on who can manage any organization.
func (u *AuthedRequest) isPlatformSuper() bool {
	return u.Role == "super_admin" || u.hasPermission("*")
}

// requireAuth wraps a handler and enforces a valid Bearer or HttpOnly cookie session.
func (s *Server) requireAuth(next func(http.ResponseWriter, *http.Request, *AuthedRequest)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.cfgMgr.Get()
		token, fromCookie := extractAuthToken(r)
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Authentication required"})
			return
		}
		if fromCookie && !verifyCookieCsrf(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cross-site request rejected"})
			return
		}
		claims, err := auth.VerifyToken(token, cfg.SessionSecret)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or expired session"})
			return
		}
		if _, c := s.ssoDeps(); c != nil {
			if _, ok := c.Get(r.Context(), revokedKey(token)); ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Session has been revoked"})
				return
			}
		}
		// Verify the account still exists and is active (revoked users cannot continue),
		// and read live role/org/permissions from DB so org creation or admin changes take effect immediately.
		var status, role string
		var permsJSON string
		var groupID, orgID string
		err = s.withStore(func(store *sql.DB) error {
			return store.QueryRowContext(r.Context(),
				`SELECT status, role, permissions_json, COALESCE(group_id,''), COALESCE(org_id,'') FROM users WHERE id = ?`, claims.Sub).
				Scan(&status, &role, &permsJSON, &groupID, &orgID)
		})
		if err != nil || status != "active" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Account is no longer active"})
			return
		}
		var perms []string
		_ = json.Unmarshal([]byte(permsJSON), &perms)
		if orgID == "-" {
			orgID = ""
		}

		u := &AuthedRequest{
			UserID:      claims.Sub,
			Username:    claims.Username,
			Role:        role,
			GroupID:     groupID,
			OrgID:       orgID,
			Permissions: perms,
		}
		next(w, r, u)
	}
}

// requirePerm enforces a specific permission after authentication.
func (s *Server) requirePerm(perm string, next func(http.ResponseWriter, *http.Request, *AuthedRequest)) func(http.ResponseWriter, *http.Request, *AuthedRequest) {
	return func(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
		if !u.hasPermission(perm) {
			s.writeAudit(r, u, "access.denied", perm, "denied", "Permission "+perm+" required")
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Insufficient permissions"})
			return
		}
		next(w, r, u)
	}
}

// withStore safely obtains the active store under read lock.
func (s *Server) withStore(fn func(*sql.DB) error) error {
	s.mu.RLock()
	store := s.store
	s.mu.RUnlock()
	if store == nil {
		return sql.ErrConnDone
	}
	return fn(store.DB)
}

// chainPerm is a convenience helper for registering requireAuth + requirePerm handlers.
func (s *Server) chainPerm(perm string, next func(http.ResponseWriter, *http.Request, *AuthedRequest)) http.HandlerFunc {
	return s.requireAuth(s.requirePerm(perm, next))
}

// chainAnyPerm authorizes a caller holding any one of the specified permissions.
func (s *Server) chainAnyPerm(perms []string, next func(http.ResponseWriter, *http.Request, *AuthedRequest)) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
		for _, p := range perms {
			if u.hasPermission(p) {
				next(w, r, u)
				return
			}
		}
		s.writeAudit(r, u, "access.denied", strings.Join(perms, "|"), "denied", "Insufficient permissions")
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Insufficient permissions"})
	})
}

func (s *Server) canSeeDealer(u *AuthedRequest, dealerOrgID, contractStatus string) bool {
	if u.isPlatformSuper() {
		return true
	}
	if contractStatus == "archived" || dealerOrgID == "" {
		return false
	}
	return u.OrgID != "" && u.OrgID == dealerOrgID
}

func (s *Server) canManageDealer(u *AuthedRequest, dealerOrgID, contractStatus string) bool {
	if u.isPlatformSuper() {
		return true
	}
	if contractStatus == "archived" || dealerOrgID == "" || u.OrgID == "" || u.OrgID != dealerOrgID {
		return false
	}
	return s.canManageOrg(u, dealerOrgID) || u.hasPermission("codes:manage")
}
