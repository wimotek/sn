package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// invitations.go implements invite-only organization membership. Open
// self-service registration is deliberately no longer possible for non-default
// organizations: an org admin creates a single-purpose token bound to one org,
// role and permission set, and the public registration endpoint consumes it.
// Only the token hash is persisted.

var errInvitationUnavailable = fmt.Errorf("invitation unavailable")

// OrgInvitation is the console-facing view of an invitation. Token is returned
// exactly once, on creation; tokenHash is never serialized.
type OrgInvitation struct {
	ID            string   `json:"id"`
	OrgID         string   `json:"orgId"`
	OrgName       string   `json:"orgName,omitempty"`
	Email         string   `json:"email"`
	Role          string   `json:"role"`
	Permissions   []string `json:"permissions"`
	CreatedBy     string   `json:"createdBy"`
	CreatedByName string   `json:"createdByName"`
	CreatedAt     string   `json:"createdAt"`
	ExpiresAt     string   `json:"expiresAt"`
	MaxUses       int      `json:"maxUses"`
	UsedCount     int      `json:"usedCount"`
	Status        string   `json:"status"`
	Token         string   `json:"token,omitempty"`
	tokenHash     string
}

const invitationColumns = `id, org_id, email, role, permissions_json, created_by, created_by_name,
	created_at, expires_at, max_uses, used_count, status`

func hashInvitationToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", sum[:])
}

func scanInvitation(scanner interface{ Scan(...any) error }) (OrgInvitation, error) {
	var inv OrgInvitation
	var perms string
	err := scanner.Scan(&inv.ID, &inv.OrgID, &inv.Email, &inv.Role, &perms,
		&inv.CreatedBy, &inv.CreatedByName, &inv.CreatedAt, &inv.ExpiresAt,
		&inv.MaxUses, &inv.UsedCount, &inv.Status)
	inv.Permissions = parseJSONArray(perms)
	return inv, err
}

// invitationStatus derives the effective status for display. Expired and
// fully-used invites are reported as "expired" without mutating the row.
func invitationStatus(inv OrgInvitation, now string) string {
	if inv.Status == "active" && (inv.UsedCount >= inv.MaxUses || inv.ExpiresAt <= now) {
		return "expired"
	}
	return inv.Status
}

// lookupInvitationByToken resolves a raw token and rejects expired, exhausted
// or revoked invitations. It is used both by the public preview and by the
// registration endpoint (which re-checks inside a transaction before use).
func (s *Server) lookupInvitationByToken(raw string) (OrgInvitation, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return OrgInvitation{}, false
	}
	hash := hashInvitationToken(raw)
	var inv OrgInvitation
	found := true
	_ = s.withStore(func(db *sql.DB) error {
		row := db.QueryRow(`SELECT `+invitationColumns+` FROM organization_invitations WHERE token_hash = ?`, hash)
		loaded, err := scanInvitation(row)
		if err != nil {
			found = false
			return nil
		}
		inv = loaded
		return nil
	})
	if !found {
		return OrgInvitation{}, false
	}
	inv.tokenHash = hash
	now := nowISO()
	if inv.Status != "active" || inv.UsedCount >= inv.MaxUses || inv.ExpiresAt <= now {
		return OrgInvitation{}, false
	}
	return inv, true
}

// consumeInvitationTx atomically increments the usage counter. The conditional
// UPDATE is the race guard: concurrent registrations with the same token can
// only succeed up to max_uses, even without DB-level SELECT ... FOR UPDATE.
func consumeInvitationTx(ctx context.Context, tx *sql.Tx, inv OrgInvitation, now string) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE organization_invitations SET used_count = used_count + 1
		 WHERE id = ? AND status = 'active' AND used_count < max_uses AND expires_at > ?`,
		inv.ID, now)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errInvitationUnavailable
	}
	return nil
}

func (s *Server) handleCreateInvitation(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	orgID := r.PathValue("id")
	if !u.isPlatformSuper() && !u.hasPermission("users:manage") && !s.canManageOrg(u, orgID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Organization admin or users:manage permission is required to invite members"})
		return
	}
	var req struct {
		Email          string   `json:"email"`
		Role           string   `json:"role"`
		Permissions    []string `json:"permissions"`
		ExpiresInHours int      `json:"expiresInHours"`
		MaxUses        int      `json:"maxUses"`
		SendEmail      bool     `json:"sendEmail"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "viewer"
	}
	if !validRole(role) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown role"})
		return
	}
	if role == "super_admin" && !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may invite another super admin"})
		return
	}
	perms := req.Permissions
	if len(perms) == 0 {
		perms = rolePermissions[role]
	}
	if !permissionSubset(perms, u.Permissions) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Cannot grant permissions you do not hold"})
		return
	}
	email := strings.TrimSpace(req.Email)
	if email != "" && !validEmail(email) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please provide a valid email address"})
		return
	}
	if req.SendEmail && email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "An email address is required when sending the invitation by email",
			"code":  "email_required",
		})
		return
	}
	hours := req.ExpiresInHours
	if hours <= 0 {
		hours = 168 // 7 days, matching the familiar GitHub invitation window
	}
	if hours > 720 {
		hours = 720
	}
	maxUses := req.MaxUses
	if maxUses <= 0 {
		maxUses = 1
	}
	if maxUses > 100 {
		maxUses = 100
	}
	now := time.Now().UTC()
	raw := randomHex(24)
	inv := OrgInvitation{
		ID: newID("invite"), OrgID: orgID, Email: email, Role: role, Permissions: perms,
		CreatedBy: u.UserID, CreatedByName: u.Username, CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(time.Duration(hours) * time.Hour).Format(time.RFC3339),
		MaxUses:   maxUses, UsedCount: 0, Status: "active", Token: raw,
	}
	hash := hashInvitationToken(raw)
	err := s.withStore(func(db *sql.DB) error {
		_, err := db.Exec(`INSERT INTO organization_invitations
			(id, org_id, token_hash, email, role, permissions_json, created_by, created_by_name,
			 created_at, expires_at, max_uses, used_count, status)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,0,'active')`,
			inv.ID, inv.OrgID, hash, inv.Email, inv.Role, marshalJSON(perms),
			inv.CreatedBy, inv.CreatedByName, inv.CreatedAt, inv.ExpiresAt, inv.MaxUses)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create invitation"})
		return
	}
	inv.OrgName = s.orgName(orgID)
	s.writeAudit(r, u, "orgs.invite.create", inv.ID, "success",
		fmt.Sprintf("Created invitation for org %s role %s maxUses=%d", orgID, role, maxUses))
	// Email delivery is best-effort: the invitation is already valid, so a relay
	// outage must not roll it back or hide the copyable link from the admin.
	emailSent := false
	emailError := ""
	if req.SendEmail {
		emailError = s.sendInvitationEmail(r, u, inv)
		emailSent = emailError == ""
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invitation": inv, "emailSent": emailSent, "emailError": emailError,
	})
}

func (s *Server) handleListInvitations(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	orgID := r.PathValue("id")
	invites := []OrgInvitation{}
	err := s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT `+invitationColumns+` FROM organization_invitations WHERE org_id = ? ORDER BY created_at DESC`, orgID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			inv, err := scanInvitation(rows)
			if err == nil {
				invites = append(invites, inv)
			}
		}
		return nil
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list invitations"})
		return
	}
	now := nowISO()
	orgName := s.orgName(orgID)
	for i := range invites {
		invites[i].OrgName = orgName
		invites[i].Status = invitationStatus(invites[i], now)
		invites[i].tokenHash = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": invites})
}

func (s *Server) handleRevokeInvitation(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	orgID, inviteID := r.PathValue("id"), r.PathValue("inviteId")
	var revokedAt string
	err := s.withStore(func(db *sql.DB) error {
		revokedAt = nowISO()
		res, err := db.Exec(`UPDATE organization_invitations
			SET status='revoked', revoked_at=?, revoked_by=?
			WHERE id=? AND org_id=? AND status='active'`, revokedAt, u.UserID, inviteID, orgID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return sql.ErrNoRows
		}
		return err
	})
	if err == sql.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Invitation not found or already revoked"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to revoke invitation"})
		return
	}
	s.writeAudit(r, u, "orgs.invite.revoke", inviteID, "success", "Revoked invitation for org "+orgID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revokedAt": revokedAt})
}

// handleInvitationPreview is public but token-gated: without a valid token it
// reveals nothing, so organization names are not enumerable.
func (s *Server) handleInvitationPreview(w http.ResponseWriter, r *http.Request) {
	inv, ok := s.lookupInvitationByToken(r.PathValue("token"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Invitation is invalid, expired or already used"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"invitation": map[string]any{
			"orgId": inv.OrgID, "orgName": s.orgName(inv.OrgID), "role": inv.Role,
			"email": inv.Email, "expiresAt": inv.ExpiresAt, "maxUses": inv.MaxUses,
			"usedCount": inv.UsedCount,
		},
	})
}

// handleAcceptInvitation lets an already-registered authenticated user without
// an organization accept a valid invitation link (GitHub-style).
func (s *Server) handleAcceptInvitation(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if u.isPlatformSuper() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Super admin already has platform-wide access to all organizations"})
		return
	}
	if u.OrgID != "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Your account already belongs to an organization"})
		return
	}
	inv, ok := s.lookupInvitationByToken(r.PathValue("token"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invitation is invalid, expired or already used"})
		return
	}
	if !s.activeOrgExists(inv.OrgID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Target organization no longer exists or has been archived"})
		return
	}
	var userEmail string
	if err := s.withStore(func(db *sql.DB) error {
		return db.QueryRowContext(r.Context(), `SELECT COALESCE(email,'') FROM users WHERE id = ?`, u.UserID).Scan(&userEmail)
	}); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Account not found"})
		return
	}
	if inv.Email != "" && !strings.EqualFold(inv.Email, strings.TrimSpace(userEmail)) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "This invitation is bound to a different email address"})
		return
	}
	now := nowISO()
	err := s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := consumeInvitationTx(r.Context(), tx, inv, now); err != nil {
			return err
		}
		res, err := tx.ExecContext(r.Context(),
			`UPDATE users SET org_id = ?, role = ?, permissions_json = ? WHERE id = ? AND COALESCE(org_id,'') = ''`,
			inv.OrgID, inv.Role, marshalJSON(inv.Permissions), u.UserID)
		if err != nil {
			return err
		}
		if n, rErr := res.RowsAffected(); rErr != nil || n != 1 {
			return errAlreadyInOrg
		}
		return tx.Commit()
	})
	if err == errInvitationUnavailable {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invitation is invalid, expired or already used"})
		return
	}
	if err == errAlreadyInOrg {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Your account already belongs to an organization"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to accept invitation"})
		return
	}
	orgName := s.orgName(inv.OrgID)
	s.writeAudit(r, u, "orgs.invite.accept", inv.ID, "success",
		fmt.Sprintf("Accepted invitation to org %s (%s) with role %s", orgName, inv.OrgID, inv.Role))
	resp := map[string]any{
		"ok":      true,
		"orgId":   inv.OrgID,
		"orgName": orgName,
	}
	if refreshed, loadErr := s.loadRPUser(r.Context(), u.UserID); loadErr == nil {
		if tok, tokErr := s.issueRPToken(refreshed); tokErr == nil {
			setSessionCookie(w, r, tok)
			resp["token"] = tok
		}
		resp["user"] = s.publicRPUser(r.Context(), refreshed)
	}
	writeJSON(w, http.StatusOK, resp)
}
