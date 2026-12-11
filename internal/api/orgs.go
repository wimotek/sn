package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"
)

// orgs.go implements the organization dimension — company/team boundaries
// that are deliberately SEPARATE from quota tiers (user groups). Every user
// belongs to exactly one organization (users.org_id); code schemes are
// scoped by organization. A super admin creates organizations and moves
// users between them; ordinary users carry whatever org their account holds.

const defaultOrgID = "default"

// Organization is a company/team boundary. Unlike UserGroup it carries no
// quota: quota stays with the user-group dimension.
type Organization struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
	MemberCount int    `json:"memberCount"`
	// Open marks the organization as joinable at public-registration time. The
	// default organization is always joinable regardless of this flag. Non-
	// default orgs are closed by default (secure by default): an admin (super
	// admin or the org's own manager) must explicitly open them for self-service
	// sign-up.
	Open bool `json:"open"`
	// CanManage is a caller-specific, API-derived flag (never persisted):
	// whether the current request's user may modify this row — a super admin
	// for any org, an orgs:manage holder only for their own org.
	CanManage bool `json:"canManage,omitempty"`
}

// orgExists reports whether an organization id is valid.
func (s *Server) orgExists(id string) bool {
	if id == "" {
		return false
	}
	var one int
	found := true
	_ = s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT 1 FROM organizations WHERE id = ?`, id).Scan(&one); err != nil {
			found = false
		}
		return nil
	})
	return found
}

// canManageOrg reports whether the caller may modify the given organization.
// A super admin (the "*" bootstrap) manages any org. Otherwise the caller needs
// the grantable "orgs:manage" permission AND must be a member of that org — an
// org admin manages only their own organization, never another one.
func (s *Server) canManageOrg(u *AuthedRequest, orgID string) bool {
	if u.hasPermission("*") {
		return true
	}
	if !u.hasPermission("orgs:manage") {
		return false
	}
	callerOrg := u.OrgID
	if callerOrg == "" {
		callerOrg = defaultOrgID
	}
	if orgID == "" {
		orgID = defaultOrgID
	}
	return callerOrg == orgID
}

// canManageUser reports whether the caller may read/mutate an account that
// currently belongs to targetOrg. This closes the cross-org hole where an org
// admin with users:manage could lock or delete users in another organization
// simply by omitting orgId from a PATCH request. The default org remains the
// shared bucket: any users:manage holder may manage it; every other org is
// restricted to its own admins.
func (s *Server) canManageUser(u *AuthedRequest, targetOrg string) bool {
	if u.isPlatformSuper() {
		return true
	}
	if !u.hasPermission("users:manage") {
		return false
	}
	if targetOrg == "" {
		targetOrg = defaultOrgID
	}
	callerOrg := u.OrgID
	if callerOrg == "" {
		callerOrg = defaultOrgID
	}
	return callerOrg == targetOrg
}

// orgName resolves an organization id to its display name (fallback: id).
func (s *Server) orgName(id string) string {
	name := id
	if id == "" {
		return ""
	}
	_ = s.withStore(func(db *sql.DB) error {
		var n string
		if err := db.QueryRow(`SELECT name FROM organizations WHERE id = ?`, id).Scan(&n); err == nil {
			name = n
		}
		return nil
	})
	return name
}

// listOrganizations loads all organizations with live member counts.
func (s *Server) listOrganizations() []Organization {
	orgs := []Organization{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT o.id, o.name, o.description, o.created_at, COALESCE(o.open,0),
			(SELECT COUNT(*) FROM users u WHERE u.org_id = o.id) AS member_count
			FROM organizations o ORDER BY o.created_at ASC, o.name ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var o Organization
			var open int
			if err := rows.Scan(&o.ID, &o.Name, &o.Description, &o.CreatedAt, &open, &o.MemberCount); err == nil {
				o.Open = open == 1
				orgs = append(orgs, o)
			}
		}
		return nil
	})
	return orgs
}

// listOrganizationsFor loads the organizations with per-row canManage computed
// for the given caller (used by the console so the UI can hide actions the
// backend would refuse).
func (s *Server) listOrganizationsFor(u *AuthedRequest) []Organization {
	orgs := s.listOrganizations()
	for i := range orgs {
		orgs[i].CanManage = s.canManageOrg(u, orgs[i].ID)
	}
	return orgs
}

// orgOnly gates a handler to super admins (the "*" permission bootstrap).
// Organizations are a platform-level concept: only the super admin creates or
// deletes them.
func (s *Server) orgOnly(next func(http.ResponseWriter, *http.Request, *AuthedRequest)) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
		if !u.isPlatformSuper() {
			s.writeAudit(r, u, "access.denied", "orgs:manage", "denied", "Super admin required for organization management")
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin can manage organizations"})
			return
		}
		next(w, r, u)
	})
}

// orgManageOnly gates a handler to callers who may manage the target org: a
// super admin (any org) or an orgs:manage holder on their own org. The target
// id is taken from the request's "{id}" path value, which every per-org route
// carries.
func (s *Server) orgManageOnly(next func(http.ResponseWriter, *http.Request, *AuthedRequest)) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
		id := r.PathValue("id")
		if !s.orgExists(id) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		if !s.canManageOrg(u, id) {
			s.writeAudit(r, u, "access.denied", "orgs:manage", "denied", "Org management denied for org "+id)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "You may only manage your own organization"})
			return
		}
		next(w, r, u)
	})
}

func (s *Server) handleListOrganizations(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	writeJSON(w, http.StatusOK, map[string]any{"organizations": s.listOrganizationsFor(u)})
}

func (s *Server) handleCreateOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Organization name is required (max 128 chars)"})
		return
	}
	org := Organization{
		ID: newID("org"), Name: name,
		Description: strings.TrimSpace(req.Description), CreatedAt: nowISO(), Open: false,
	}
	err := s.withStore(func(db *sql.DB) error {
		// open is always 0: membership now comes only from invitations.
		_, err := db.Exec(`INSERT INTO organizations (id, name, description, created_at, open) VALUES (?,?,?,?,0)`,
			org.ID, org.Name, org.Description, org.CreatedAt)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Organization name already exists"})
		return
	}
	s.writeAudit(r, u, "orgs.create", org.ID, "success", "Created organization "+org.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"organization": org})
}

func (s *Server) handleUpdateOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	var org Organization
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT id, name, description, created_at FROM organizations WHERE id = ?`, id).
			Scan(&org.ID, &org.Name, &org.Description, &org.CreatedAt); err != nil {
			return err
		}
		if req.Name != nil {
			name := strings.TrimSpace(*req.Name)
			if name == "" {
				return fmt.Errorf("name cannot be empty")
			}
			org.Name = name
		}
		if req.Description != nil {
			org.Description = strings.TrimSpace(*req.Description)
		}
		_, err := db.Exec(`UPDATE organizations SET name=?, description=? WHERE id=?`, org.Name, org.Description, org.ID)
		return err
	})
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		// Name collision or empty name.
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Organization name already exists or is invalid"})
		return
	}
	org.CanManage = s.canManageOrg(u, org.ID)
	s.writeAudit(r, u, "orgs.update", org.ID, "success", "Updated organization "+org.Name)
	writeJSON(w, http.StatusOK, map[string]any{"organization": org})
}

// handleDeleteOrganization removes an organization. Its members are moved to
// the default organization (no user is ever orphaned). Organizations that
// still own code schemes cannot be deleted until those schemes are moved or
// deleted — deleting them would silently re-scope other orgs' schemes.
func (s *Server) handleDeleteOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	if id == defaultOrgID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The default organization cannot be deleted"})
		return
	}
	cfg := s.cfgMgr.Get()
	schemeCount := 0
	for _, sc := range cfg.CodeSchemes {
		if sc.OwnerOrgID == id {
			schemeCount++
		}
	}
	if schemeCount > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "org_in_use",
			"schemeCount": schemeCount,
			"message":     fmt.Sprintf("This organization owns %d code scheme(s). Delete or move them first.", schemeCount),
		})
		return
	}
	var name string
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT name FROM organizations WHERE id = ?`, id).Scan(&name); err != nil {
			return err
		}
		// Move members to the default organization so no user is orphaned.
		if _, err := db.Exec(`UPDATE users SET org_id = ? WHERE org_id = ?`, defaultOrgID, id); err != nil {
			return err
		}
		_, err := db.Exec(`DELETE FROM organizations WHERE id = ?`, id)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
		return
	}
	s.writeAudit(r, u, "orgs.delete", id, "success", "Deleted organization "+name+"; members moved to default")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
