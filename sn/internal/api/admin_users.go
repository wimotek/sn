package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/wimotek/sn/internal/auth"
)

var errUserScopeDenied = fmt.Errorf("user is outside the caller's organization scope")

// ---------- Risk alerts ----------

func (s *Server) handleRiskAlerts(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	cfg := s.cfgMgr.Get()
	alerts := []RiskAlert{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT a.id, a.code, a.reason, a.severity, a.status, a.region_count, a.device_count, a.regions_json, a.detail, a.created_at, COALESCE(a.resolved_at,''), COALESCE(a.resolved_by,''), COALESCE(sc.product_name,''), COALESCE(sc.batch_no,'') FROM risk_alerts a LEFT JOIN serial_codes sc ON sc.code = a.code ORDER BY a.created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a RiskAlert
			var regionsJSON, resolvedAt, resolvedBy string
			if err := rows.Scan(&a.ID, &a.Code, &a.Reason, &a.Severity, &a.Status, &a.RegionCount, &a.DeviceCount, &regionsJSON, &a.Detail, &a.CreatedAt, &resolvedAt, &resolvedBy, &a.ProductName, &a.BatchNo); err == nil {
				a.Regions = parseJSONArray(regionsJSON)
				a.ResolvedAt, a.ResolvedBy = nullIfEmpty(resolvedAt), nullIfEmpty(resolvedBy)
				alerts = append(alerts, a)
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"alerts":             alerts,
		"rateLimitActiveIps": []any{},
		"thresholds": map[string]any{
			"regionThreshold":    cfg.RiskRegionThreshold,
			"deviceThreshold":    cfg.RiskDeviceThreshold,
			"rateLimitMaxReq":    cfg.RateLimitMaxReq,
			"rateLimitWindowSec": cfg.RateLimitWindowSec,
		},
	})
}

func (s *Server) handleRiskAlertUpdate(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Status     string `json:"status"`
		RevokeCode bool   `json:"revokeCode"`
	}
	_ = decodeJSON(r, &req)
	now := nowISO()
	var code, reason string
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := tx.QueryRowContext(r.Context(), `SELECT code, reason FROM risk_alerts WHERE id=?`, id).Scan(&code, &reason); err != nil {
			return err
		}
		if req.Status == "acknowledged" || req.Status == "resolved" || req.Status == "open" {
			if req.Status == "resolved" {
				_, _ = tx.ExecContext(r.Context(), `UPDATE risk_alerts SET status=?, resolved_at=?, resolved_by=? WHERE id=?`, req.Status, now, u.Username, id)
			} else {
				_, _ = tx.ExecContext(r.Context(), `UPDATE risk_alerts SET status=? WHERE id=?`, req.Status, id)
			}
		}
		if req.RevokeCode {
			_, _ = tx.ExecContext(r.Context(), `UPDATE serial_codes SET status='revoked', revoked_at=?, revoke_reason=? WHERE code=?`, now, "Revoked due to "+reason+" high-risk alert", code)
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Alert not found"})
		return
	}
	s.writeAudit(r, u, "risk.update", code, "success", fmt.Sprintf("Marked alert %s as %s", id, req.Status))
	writeJSON(w, http.StatusOK, map[string]any{"alert": map[string]any{"id": id, "code": code, "status": req.Status}})
}

func (s *Server) handleRiskRateLimitReset(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	// SQL cache rate-limit counters are keyed by sn:rl:* prefix.
	_ = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(), `DELETE FROM sql_cache WHERE cache_key LIKE 'sn:rl:%'`)
		return err
	})
	s.writeAudit(r, u, "risk.rate_limit_reset", "sliding_window", "success", "Cleared active IP rate-limit counters")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- Users ----------

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	users := []UserAccount{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, username, email, display_name, permissions_json, role, status, provider, created_at, COALESCE(last_login_at,''), COALESCE(group_id,'default'), COALESCE(org_id,'') FROM users ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var acc UserAccount
			var permsJSON, lastLogin string
			if err := rows.Scan(&acc.ID, &acc.Username, &acc.Email, &acc.DisplayName, &permsJSON, &acc.Role, &acc.Status, &acc.Provider, &acc.CreatedAt, &lastLogin, &acc.GroupID, &acc.OrgID); err == nil {
				if !u.isPlatformSuper() {
					if u.OrgID == "" {
						if acc.ID != u.UserID {
							continue
						}
					} else if acc.OrgID != u.OrgID {
						continue
					}
				}
				acc.Permissions = parseJSONArray(permsJSON)
				acc.LastLoginAt = nullIfEmpty(lastLogin)
				users = append(users, acc)
			}
		}
		return nil
	})
	for i := range users {
		s.enrichUser(&users[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":             users,
		"allowRegistration": s.cfgMgr.Get().AllowRegistration,
		"rolePermissions":   rolePermissions,
	})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Username      string   `json:"username"`
		Email         string   `json:"email"`
		DisplayName   string   `json:"displayName"`
		Password      string   `json:"password"`
		Role          string   `json:"role"`
		Permissions   []string `json:"permissions"`
		GroupID       string   `json:"groupId"`
		OrgID         string   `json:"orgId"`
		QuotaOverride *int     `json:"quotaOverride"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	cleanUser := strings.TrimSpace(req.Username)
	if len(cleanUser) < 3 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Username must be at least 3 characters"})
		return
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		email = cleanUser + "@sn-verify.io"
	}
	if !validEmail(email) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please provide a valid email address"})
		return
	}
	if s.emailTaken(email) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Email address is already in use"})
		return
	}
	if len(req.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password must be at least 8 characters"})
		return
	}
	if _, _, err := s.findUserByUsername(cleanUser); err == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Username already exists"})
		return
	}
	role := req.Role
	if !validRole(role) {
		role = "viewer"
	}
	perms := req.Permissions
	if len(perms) == 0 {
		perms = rolePermissions[role]
	}
	// Permission isolation: an admin may not grant a role or permission set
	// beyond what they themselves hold (super admin "*" excepted). This stops an
	// operator/auditor from minting a more powerful account than their own.
	if role == "super_admin" && !u.hasPermission("*") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may create another super admin"})
		return
	}
	if !permissionSubset(perms, u.Permissions) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cannot grant permissions you do not hold"})
		return
	}
	// Validate quota tier + optional per-user override. Only a super admin may
	// assign a non-default quota tier or override.
	groupID := strings.TrimSpace(req.GroupID)
	if groupID == "" {
		groupID = defaultGroupID
	}
	if !u.isPlatformSuper() && groupID != defaultGroupID {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may assign user quota groups"})
		return
	}
	// Organization (company/team) — a separate dimension from the quota tier.
	// Super admins may create personal accounts (orgId == "") or place users
	// directly into any existing organization. Non-super org admins create
	// members inside their own organization only.
	orgID := strings.TrimSpace(req.OrgID)
	if !u.isPlatformSuper() {
		if orgID == "" {
			orgID = u.OrgID
		}
		if orgID == "" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Create or join an organization before adding team members"})
			return
		}
		if !s.canManageOrg(u, orgID) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin or an admin of that organization can assign a user to it"})
			return
		}
	}
	override := quotaInheritSentinel
	if req.QuotaOverride != nil {
		if !u.hasPermission("*") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may set a per-user quota override"})
			return
		}
		if *req.QuotaOverride < -1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "quotaOverride must be -1 (inherit) or >= 0"})
			return
		}
		override = *req.QuotaOverride
	}
	// Ensure the group (and org, if specified) exist before creating the user.
	if !s.groupExists(groupID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown groupId"})
		return
	}
	if orgID != "" && !s.activeOrgExists(orgID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown or archived orgId"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
		return
	}
	display := strings.TrimSpace(req.DisplayName)
	if display == "" {
		display = cleanUser
	}
	acc := UserAccount{
		ID: newID("usr"), Username: cleanUser, Email: email, DisplayName: display,
		Role: role, Permissions: perms, Status: "active", Provider: "local", CreatedAt: nowISO(), LastLoginAt: nil,
		GroupID: groupID, OrgID: orgID, QuotaOverride: override, CodesCreated: 0,
	}
	err = s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(r.Context(),
			`INSERT INTO users (id, username, email, display_name, password_hash, role, permissions_json, status, provider, created_at, group_id, org_id, quota_override, codes_created) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,0)`,
			acc.ID, acc.Username, acc.Email, acc.DisplayName, hash, role, marshalJSON(perms), acc.Status, acc.Provider, acc.CreatedAt, groupID, orgID, override)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create user"})
		return
	}
	s.enrichUser(&acc)
	s.writeAudit(r, u, "users.create", acc.Username, "success", fmt.Sprintf("Created user %s (%s) org=%s group=%s", acc.Username, role, orgID, groupID))
	writeJSON(w, http.StatusCreated, map[string]any{"user": acc})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	var req struct {
		Role          string   `json:"role"`
		Status        string   `json:"status"`
		Permissions   []string `json:"permissions"`
		DisplayName   string   `json:"displayName"`
		GroupID       *string  `json:"groupId"`
		OrgID         *string  `json:"orgId"`
		QuotaOverride *int     `json:"quotaOverride"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if id == u.UserID && req.Status == "locked" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot lock your own active session account"})
		return
	}
	// Permission isolation: determine the effective permission set that would be
	// granted and ensure it does not exceed the caller's own holdings. An
	// operator/auditor cannot promote a peer to a more powerful account than
	// themselves, and only a super admin may confer super_admin.
	effectiveRole := ""
	effectivePerms := req.Permissions
	if validRole(req.Role) {
		effectiveRole = req.Role
		if len(req.Permissions) == 0 {
			effectivePerms = rolePermissions[req.Role]
		}
	}
	if effectiveRole == "super_admin" && !u.hasPermission("*") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may grant the super admin role"})
		return
	}
	if len(effectivePerms) > 0 && !permissionSubset(effectivePerms, u.Permissions) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cannot grant permissions you do not hold"})
		return
	}
	// Quota tier & per-user quota override are platform-level decisions:
	// ONLY a super admin may view or change them.
	if req.QuotaOverride != nil && !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may set a per-user quota override"})
		return
	}
	if req.QuotaOverride != nil && *req.QuotaOverride < -1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "quotaOverride must be -1 (inherit) or >= 0"})
		return
	}
	if req.GroupID != nil {
		if !u.isPlatformSuper() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may change user quota groups"})
			return
		}
		if !s.groupExists(strings.TrimSpace(*req.GroupID)) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown groupId"})
			return
		}
	}
	// Moving a user between organizations changes the scope of every scheme
	// they can see/use. An empty targetOrg detaches the user back to a personal
	// account; assigning to an organization requires managing that organization.
	if req.OrgID != nil {
		targetOrg := strings.TrimSpace(*req.OrgID)
		if targetOrg != "" {
			if !s.activeOrgExists(targetOrg) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown or archived orgId"})
				return
			}
			if !s.canManageOrg(u, targetOrg) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin or an admin of that organization can move a user to it"})
				return
			}
		}
	}
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var role, status, display, groupID, orgID string
		var permsJSON string
		var override int
		if err := tx.QueryRowContext(r.Context(), `SELECT role, status, permissions_json, display_name, group_id, COALESCE(org_id,''), quota_override FROM users WHERE id=?`, id).
			Scan(&role, &status, &permsJSON, &display, &groupID, &orgID, &override); err != nil {
			return err
		}
		// Never allow a non-super account to modify a platform super admin,
		// and enforce scope against the account's CURRENT organization.
		if (!u.isPlatformSuper() && role == "super_admin") || !s.canManageUser(u, orgID) {
			return errUserScopeDenied
		}
		if validRole(req.Role) {
			role = req.Role
			if len(req.Permissions) == 0 {
				permsJSON = marshalJSON(rolePermissions[role])
			}
		}
		if len(req.Permissions) > 0 {
			permsJSON = marshalJSON(req.Permissions)
		}
		if req.Status == "active" || req.Status == "locked" {
			status = req.Status
		}
		if strings.TrimSpace(req.DisplayName) != "" {
			display = strings.TrimSpace(req.DisplayName)
		}
		if req.GroupID != nil {
			groupID = strings.TrimSpace(*req.GroupID)
		}
		if req.OrgID != nil {
			nextOrg := strings.TrimSpace(*req.OrgID)
			if nextOrg == "" && orgID != "" && role != "super_admin" {
				// Detaching a member from an org also revokes their org-scoped admin permission.
				permsJSON = marshalJSON(removePermission(parseJSONArray(permsJSON), "orgs:manage"))
			}
			orgID = nextOrg
		}
		if req.QuotaOverride != nil {
			override = *req.QuotaOverride
		}
		_, _ = tx.ExecContext(r.Context(), `UPDATE users SET role=?, status=?, permissions_json=?, display_name=?, group_id=?, org_id=?, quota_override=? WHERE id=?`,
			role, status, permsJSON, display, groupID, orgID, override, id)
		return tx.Commit()
	})
	if err == errUserScopeDenied {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "You may only manage users in your own organization"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "User not found"})
		return
	}
	s.writeAudit(r, u, "users.update", id, "success", fmt.Sprintf("Updated user: role=%s, status=%s, org=%v", req.Role, req.Status, req.OrgID))
	var acc UserAccount
	_ = s.withStore(func(db *sql.DB) error {
		var permsJSON, lastLogin string
		err := db.QueryRow(`SELECT id, username, email, display_name, permissions_json, role, status, provider, created_at, COALESCE(last_login_at,''), COALESCE(group_id,'default'), COALESCE(org_id,''), quota_override, codes_created FROM users WHERE id=?`, id).
			Scan(&acc.ID, &acc.Username, &acc.Email, &acc.DisplayName, &permsJSON, &acc.Role, &acc.Status, &acc.Provider, &acc.CreatedAt, &lastLogin, &acc.GroupID, &acc.OrgID, &acc.QuotaOverride, &acc.CodesCreated)
		if err == nil {
			acc.Permissions = parseJSONArray(permsJSON)
			acc.LastLoginAt = nullIfEmpty(lastLogin)
		}
		return err
	})
	s.enrichUser(&acc)
	writeJSON(w, http.StatusOK, map[string]any{"user": acc})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := r.PathValue("id")
	if id == u.UserID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot delete your own account"})
		return
	}
	var username, targetRole, targetOrg string
	var ownedOrgsToArchive []string
	var blockedOrgName string
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT username, role, COALESCE(org_id,'') FROM users WHERE id=?`, id).Scan(&username, &targetRole, &targetOrg); err != nil {
			return err
		}
		if (!u.isPlatformSuper() && targetRole == "super_admin") || !s.canManageUser(u, targetOrg) {
			return errUserScopeDenied
		}
		// Inspect active organizations created by this user before deleting.
		type ownedOrg struct {
			id, name string
		}
		owned := []ownedOrg{}
		rows, err := db.Query(`SELECT id, name FROM organizations WHERE created_by = ? AND COALESCE(NULLIF(status,''),'active') <> 'archived'`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var o ownedOrg
			if rows.Scan(&o.id, &o.name) == nil {
				owned = append(owned, o)
			}
		}
		_ = rows.Close()
		for _, o := range owned {
			var otherMembers int
			_ = db.QueryRow(`SELECT COUNT(*) FROM users WHERE org_id = ? AND id <> ?`, o.id, id).Scan(&otherMembers)
			if otherMembers > 0 {
				blockedOrgName = o.name
				return nil
			}
			ownedOrgsToArchive = append(ownedOrgsToArchive, o.id)
		}
		return nil
	})
	if err == errUserScopeDenied {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "You may only manage users in your own organization"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "User not found"})
		return
	}
	if blockedOrgName != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": fmt.Sprintf("Account is the creator of active organization %q which still has other members. Transfer ownership or archive the organization first.", blockedOrgName),
			"code":  "org_owner_has_members",
		})
		return
	}
	// Auto-archive any sole-member active organizations created by this user so
	// their dealers & code schemes move safely into super-admin archived custody.
	for _, orgID := range ownedOrgsToArchive {
		_, _ = s.archiveOrganization(r.Context(), orgID, u.UserID, u.Username, 30)
	}
	err = s.withStore(func(db *sql.DB) error {
		_, e := db.ExecContext(r.Context(), `DELETE FROM users WHERE id=?`, id)
		return e
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to delete user"})
		return
	}
	s.writeAudit(r, u, "users.delete", username, "success",
		fmt.Sprintf("Deleted user account %s (auto-archived orgs=%d)", username, len(ownedOrgsToArchive)))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "autoArchivedOrgs": ownedOrgsToArchive})
}
