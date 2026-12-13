package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/wimotek/sn/internal/config"
)

// orgs.go implements a GitHub-style organization dimension — company/team
// boundaries deliberately SEPARATE from quota tiers (user groups).
//
// Users register as personal accounts (users.org_id = "") with no artificial
// "default" organization required. Any authenticated user without an
// organization may create one in the console and automatically becomes its
// creator/admin (able to invite members and manage org code schemes). Super
// admins may create and govern any organization.

var errAlreadyInOrg = fmt.Errorf("already in an organization")

// Organization is a company/team boundary. Unlike UserGroup it carries no
// quota: quota stays with the user-group dimension.
type Organization struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	CreatedBy     string `json:"createdBy,omitempty"`
	CreatedByName string `json:"createdByName,omitempty"`
	CreatedAt     string `json:"createdAt"`
	MemberCount   int    `json:"memberCount"`
	// Open is retained for schema compatibility (always false; membership is invite-only).
	Open bool `json:"open"`
	// Caller-specific, API-derived flags (never persisted).
	IsOwner   bool `json:"isOwner,omitempty"`
	CanManage bool `json:"canManage,omitempty"`
	CanDelete bool `json:"canDelete,omitempty"`
}

// orgAdminPermissions are the scoped permissions granted to the creator of a
// new organization. Every route using users:read / users:manage / orgs:manage /
// schemes:write strictly scopes non-super callers to their own organization, so
// these permissions never grant cross-organization or platform-wide privileges.
var orgAdminPermissions = []string{
	"dashboard:read",
	"codes:read",
	"codes:generate",
	"codes:manage",
	"codes:export",
	"codes:import",
	"risk:read",
	"users:read",
	"users:manage",
	"schemes:write",
	"orgs:manage",
}

func mergePermissions(existing, additions []string) []string {
	seen := make(map[string]bool, len(existing)+len(additions))
	out := make([]string, 0, len(existing)+len(additions))
	for _, p := range existing {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range additions {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func removePermission(perms []string, drop string) []string {
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		if p != drop {
			out = append(out, p)
		}
	}
	return out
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

// orgCreatedBy returns the creator user ID for an organization (empty if none).
func (s *Server) orgCreatedBy(id string) string {
	if id == "" {
		return ""
	}
	var creator string
	_ = s.withStore(func(db *sql.DB) error {
		_ = db.QueryRow(`SELECT COALESCE(created_by,'') FROM organizations WHERE id = ?`, id).Scan(&creator)
		return nil
	})
	return creator
}

// canManageOrg reports whether the caller may modify the given organization.
// A platform super admin manages any org. Otherwise the caller must belong to
// that organization AND either hold "orgs:manage" or be its creator.
func (s *Server) canManageOrg(u *AuthedRequest, orgID string) bool {
	if u.isPlatformSuper() {
		return true
	}
	if orgID == "" || u.OrgID == "" || u.OrgID != orgID {
		return false
	}
	if u.hasPermission("orgs:manage") {
		return true
	}
	return s.orgCreatedBy(orgID) == u.UserID
}

// canManageUser reports whether the caller may read/mutate an account that
// currently belongs to targetOrg. Platform super admins manage all accounts.
// Non-super org admins may ONLY manage members inside their own organization —
// never personal accounts (targetOrg == "") or members of another organization.
func (s *Server) canManageUser(u *AuthedRequest, targetOrg string) bool {
	if u.isPlatformSuper() {
		return true
	}
	if !u.hasPermission("users:manage") {
		return false
	}
	if targetOrg == "" || u.OrgID == "" {
		return false
	}
	return u.OrgID == targetOrg
}

// orgName resolves an organization id to its display name (empty for "").
func (s *Server) orgName(id string) string {
	if id == "" {
		return ""
	}
	name := id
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
		rows, err := db.Query(`SELECT o.id, o.name, o.description, COALESCE(o.created_by,''), COALESCE(cu.username,''), o.created_at, COALESCE(o.open,0),
			(SELECT COUNT(*) FROM users u WHERE u.org_id = o.id) AS member_count
			FROM organizations o
			LEFT JOIN users cu ON cu.id = o.created_by
			ORDER BY o.created_at ASC, o.name ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var o Organization
			var open int
			if err := rows.Scan(&o.ID, &o.Name, &o.Description, &o.CreatedBy, &o.CreatedByName, &o.CreatedAt, &open, &o.MemberCount); err == nil {
				o.Open = open == 1
				orgs = append(orgs, o)
			}
		}
		return nil
	})
	return orgs
}

// listOrganizationsFor loads the organizations visible to the caller with
// per-row flags computed. Super admins see all organizations; other users only
// see their own organization (preventing cross-tenant org enumeration).
func (s *Server) listOrganizationsFor(u *AuthedRequest) []Organization {
	all := s.listOrganizations()
	isSuper := u.isPlatformSuper()
	out := make([]Organization, 0, len(all))
	for _, o := range all {
		isMember := u.OrgID != "" && o.ID == u.OrgID
		isOwner := o.CreatedBy != "" && o.CreatedBy == u.UserID
		if !isSuper && !isMember && !isOwner {
			continue
		}
		o.IsOwner = isOwner
		o.CanManage = isSuper || (isMember && (u.hasPermission("orgs:manage") || isOwner))
		o.CanDelete = o.CanManage
		out = append(out, o)
	}
	return out
}

// orgManageOnly gates a handler to callers who may manage the target org: a
// super admin (any org) or an org admin/creator on their own org. The target
// id is taken from the request's "{id}" path value.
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

// handleCreateOrganization lets any authenticated user create an organization
// (GitHub-style). A super admin creates organizations without changing their
// platform-wide status. A regular user who is not yet in an organization creates
// the organization, automatically joins it, and becomes its organization admin
// (with scoped org/member/scheme permissions so they can invite members).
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
	if name == "" || len([]rune(name)) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Organization name is required (max 128 chars)"})
		return
	}
	desc := strings.TrimSpace(req.Description)
	if len([]rune(desc)) > 255 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Organization description is too long (max 255 chars)"})
		return
	}
	isSuper := u.isPlatformSuper()
	if !isSuper && u.OrgID != "" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "You already belong to an organization. Leave or delete it before creating a new one.",
		})
		return
	}

	org := Organization{
		ID:            newID("org"),
		Name:          name,
		Description:   desc,
		CreatedBy:     u.UserID,
		CreatedByName: u.Username,
		CreatedAt:     nowISO(),
		Open:          false,
		IsOwner:       true,
		CanManage:     true,
		CanDelete:     true,
	}
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO organizations (id, name, description, created_by, created_at, open) VALUES (?,?,?,?,?,0)`,
			org.ID, org.Name, org.Description, org.CreatedBy, org.CreatedAt); err != nil {
			return err
		}
		if !isSuper {
			var curRole, curPermsJSON string
			if err := tx.QueryRowContext(r.Context(),
				`SELECT role, permissions_json FROM users WHERE id = ?`, u.UserID).
				Scan(&curRole, &curPermsJSON); err != nil {
				return err
			}
			nextRole := curRole
			if nextRole == "viewer" || nextRole == "" {
				nextRole = "operator"
			}
			nextPerms := mergePermissions(parseJSONArray(curPermsJSON), orgAdminPermissions)
			res, err := tx.ExecContext(r.Context(),
				`UPDATE users SET org_id = ?, role = ?, permissions_json = ? WHERE id = ? AND COALESCE(org_id,'') = ''`,
				org.ID, nextRole, marshalJSON(nextPerms), u.UserID)
			if err != nil {
				return err
			}
			if n, rErr := res.RowsAffected(); rErr != nil || n != 1 {
				return errAlreadyInOrg
			}
			org.MemberCount = 1
		}
		return tx.Commit()
	})
	if err == errAlreadyInOrg {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "You already belong to an organization"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Organization name already exists"})
		return
	}

	s.writeAudit(r, u, "orgs.create", org.ID, "success", "Created organization "+org.Name)
	resp := map[string]any{"organization": org}
	if !isSuper {
		if refreshed, loadErr := s.loadRPUser(r.Context(), u.UserID); loadErr == nil {
			if tok, tokErr := s.issueRPToken(refreshed); tokErr == nil {
				setSessionCookie(w, r, tok)
				resp["token"] = tok
			}
			resp["user"] = s.publicRPUser(r.Context(), refreshed)
		}
	}
	writeJSON(w, http.StatusCreated, resp)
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
		if err := db.QueryRow(`SELECT id, name, description, COALESCE(created_by,''), created_at FROM organizations WHERE id = ?`, id).
			Scan(&org.ID, &org.Name, &org.Description, &org.CreatedBy, &org.CreatedAt); err != nil {
			return err
		}
		if req.Name != nil {
			name := strings.TrimSpace(*req.Name)
			if name == "" || len([]rune(name)) > 128 {
				return fmt.Errorf("invalid name")
			}
			org.Name = name
		}
		if req.Description != nil {
			desc := strings.TrimSpace(*req.Description)
			if len([]rune(desc)) > 255 {
				return fmt.Errorf("description too long")
			}
			org.Description = desc
		}
		_, err := db.Exec(`UPDATE organizations SET name=?, description=? WHERE id=?`, org.Name, org.Description, org.ID)
		return err
	})
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Organization name already exists or is invalid"})
		return
	}
	org.IsOwner = org.CreatedBy != "" && org.CreatedBy == u.UserID
	org.CanManage = s.canManageOrg(u, org.ID)
	org.CanDelete = org.CanManage
	s.writeAudit(r, u, "orgs.update", org.ID, "success", "Updated organization "+org.Name)
	writeJSON(w, http.StatusOK, map[string]any{"organization": org})
}

// handleDeleteOrganization removes an organization. Its members become
// personal accounts (org_id = ""), active invitations are revoked, and org
// dealers are detached to platform-shared scope. Org-owned code schemes that
// have never issued codes are removed; schemes with issued codes are retired
// and detached from the org so historical codes stay 100% verifiable without
// deadlocking organization deletion.
func (s *Server) handleDeleteOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	now := nowISO()
	cfg := s.cfgMgr.Get()
	orgSchemeIssued := map[string]int{}
	for _, sc := range cfg.CodeSchemes {
		if sc.OwnerOrgID != id {
			continue
		}
		cnt, cntErr := s.schemeIssuedCount(sc.ID, sc.Prefix)
		if cntErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to inspect organization code schemes"})
			return
		}
		orgSchemeIssued[sc.ID] = cnt
	}
	var name string
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := tx.QueryRowContext(r.Context(), `SELECT name FROM organizations WHERE id = ?`, id).Scan(&name); err != nil {
			return err
		}
		// Drain non-super members first (SQLite single-connection rule) so we
		// can cleanly strip their org-scoped orgs:manage permission.
		type memberRow struct {
			id, permsJSON string
		}
		members := []memberRow{}
		rows, err := tx.QueryContext(r.Context(),
			`SELECT id, permissions_json FROM users WHERE org_id = ? AND role <> 'super_admin'`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m memberRow
			if rows.Scan(&m.id, &m.permsJSON) == nil {
				members = append(members, m)
			}
		}
		_ = rows.Close()
		for _, m := range members {
			cleaned := removePermission(parseJSONArray(m.permsJSON), "orgs:manage")
			if _, err := tx.ExecContext(r.Context(),
				`UPDATE users SET org_id = '', permissions_json = ? WHERE id = ?`,
				marshalJSON(cleaned), m.id); err != nil {
				return err
			}
		}
		// Clear org_id for any remaining members (e.g. super admins).
		if _, err := tx.ExecContext(r.Context(), `UPDATE users SET org_id = '' WHERE org_id = ?`, id); err != nil {
			return err
		}
		// Detach organization-owned dealers to platform-shared scope so historical
		// serial_codes referencing them remain intact.
		if _, err := tx.ExecContext(r.Context(), `UPDATE dealers SET org_id = '' WHERE org_id = ?`, id); err != nil {
			return err
		}
		// Revoke any active invitations targeting this organization.
		if _, err := tx.ExecContext(r.Context(),
			`UPDATE organization_invitations SET status = 'revoked', revoked_at = ?, revoked_by = ? WHERE org_id = ? AND status = 'active'`,
			now, u.UserID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM organizations WHERE id = ?`, id); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to delete organization"})
		return
	}

	removedSchemes := 0
	archivedSchemes := 0
	if len(orgSchemeIssued) > 0 {
		_ = s.cfgMgr.Update(func(c *config.Config) {
			next := make([]config.CodeScheme, 0, len(c.CodeSchemes))
			for _, sc := range c.CodeSchemes {
				if sc.OwnerOrgID != id {
					next = append(next, sc)
					continue
				}
				if orgSchemeIssued[sc.ID] == 0 {
					removedSchemes++
					continue
				}
				sc.Status = "retired"
				sc.OwnerOrgID = ""
				sc.UpdatedAt = now
				sc.UpdatedBy = u.Username
				archivedSchemes++
				next = append(next, sc)
			}
			c.CodeSchemes = next
		})
	}

	s.writeAudit(r, u, "orgs.delete", id, "success",
		fmt.Sprintf("Deleted organization %s; members returned to personal accounts (schemes removed=%d, archived=%d)", name, removedSchemes, archivedSchemes))
	resp := map[string]any{
		"ok":              true,
		"removedSchemes":  removedSchemes,
		"archivedSchemes": archivedSchemes,
	}
	if !u.isPlatformSuper() && u.OrgID == id {
		if refreshed, loadErr := s.loadRPUser(r.Context(), u.UserID); loadErr == nil {
			if tok, tokErr := s.issueRPToken(refreshed); tokErr == nil {
				setSessionCookie(w, r, tok)
				resp["token"] = tok
			}
			resp["user"] = s.publicRPUser(r.Context(), refreshed)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
