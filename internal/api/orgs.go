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
		rows, err := db.Query(`SELECT o.id, o.name, o.description, o.created_at,
			(SELECT COUNT(*) FROM users u WHERE u.org_id = o.id) AS member_count
			FROM organizations o ORDER BY o.created_at ASC, o.name ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var o Organization
			if err := rows.Scan(&o.ID, &o.Name, &o.Description, &o.CreatedAt, &o.MemberCount); err == nil {
				orgs = append(orgs, o)
			}
		}
		return nil
	})
	return orgs
}

// orgOnly gates a handler to super admins (the "*" permission bootstrap).
// Organizations are a platform-level concept: only the super admin manages
// them.
func (s *Server) orgOnly(next func(http.ResponseWriter, *http.Request, *AuthedRequest)) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
		if !u.hasPermission("*") {
			s.writeAudit(r, u, "access.denied", "orgs:manage", "denied", "Super admin required for organization management")
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin can manage organizations"})
			return
		}
		next(w, r, u)
	})
}

func (s *Server) handleListOrganizations(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	writeJSON(w, http.StatusOK, map[string]any{"organizations": s.listOrganizations()})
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
		Description: strings.TrimSpace(req.Description), CreatedAt: nowISO(),
	}
	err := s.withStore(func(db *sql.DB) error {
		_, err := db.Exec(`INSERT INTO organizations (id, name, description, created_at) VALUES (?,?,?,?)`,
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
