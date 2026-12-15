package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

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
	DealerCount   int    `json:"dealerCount"`
	SchemeCount   int    `json:"schemeCount"`
	Status        string `json:"status"` // active | archived
	ArchivedAt    string `json:"archivedAt,omitempty"`
	ArchivedBy    string `json:"archivedBy,omitempty"`
	PurgeAfter    string `json:"purgeAfter,omitempty"`
	// Open is retained for schema compatibility (always false; membership is invite-only).
	Open         bool             `json:"open"`
	CustomPortal *OrgCustomPortal `json:"customPortal,omitempty"`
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

// orgExists reports whether an organization id exists (active or archived).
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

// activeOrgExists reports whether an organization exists and is not archived.
func (s *Server) activeOrgExists(id string) bool {
	if id == "" {
		return false
	}
	var one int
	found := true
	_ = s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT 1 FROM organizations WHERE id = ? AND COALESCE(status,'active') <> 'archived'`, id).Scan(&one); err != nil {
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
// that active organization AND either hold "orgs:manage" or be its creator.
func (s *Server) canManageOrg(u *AuthedRequest, orgID string) bool {
	if u.isPlatformSuper() {
		return true
	}
	if orgID == "" || u.OrgID == "" || u.OrgID != orgID {
		return false
	}
	if !s.activeOrgExists(orgID) {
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

// listOrganizations loads all organizations with live member, dealer and scheme counts.
func (s *Server) listOrganizations() []Organization {
	orgs := []Organization{}
	cfg := s.cfgMgr.Get()
	schemeCountByOrg := map[string]int{}
	for _, sc := range cfg.CodeSchemes {
		if sc.OwnerOrgID != "" {
			schemeCountByOrg[sc.OwnerOrgID]++
		} else if sc.IsArchived() && sc.ArchivedFromOrgID != "" {
			schemeCountByOrg[sc.ArchivedFromOrgID]++
		}
	}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT o.id, o.name, o.description, COALESCE(o.created_by,''), COALESCE(cu.username,''), o.created_at, COALESCE(o.open,0),
			COALESCE(NULLIF(o.status,''), 'active'), COALESCE(o.archived_at,''), COALESCE(o.archived_by,''), COALESCE(o.purge_after,''),
			COALESCE(o.custom_portal_json,''),
			(SELECT COUNT(*) FROM users u WHERE u.org_id = o.id) AS member_count,
			(SELECT COUNT(*) FROM dealers d WHERE d.org_id = o.id OR (d.contract_status = 'archived' AND d.archived_from_org_id = o.id)) AS dealer_count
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
			var portalJSON string
			if err := rows.Scan(&o.ID, &o.Name, &o.Description, &o.CreatedBy, &o.CreatedByName, &o.CreatedAt, &open,
				&o.Status, &o.ArchivedAt, &o.ArchivedBy, &o.PurgeAfter, &portalJSON, &o.MemberCount, &o.DealerCount); err == nil {
				o.Open = open == 1
				o.SchemeCount = schemeCountByOrg[o.ID]
				o.CustomPortal = parseOrgCustomPortal(portalJSON, o.Name, cfg.IssuerURL)
				orgs = append(orgs, o)
			}
		}
		return nil
	})
	return orgs
}

func (s *Server) getOrganizationFor(u *AuthedRequest, orgID string) (Organization, bool) {
	for _, o := range s.listOrganizationsFor(u) {
		if o.ID == orgID {
			return o, true
		}
	}
	return Organization{}, false
}

// listOrganizationsFor loads the organizations visible to the caller with
// per-row flags computed. Super admins see all organizations (including archived);
// other users only see their own active organization.
func (s *Server) listOrganizationsFor(u *AuthedRequest) []Organization {
	all := s.listOrganizations()
	isSuper := u.isPlatformSuper()
	out := make([]Organization, 0, len(all))
	for _, o := range all {
		isMember := u.OrgID != "" && o.ID == u.OrgID
		isOwner := o.CreatedBy != "" && o.CreatedBy == u.UserID
		if !isSuper {
			if o.Status == "archived" || (!isMember && !isOwner) {
				continue
			}
		}
		o.IsOwner = isOwner
		o.CanManage = isSuper || (isMember && o.Status != "archived" && (u.hasPermission("orgs:manage") || isOwner))
		o.CanDelete = o.CanManage
		out = append(out, o)
	}
	return out
}

// orgManageOnly gates a handler to callers who may manage the target org: a
// super admin (any org) or an org admin/creator on their own active org.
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
		Status:        "active",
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
			`INSERT INTO organizations (id, name, description, created_by, created_at, open, status, archived_at, archived_by, purge_after) VALUES (?,?,?,?,?,0,'active','','','')`,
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

type orgArchiveOutcome struct {
	OrgName         string
	PurgeAfter      string
	ArchivedDealers int
	ArchivedSchemes int
}

// archiveOrganization performs soft-archiving of an organization and moves all
// its dealers and code schemes into super-admin archived custody (never shared
// with other tenants, while keeping every historical issued code verifiable).
func (s *Server) archiveOrganization(ctx context.Context, orgID, actorID, actorUsername string, retentionDays int) (orgArchiveOutcome, error) {
	if retentionDays < 7 {
		retentionDays = 30
	}
	if retentionDays > 365 {
		retentionDays = 365
	}
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339)
	purgeAfter := nowTime.Add(time.Duration(retentionDays) * 24 * time.Hour).Format(time.RFC3339)
	out := orgArchiveOutcome{PurgeAfter: purgeAfter}

	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT name, COALESCE(NULLIF(status,''),'active') FROM organizations WHERE id = ?`, orgID).Scan(&out.OrgName, &status); err != nil {
			return err
		}
		// Drain non-super members first (SQLite single-connection rule) so we
		// can cleanly strip their org-scoped orgs:manage permission.
		type memberRow struct {
			id, permsJSON string
		}
		members := []memberRow{}
		rows, err := tx.QueryContext(ctx,
			`SELECT id, permissions_json FROM users WHERE org_id = ? AND role <> 'super_admin'`, orgID)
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
			if _, err := tx.ExecContext(ctx,
				`UPDATE users SET org_id = '', permissions_json = ? WHERE id = ?`,
				marshalJSON(cleaned), m.id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET org_id = '' WHERE org_id = ?`, orgID); err != nil {
			return err
		}
		// Move all organization-owned dealers into super-admin archived custody
		// (NEVER platform-shared). Historical serial_codes keep their dealer_id.
		if res, err := tx.ExecContext(ctx,
			`UPDATE dealers SET contract_status = 'archived', archived_from_org_id = ?, archived_from_org_name = ?, archived_at = ?, org_id = '' WHERE org_id = ?`,
			orgID, out.OrgName, now, orgID); err != nil {
			return err
		} else if n, _ := res.RowsAffected(); n > 0 {
			out.ArchivedDealers = int(n)
		}
		// Revoke any active invitations targeting this organization.
		if _, err := tx.ExecContext(ctx,
			`UPDATE organization_invitations SET status = 'revoked', revoked_at = ?, revoked_by = ? WHERE org_id = ? AND status = 'active'`,
			now, actorID, orgID); err != nil {
			return err
		}
		// Soft-archive the organization with a retention window.
		if _, err := tx.ExecContext(ctx,
			`UPDATE organizations SET status = 'archived', archived_at = ?, archived_by = ?, purge_after = ? WHERE id = ?`,
			now, actorUsername, purgeAfter, orgID); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		return out, err
	}

	// Move all organization-owned code schemes into super-admin archived custody.
	// They stay in the registry so historical codes remain 100% verifiable,
	// cannot be seen or generated under by any non-super tenant, and can be
	// reassigned to another active organization (or purged if unused) by a super admin.
	_ = s.cfgMgr.Update(func(c *config.Config) {
		next := make([]config.CodeScheme, 0, len(c.CodeSchemes))
		for _, sc := range c.CodeSchemes {
			if sc.OwnerOrgID == orgID {
				sc.Status = "archived"
				sc.ArchivedFromOrgID = orgID
				sc.ArchivedFromOrgName = out.OrgName
				sc.ArchivedAt = now
				sc.OwnerOrgID = ""
				sc.OwnerUserID = ""
				sc.UpdatedAt = now
				sc.UpdatedBy = actorUsername
				out.ArchivedSchemes++
			}
			next = append(next, sc)
		}
		c.CodeSchemes = next
	})
	return out, nil
}

// handleDeleteOrganization soft-archives an organization with a retention window
// (default 30 days). Members become personal accounts, active invitations are
// revoked, and org dealers & code schemes move into super-admin archived custody.
func (s *Server) handleDeleteOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		RetentionDays int `json:"retentionDays"`
	}
	_ = decodeJSON(r, &req)
	days := req.RetentionDays
	if days == 0 {
		days = 30
	}
	outcome, err := s.archiveOrganization(r.Context(), id, u.UserID, u.Username, days)
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to archive organization"})
		return
	}

	s.writeAudit(r, u, "orgs.archive", id, "success",
		fmt.Sprintf("Archived organization %s (retention until %s; archived dealers=%d, archived schemes=%d)",
			outcome.OrgName, outcome.PurgeAfter, outcome.ArchivedDealers, outcome.ArchivedSchemes))
	resp := map[string]any{
		"ok":              true,
		"archived":        true,
		"purgeAfter":      outcome.PurgeAfter,
		"archivedDealers": outcome.ArchivedDealers,
		"archivedSchemes": outcome.ArchivedSchemes,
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

// handleTransferOrgOwner transfers organization ownership to another active
// member of the same organization (required before removing an org creator when
// other active members remain).
func (s *Server) handleTransferOrgOwner(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		NewOwnerUserID string `json:"newOwnerUserId"`
	}
	if decodeJSON(r, &req) != nil || strings.TrimSpace(req.NewOwnerUserID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "newOwnerUserId is required"})
		return
	}
	targetID := strings.TrimSpace(req.NewOwnerUserID)
	if !s.activeOrgExists(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Cannot transfer ownership of an archived organization"})
		return
	}
	var targetUsername string
	var notMember bool
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var targetOrg, targetStatus, permsJSON string
		err = tx.QueryRowContext(r.Context(),
			`SELECT username, COALESCE(org_id,''), status, permissions_json FROM users WHERE id = ?`, targetID).
			Scan(&targetUsername, &targetOrg, &targetStatus, &permsJSON)
		if err == sql.ErrNoRows || targetOrg != id || targetStatus != "active" {
			notMember = true
			return nil
		}
		if err != nil {
			return err
		}
		nextPerms := mergePermissions(parseJSONArray(permsJSON), orgAdminPermissions)
		if _, err := tx.ExecContext(r.Context(), `UPDATE organizations SET created_by = ? WHERE id = ?`, targetID, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `UPDATE users SET permissions_json = ? WHERE id = ?`, marshalJSON(nextPerms), targetID); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to transfer organization ownership"})
		return
	}
	if notMember {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Target user must be an active member of this organization"})
		return
	}
	s.writeAudit(r, u, "orgs.transfer_owner", id, "success", fmt.Sprintf("Transferred ownership of org %s to %s", id, targetUsername))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "newOwnerUserId": targetID, "newOwnerUsername": targetUsername})
}

// handleRestoreOrganization lets a super admin restore an archived organization
// back to active status. Archived dealers & schemes remain under super-admin
// custody until explicitly reassigned so reactivation is deliberate.
func (s *Server) handleRestoreOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may restore archived organizations"})
		return
	}
	id := r.PathValue("id")
	var orgName string
	notFound, notArchived := false, false
	err := s.withStore(func(db *sql.DB) error {
		var status string
		err := db.QueryRowContext(r.Context(), `SELECT name, COALESCE(NULLIF(status,''),'active') FROM organizations WHERE id = ?`, id).Scan(&orgName, &status)
		if err == sql.ErrNoRows {
			notFound = true
			return nil
		}
		if err != nil {
			return err
		}
		if status != "archived" {
			notArchived = true
			return nil
		}
		_, err = db.ExecContext(r.Context(),
			`UPDATE organizations SET status = 'active', archived_at = '', archived_by = '', purge_after = '' WHERE id = ?`, id)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to restore organization"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
		return
	}
	if notArchived {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Organization is already active"})
		return
	}
	s.writeAudit(r, u, "orgs.restore", id, "success", "Restored archived organization "+orgName)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "status": "active"})
}

// handlePurgeOrganization permanently removes an archived organization record
// and any unused (0-code) archived dealers/schemes originating from it. Items
// still referenced by historical serial codes are preserved in super-admin
// archived custody so public verification and compliance records never break.
func (s *Server) handlePurgeOrganization(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may purge archived organizations"})
		return
	}
	id := r.PathValue("id")
	var orgName, status string
	notFound := false
	err := s.withStore(func(db *sql.DB) error {
		err := db.QueryRowContext(r.Context(), `SELECT name, COALESCE(NULLIF(status,''),'active') FROM organizations WHERE id = ?`, id).Scan(&orgName, &status)
		if err == sql.ErrNoRows {
			notFound = true
			return nil
		}
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to inspect organization"})
		return
	}
	if notFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
		return
	}
	if status != "archived" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Archive the organization before purging it"})
		return
	}

	// Inspect archived schemes originating from this org.
	cfg := s.cfgMgr.Get()
	removableSchemes := map[string]bool{}
	preservedSchemes := 0
	for _, sc := range cfg.CodeSchemes {
		if !sc.IsArchived() || sc.ArchivedFromOrgID != id {
			continue
		}
		cnt, cntErr := s.schemeIssuedCount(sc.ID, sc.Prefix)
		if cntErr == nil && cnt == 0 {
			removableSchemes[sc.ID] = true
		} else {
			preservedSchemes++
		}
	}

	purgedDealers, preservedDealers := 0, 0
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		type dRow struct {
			id    string
			codes int
		}
		dRows := []dRow{}
		rows, err := tx.QueryContext(r.Context(),
			`SELECT d.id, (SELECT COUNT(*) FROM serial_codes sc WHERE sc.dealer_id = d.id)
			 FROM dealers d WHERE d.contract_status = 'archived' AND d.archived_from_org_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var dr dRow
			if rows.Scan(&dr.id, &dr.codes) == nil {
				dRows = append(dRows, dr)
			}
		}
		_ = rows.Close()
		for _, dr := range dRows {
			if dr.codes == 0 {
				if _, err := tx.ExecContext(r.Context(), `DELETE FROM dealers WHERE id = ?`, dr.id); err != nil {
					return err
				}
				purgedDealers++
			} else {
				preservedDealers++
			}
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM organization_invitations WHERE org_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM organizations WHERE id = ?`, id); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to purge archived organization"})
		return
	}

	purgedSchemes := 0
	if len(removableSchemes) > 0 {
		_ = s.cfgMgr.Update(func(c *config.Config) {
			next := make([]config.CodeScheme, 0, len(c.CodeSchemes))
			for _, sc := range c.CodeSchemes {
				if removableSchemes[sc.ID] {
					purgedSchemes++
					continue
				}
				next = append(next, sc)
			}
			c.CodeSchemes = next
		})
	}
	s.writeAudit(r, u, "orgs.purge", id, "success",
		fmt.Sprintf("Purged archived organization %s (dealers purged=%d preserved=%d; schemes purged=%d preserved=%d)",
			orgName, purgedDealers, preservedDealers, purgedSchemes, preservedSchemes))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"purgedDealers":    purgedDealers,
		"preservedDealers": preservedDealers,
		"purgedSchemes":    purgedSchemes,
		"preservedSchemes": preservedSchemes,
	})
}
