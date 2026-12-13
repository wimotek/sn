package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// errQuotaExceeded is returned from the generation transaction when the
// lifetime cap would be breached; the handler maps it to HTTP 403.
var errQuotaExceeded = errors.New("quota exceeded")

// quota.go implements flat quota tiers ("user groups"). A group carries a
// default lifetime code quota; a user may override it individually. super_admin
// is always unlimited. Quota values: -1 = unlimited, >= 0 = lifetime cap.

const (
	quotaUnlimited       = -1
	defaultGroupID       = "default"
	quotaInheritSentinel = -1 // users.quota_override = -1 means "inherit group"
)

// quotaSnapshot is the resolved quota state for one user.
type quotaSnapshot struct {
	GroupID       string
	GroupName     string
	QuotaOverride int
	CodesCreated  int
	Quota         int // effective cap
	QuotaLeft     int // effective remaining (-1 = unlimited)
}

// resolveQuota loads a user's quota state from the DB. Missing group / unknown
// user gracefully falls back to the default group with an unlimited cap.
func (s *Server) resolveQuota(userID, role, groupID string, override int) quotaSnapshot {
	q := quotaSnapshot{
		GroupID:       groupID,
		QuotaOverride: override,
		Quota:         quotaUnlimited,
		QuotaLeft:     quotaUnlimited,
	}
	if q.GroupID == "" || q.GroupID == "-" {
		q.GroupID = defaultGroupID
	}
	// super_admin is always unlimited; no need to hit the DB.
	if role == "super_admin" {
		q.GroupName = "Super Admin"
		return q
	}
	_ = s.withStore(func(db *sql.DB) error {
		// Lifetime counter is authoritative from the users row.
		_ = db.QueryRow(`SELECT codes_created FROM users WHERE id = ?`, userID).Scan(&q.CodesCreated)
		var groupQuota int
		if err := db.QueryRow(`SELECT name, quota FROM user_groups WHERE id = ?`, q.GroupID).
			Scan(&q.GroupName, &groupQuota); err != nil {
			// Unknown group: fall back to default group.
			_ = db.QueryRow(`SELECT name, quota FROM user_groups WHERE id = ?`, defaultGroupID).
				Scan(&q.GroupName, &groupQuota)
			q.GroupID = defaultGroupID
		}
		q.Quota = groupQuota
		if override >= 0 {
			q.Quota = override
		}
		if q.Quota >= 0 {
			left := q.Quota - q.CodesCreated
			if left < 0 {
				left = 0
			}
			q.QuotaLeft = left
		}
		return nil
	})
	return q
}

// enrichUser fills quota + organization fields on a UserAccount for API
// responses.
func (s *Server) enrichUser(u *UserAccount) {
	q := s.resolveQuota(u.ID, u.Role, u.GroupID, u.QuotaOverride)
	u.GroupID = q.GroupID
	u.GroupName = q.GroupName
	u.CodesCreated = q.CodesCreated
	u.Quota = q.Quota
	u.QuotaLeft = q.QuotaLeft
	if u.OrgID == "-" {
		u.OrgID = ""
	}
	u.OrgName = s.orgName(u.OrgID)
}

// quotaInTx resolves the caller's effective quota inside an open transaction
// so the check-and-increment is atomic. super_admin is always unlimited.
func quotaInTx(tx *sql.Tx, ctx context.Context, userID, role string) (quotaSnapshot, error) {
	q := quotaSnapshot{Quota: quotaUnlimited, QuotaLeft: quotaUnlimited}
	var groupID string
	var override int
	if err := tx.QueryRowContext(ctx, `SELECT group_id, quota_override, codes_created FROM users WHERE id = ?`, userID).
		Scan(&groupID, &override, &q.CodesCreated); err != nil {
		return q, err
	}
	q.GroupID = groupID
	q.QuotaOverride = override
	if role == "super_admin" {
		return q, nil
	}
	if q.GroupID == "" {
		q.GroupID = defaultGroupID
	}
	var groupQuota int
	if err := tx.QueryRowContext(ctx, `SELECT name, quota FROM user_groups WHERE id = ?`, q.GroupID).
		Scan(&q.GroupName, &groupQuota); err != nil {
		groupQuota = quotaUnlimited
	}
	q.Quota = groupQuota
	if override >= 0 {
		q.Quota = override
	}
	if q.Quota >= 0 {
		left := q.Quota - q.CodesCreated
		if left < 0 {
			left = 0
		}
		q.QuotaLeft = left
	}
	return q, nil
}

// groupExists reports whether a quota tier id is valid.
func (s *Server) groupExists(id string) bool {
	if id == "" {
		return false
	}
	var one int
	found := true
	_ = s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT 1 FROM user_groups WHERE id = ?`, id).Scan(&one); err != nil {
			found = false
		}
		return nil
	})
	return found
}

// checkQuota verifies that `qty` more codes fit within the user's lifetime cap.
// Returns a human-readable error when the cap would be exceeded.
func checkQuota(q quotaSnapshot, qty int) error {
	if qty < 1 {
		return nil
	}
	if q.Quota < 0 { // unlimited
		return nil
	}
	if q.CodesCreated+qty > q.Quota {
		return fmt.Errorf("quota exceeded: lifetime limit %d codes, %d already created, %d remaining",
			q.Quota, q.CodesCreated, q.QuotaLeft)
	}
	return nil
}

// ---------- Group CRUD handlers (require users:manage) ----------

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may view or manage quota tiers"})
		return
	}
	groups := []UserGroup{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT g.id, g.name, g.quota, g.description, g.is_default, g.created_at,
			(SELECT COUNT(*) FROM users u WHERE u.group_id = g.id) AS member_count
			FROM user_groups g ORDER BY g.is_default DESC, g.name ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g UserGroup
			var isDefault int
			if err := rows.Scan(&g.ID, &g.Name, &g.Quota, &g.Description, &isDefault, &g.CreatedAt, &g.MemberCount); err == nil {
				g.IsDefault = isDefault != 0
				groups = append(groups, g)
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may manage quota tiers"})
		return
	}
	var req struct {
		Name        string `json:"name"`
		Quota       int    `json:"quota"`
		Description string `json:"description"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Group name is required (max 128 chars)"})
		return
	}
	quota := req.Quota
	if quota < -1 {
		quota = quotaUnlimited
	}
	now := nowISO()
	g := UserGroup{
		ID: newID("grp"), Name: name, Quota: quota,
		Description: strings.TrimSpace(req.Description), CreatedAt: now,
	}
	err := s.withStore(func(db *sql.DB) error {
		_, err := db.Exec(`INSERT INTO user_groups (id, name, quota, description, is_default, created_at)
			VALUES (?, ?, ?, ?, 0, ?)`, g.ID, g.Name, g.Quota, g.Description, g.CreatedAt)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Group name already exists"})
		return
	}
	s.writeAudit(r, u, "groups.create", g.ID, "success", "Created group "+g.Name+" quota="+fmt.Sprint(g.Quota))
	writeJSON(w, http.StatusCreated, map[string]any{"group": g})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may manage quota tiers"})
		return
	}
	id := r.PathValue("id")
	var req struct {
		Name        *string `json:"name"`
		Quota       *int    `json:"quota"`
		Description *string `json:"description"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	var g UserGroup
	var isDefault int
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT id, name, quota, description, is_default, created_at FROM user_groups WHERE id = ?`, id).
			Scan(&g.ID, &g.Name, &g.Quota, &g.Description, &isDefault, &g.CreatedAt); err != nil {
			return err
		}
		g.IsDefault = isDefault != 0
		if req.Name != nil {
			name := strings.TrimSpace(*req.Name)
			if name != "" {
				g.Name = name
			}
		}
		if req.Quota != nil && *req.Quota >= -1 {
			g.Quota = *req.Quota
		}
		if req.Description != nil {
			g.Description = strings.TrimSpace(*req.Description)
		}
		_, err := db.Exec(`UPDATE user_groups SET name=?, quota=?, description=? WHERE id=?`,
			g.Name, g.Quota, g.Description, g.ID)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Group not found"})
		return
	}
	s.writeAudit(r, u, "groups.update", g.ID, "success", "Updated group "+g.Name+" quota="+fmt.Sprint(g.Quota))
	writeJSON(w, http.StatusOK, map[string]any{"group": g})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may manage quota tiers"})
		return
	}
	id := r.PathValue("id")
	if id == defaultGroupID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The default group cannot be deleted"})
		return
	}
	var name string
	err := s.withStore(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT name FROM user_groups WHERE id = ?`, id).Scan(&name); err != nil {
			return err
		}
		// Move members back to the default group so no user is orphaned.
		if _, err := db.Exec(`UPDATE users SET group_id = ? WHERE group_id = ?`, defaultGroupID, id); err != nil {
			return err
		}
		_, err := db.Exec(`DELETE FROM user_groups WHERE id = ?`, id)
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Group not found"})
		return
	}
	s.writeAudit(r, u, "groups.delete", id, "success", "Deleted group "+name+"; members moved to default")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
