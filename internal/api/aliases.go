package api

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/wimotek/sn/internal/config"
	sncrypto "github.com/wimotek/sn/internal/crypto"
)

// ---------- Code-format registry helpers ----------

// cryptoSchemes converts the persisted registry into the crypto package's
// format descriptors. Disabled and retired entries are kept on purpose:
// verification must accept every code ever issued, not just the active format.
// An empty registry yields an empty slice; callers must not invent a fallback
// format, since that would silently issue codes no later registry could verify.
func cryptoSchemes(cfg config.Config) []sncrypto.Scheme {
	out := make([]sncrypto.Scheme, 0, len(cfg.CodeSchemes))
	for _, s := range cfg.CodeSchemes {
		out = append(out, sncrypto.Scheme{Prefix: s.Prefix, TotalLength: s.TotalLength})
	}
	return out
}

// canonicalOfficialCode renders an imported official code into the exact
// grouped form stored in serial_codes.code, using the matching registry entry.
func canonicalOfficialCode(raw string, schemes []sncrypto.Scheme) string {
	norm := sncrypto.NormalizeCode(raw)
	if s, ok := sncrypto.ResolveScheme(norm, schemes); ok {
		return sncrypto.FormatSerialCode(norm, s.Prefix)
	}
	return strings.ToUpper(strings.TrimSpace(raw))
}

// ---------- Legacy alias resolution ----------

// resolveOfficialCode maps a customer-typed string to the code that actually
// owns the database row. An alias hit returns the official signed code with
// source="alias"; everything else returns the extracted candidate unchanged.
// The checksum is NEVER skipped - it is always evaluated against the official
// code, so a legacy alias cannot be used to bypass cryptographic verification.
func (s *Server) resolveOfficialCode(ctx context.Context, raw string, schemes []sncrypto.Scheme) (string, string) {
	extracted, _ := sncrypto.ExtractFromInput(raw, schemes)
	if !s.cfgMgr.Get().AliasLookupEnabled {
		return extracted, "official"
	}

	keys := []string{}
	add := func(v string) {
		v = sncrypto.NormalizeAlias(v)
		if v == "" {
			return
		}
		for _, k := range keys {
			if k == v {
				return
			}
		}
		keys = append(keys, v)
	}
	add(raw)
	add(extracted)

	var official string
	err := s.withStore(func(db *sql.DB) error {
		for _, k := range keys {
			err := db.QueryRowContext(ctx,
				`SELECT official_code FROM serial_code_aliases WHERE alias_code = ?`, k).Scan(&official)
			if err == nil {
				return nil
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		return nil
	})
	if err == nil && official != "" {
		return official, "alias"
	}
	return extracted, "official"
}

// ---------- Alias master data ----------

type CodeAlias struct {
	AliasCode    string `json:"aliasCode"`
	OfficialCode string `json:"officialCode"`
	Source       string `json:"source"`
	Note         string `json:"note"`
	CreatedAt    string `json:"createdAt"`
}

func (s *Server) handleListAliases(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	aliases := []CodeAlias{}
	err := s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT alias_code, official_code, source, note, created_at FROM serial_code_aliases ORDER BY created_at DESC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a CodeAlias
			if err := rows.Scan(&a.AliasCode, &a.OfficialCode, &a.Source, &a.Note, &a.CreatedAt); err == nil {
				aliases = append(aliases, a)
			}
		}
		return rows.Err()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load code aliases"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"aliases":           aliases,
		"enabled":           s.cfgMgr.Get().AliasLookupEnabled,
		"lookupEnabledNote": "Legacy codes only work as query aliases while this toggle is on; they never become ownership credentials.",
	})
}

// handleImportAliases accepts a two-column CSV (alias_code,official_code).
// Every official code must already exist, duplicates are rejected, and lookup
// is exact - no prefix or fuzzy matching is ever performed.
func (s *Server) handleImportAliases(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		CSVText string `json:"csvText"`
		Source  string `json:"source"`
		Note    string `json:"note"`
	}
	if decodeJSON(r, &req) != nil || strings.TrimSpace(req.CSVText) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "csvText is required"})
		return
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "legacy_import"
	}
	if len(source) > 32 {
		source = source[:32]
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > 255 {
		note = note[:255]
	}

	reader := csv.NewReader(strings.NewReader(strings.ReplaceAll(req.CSVText, "\r\n", "\n")))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid CSV: " + err.Error()})
		return
	}
	if len(records) < 2 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "CSV needs a header row and at least one mapping"})
		return
	}

	type pair struct{ alias, official string }
	pairs := []pair{}
	issues := []string{}
	seen := map[string]bool{}
	schemes := cryptoSchemes(s.cfgMgr.Get())
	for i, row := range records[1:] {
		line := i + 2
		if len(row) < 2 {
			issues = append(issues, fmt.Sprintf("Row %d: expected 2 columns", line))
			continue
		}
		alias := sncrypto.NormalizeAlias(row[0])
		// The database stores the grouped display form (SN-XXXX-...), while a
		// CSV may contain either that form or a plain 16/12-character string.
		// Re-render through the registered scheme so both variants resolve.
		official := canonicalOfficialCode(row[1], schemes)
		if alias == "" || official == "" {
			issues = append(issues, fmt.Sprintf("Row %d: empty alias or official code", line))
			continue
		}
		if len(alias) > 128 {
			issues = append(issues, fmt.Sprintf("Row %d: alias exceeds 128 characters", line))
			continue
		}
		if seen[alias] {
			issues = append(issues, fmt.Sprintf("Row %d: duplicate alias %s", line, alias))
			continue
		}
		seen[alias] = true
		pairs = append(pairs, pair{alias: alias, official: official})
	}
	if len(issues) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "alias import validation failed", "issues": issues})
		return
	}

	inserted, skipped := 0, []string{}
	now := nowISO()
	err = s.withStore(func(db *sql.DB) error {
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, p := range pairs {
			var exists int
			if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM serial_codes WHERE code = ?`, p.official).Scan(&exists); err != nil {
				return err
			}
			if exists == 0 {
				skipped = append(skipped, p.alias+" -> unknown official code "+p.official)
				continue
			}
			var dup int
			if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM serial_code_aliases WHERE alias_code = ?`, p.alias).Scan(&dup); err != nil {
				return err
			}
			if dup > 0 {
				skipped = append(skipped, p.alias+" already mapped")
				continue
			}
			if _, err := tx.ExecContext(r.Context(),
				`INSERT INTO serial_code_aliases (alias_code, official_code, source, note, created_at) VALUES (?,?,?,?,?)`,
				p.alias, p.official, source, note, now); err != nil {
				return err
			}
			inserted++
		}
		return tx.Commit()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to import aliases: " + err.Error()})
		return
	}
	s.writeAudit(r, u, "code_aliases.import", source, "success",
		fmt.Sprintf("Imported %d legacy code mappings (%d skipped)", inserted, len(skipped)))
	writeJSON(w, http.StatusCreated, map[string]any{"inserted": inserted, "skipped": skipped})
}

func (s *Server) handleDeleteAlias(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	alias := sncrypto.NormalizeAlias(r.PathValue("alias"))
	if alias == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "alias is required"})
		return
	}
	res, err := s.withStoreResult(r.Context(),
		`DELETE FROM serial_code_aliases WHERE alias_code = ?`, alias)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete alias"})
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "alias not found"})
		return
	}
	s.writeAudit(r, u, "code_aliases.delete", alias, "success", "Removed legacy code mapping")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": alias})
}

// withStoreResult is a tiny helper for write statements that need the result.
func (s *Server) withStoreResult(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var res sql.Result
	err := s.withStore(func(db *sql.DB) error {
		var e error
		res, e = db.ExecContext(ctx, query, args...)
		return e
	})
	return res, err
}

// ---------- Code-format registry API ----------

func (s *Server) handleGetCodeSchemes(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	available, allViews := s.codeSchemeViews(u)
	isAdmin := u.isPlatformSuper()
	var defaultOut any
	if len(available) > 0 {
		defaultOut = available[0].CodeScheme
	}
	// Organization list scoped to what the caller may see (super admin: all;
	// non-super: only their own organization, preventing cross-tenant enumeration).
	orgs := s.listOrganizationsFor(u)
	writeJSON(w, http.StatusOK, map[string]any{
		"scheme":          defaultOut, // legacy field: first scheme available to caller
		"schemes":         available,  // active schemes the caller may generate under
		"allSchemes":      allViews,   // registry the caller is allowed to see (admin: full)
		"groupID":         u.GroupID,
		"orgID":           u.OrgID,
		"organizations":   orgs,
		"canManageAll":    isAdmin,
		"canManageOwnOrg": u.OrgID != "" && s.canManageOrg(u, u.OrgID),
		"canCreate":       u.hasPermission("schemes:write"),
		"minLength":       sncrypto.MinTotalLength,
		"maxLength":       sncrypto.MaxTotalLength,
		"serialMaxNote":   "GS1 AI(21) serial stays within 1..20 CSET 82 characters.",
	})
}

// handleCreateCodeScheme appends a new active format instead of editing in
// place, so codes already issued under any prefix/length stay verifiable.
// Ownership buckets:
//   - Platform super admin: may create a platform-public scheme (ownerOrgId == "")
//     OR an org-shared scheme for any existing organization (ownerOrgId != "").
//   - Organization admin: creates an org-shared scheme for their own org by
//     default (or a personal private scheme inside the org if private=true).
//   - Regular org member with schemes:write: creates a member-private scheme
//     bound to (u.OrgID, u.UserID).
//   - Personal user (no org) with schemes:write: creates a personal scheme
//     bound to ("", u.UserID).
// Within one (org, creator) bucket only the latest scheme is active.
func (s *Server) handleCreateCodeScheme(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Prefix       string `json:"prefix"`
		TotalLength  int    `json:"totalLength"`
		OwnerGroupID string `json:"ownerGroupId"` // legacy field, ignored
		OwnerOrgID   string `json:"ownerOrgId"`
		Private      bool   `json:"private"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	prefix := strings.ToUpper(strings.TrimSpace(req.Prefix))
	scheme := sncrypto.Scheme{Prefix: prefix, TotalLength: req.TotalLength}
	if err := scheme.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	isAdmin := u.isPlatformSuper()
	targetOrg := strings.TrimSpace(req.OwnerOrgID)
	var owner, ownerUser string
	if isAdmin {
		if targetOrg == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "Please select an active organization — platform-public code schemes are not supported",
			})
			return
		}
		if !s.activeOrgExists(targetOrg) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown or archived organization"})
			return
		}
		// Org-shared scheme created by super admin for a specific organization.
		owner = targetOrg
		ownerUser = ""
	} else {
		if targetOrg != "" && targetOrg != u.OrgID {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "You may only create code schemes for your own organization"})
			return
		}
		if u.OrgID == "" {
			// Personal account (no organization): personal scheme only visible to creator.
			owner = ""
			ownerUser = u.UserID
		} else if s.canManageOrg(u, u.OrgID) && !req.Private {
			// Organization admin creates an org-shared scheme by default.
			owner = u.OrgID
			ownerUser = ""
		} else {
			// Regular member (or org admin opting for private) creates a member-private scheme.
			owner = u.OrgID
			ownerUser = u.UserID
		}
	}

	cfg := s.cfgMgr.Get()
	// Reject a duplicate live prefix within the same (org, creator) bucket.
	// Disabled rows count as live too: re-enabling one later would collide
	// with the new active row. Different buckets may reuse a prefix —
	// verification resolves by prefix+length across all schemes regardless of
	// ownership.
	for _, existing := range cfg.CodeSchemes {
		if existing.Status != "retired" && existing.OwnerOrgID == owner &&
			existing.OwnerUserID == ownerUser &&
			existing.Prefix == prefix && existing.TotalLength == req.TotalLength {
			writeJSON(w, http.StatusOK, map[string]any{"scheme": existing, "unchanged": true})
			return
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	usedIDs := map[string]bool{}
	for _, sc := range cfg.CodeSchemes {
		usedIDs[sc.ID] = true
	}
	id := ""
	for n := 1; ; n++ {
		candidate := fmt.Sprintf("fmt-%d", n)
		if !usedIDs[candidate] {
			id = candidate
			break
		}
	}
	newEntry := config.CodeScheme{
		ID:          id,
		Prefix:      prefix,
		TotalLength: req.TotalLength,
		Status:      "active",
		OwnerOrgID:  owner,
		OwnerUserID: ownerUser,
		CreatedAt:   now,
		CreatedBy:   u.Username,
	}
	err := s.cfgMgr.Update(func(c *config.Config) {
		for i := range c.CodeSchemes {
			if c.CodeSchemes[i].Status == "active" && c.CodeSchemes[i].OwnerOrgID == owner &&
				c.CodeSchemes[i].OwnerUserID == ownerUser {
				c.CodeSchemes[i].Status = "retired"
			}
		}
		c.CodeSchemes = append(c.CodeSchemes, newEntry)
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to persist code scheme"})
		return
	}
	ownerLabel := "platform public"
	if owner == "" && ownerUser != "" {
		ownerLabel = "personal (" + u.Username + ")"
	} else if owner != "" && ownerUser == "" {
		ownerLabel = "org " + s.orgName(owner) + " (shared)"
	} else if owner != "" && ownerUser != "" {
		ownerLabel = "org " + s.orgName(owner) + " (private: " + u.Username + ")"
	}
	s.writeAudit(r, u, "code_schemes.create", newEntry.ID, "success",
		fmt.Sprintf("Active format for %s -> prefix %s / %d chars (previous formats remain verifiable)", ownerLabel, prefix, req.TotalLength))
	availViews, allViews := s.codeSchemeViews(u)
	writeJSON(w, http.StatusCreated, map[string]any{
		"scheme":     newEntry,
		"schemes":    availViews,
		"allSchemes": allViews,
	})
}

// codeSchemeView is the console's management projection. IssuedCount is
// derived from the database on read and NEVER persisted into config.json.
// CanManage is the caller-specific write permission on this row.
type codeSchemeView struct {
	config.CodeScheme
	IssuedCount int  `json:"issuedCount"`
	CanManage   bool `json:"canManage"`
}

// schemeIssuedCounts returns per-scheme counts for rows written by this build.
func (s *Server) schemeIssuedCounts() map[string]int {
	out := map[string]int{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT scheme_id, COUNT(*) FROM serial_codes WHERE scheme_id <> '' GROUP BY scheme_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var n int
			if err := rows.Scan(&id, &n); err == nil {
				out[id] = n
			}
		}
		return rows.Err()
	})
	return out
}

// schemeIssuedCount counts codes issued under one scheme, including legacy
// rows that predate the scheme_id column (matched by leading prefix). A prefix
// reused across owners may over-count, which is the SAFE direction: it can
// block a delete, never permit a destructive one.
func (s *Server) schemeIssuedCount(id, prefix string) (int, error) {
	var n int
	err := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(
			`SELECT COUNT(*) FROM serial_codes WHERE scheme_id = ? OR (scheme_id = '' AND SUBSTR(code, 1, ?) = ?)`,
			id, len(prefix), prefix).Scan(&n)
	})
	return n, err
}

// canManageScheme enforces ownership on every write:
//   - a platform super admin manages everything;
//   - otherwise the caller must hold schemes:write:
//     * platform-public (ownerOrgID == "" && ownerUserID == ""): super admin only;
//     * personal (ownerOrgID == "" && ownerUserID != ""): creator only;
//     * org-shared (ownerOrgID != "" && ownerUserID == ""): that org's admin;
//     * org-private (ownerOrgID != "" && ownerUserID != ""): creator or that org's admin.
func (s *Server) canManageScheme(u *AuthedRequest, sc config.CodeScheme) bool {
	if u.isPlatformSuper() {
		return true
	}
	if sc.IsArchived() {
		return false
	}
	if !u.hasPermission("schemes:write") {
		return false
	}
	if sc.OwnerOrgID == "" {
		return sc.OwnerUserID != "" && sc.OwnerUserID == u.UserID
	}
	if u.OrgID != sc.OwnerOrgID {
		return false
	}
	if s.canManageOrg(u, sc.OwnerOrgID) {
		return true
	}
	return sc.OwnerUserID != "" && sc.OwnerUserID == u.UserID
}

func (s *Server) findCodeScheme(id string) (config.CodeScheme, bool) {
	for _, sc := range s.cfgMgr.Get().CodeSchemes {
		if sc.ID == id {
			return sc, true
		}
	}
	return config.CodeScheme{}, false
}

// codeSchemeViews builds the two console projections a caller may see:
//   - available: the active schemes the caller is allowed to GENERATE under;
//   - all: the full registry the caller is allowed to SEE (management list).
//
// A platform super admin sees everything (including archived custody schemes).
// Non-super users never see archived schemes or other tenants' schemes.
func (s *Server) codeSchemeViews(u *AuthedRequest) (available, all []codeSchemeView) {
	cfg := s.cfgMgr.Get()
	isAdmin := u.isPlatformSuper()
	avail := cfg.AvailableCodeSchemesFor(u.OrgID, u.UserID, isAdmin)
	canManageOwnOrg := u.OrgID != "" && s.canManageOrg(u, u.OrgID)
	counts := s.schemeIssuedCounts()
	var legacyRows int
	_ = s.withStore(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM serial_codes WHERE scheme_id = ''`).Scan(&legacyRows)
	})
	all = make([]codeSchemeView, 0, len(cfg.CodeSchemes))
	for _, sc := range cfg.CodeSchemes {
		if !isAdmin {
			if sc.IsArchived() {
				continue
			}
			if sc.OwnerOrgID == "" {
				if sc.OwnerUserID != "" && sc.OwnerUserID != u.UserID {
					continue
				}
			} else {
				if u.OrgID == "" || sc.OwnerOrgID != u.OrgID {
					continue
				}
				if sc.OwnerUserID != "" && sc.OwnerUserID != u.UserID && !canManageOwnOrg {
					continue
				}
			}
		}
		n := counts[sc.ID]
		if legacyRows > 0 {
			if exact, err := s.schemeIssuedCount(sc.ID, sc.Prefix); err == nil {
				n = exact
			}
		}
		all = append(all, codeSchemeView{
			CodeScheme:  sc,
			IssuedCount: n,
			CanManage:   s.canManageScheme(u, sc),
		})
	}
	available = make([]codeSchemeView, 0, len(avail))
	for _, sc := range avail {
		for _, v := range all {
			if v.ID == sc.ID {
				available = append(available, v)
				break
			}
		}
	}
	return available, all
}

// handlePatchCodeScheme moves a scheme along its lifecycle. Re-enabling a
// scheme retires the SAME (group, creator) bucket's current active row first,
// preserving the "one active per bucket" invariant that normalizeSchemes
// rechecks on startup. retired is terminal; all three states remain
// verifiable.
func (s *Server) handlePatchCodeScheme(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Status string `json:"status"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	status := strings.TrimSpace(req.Status)
	if status != "active" && status != "disabled" && status != "retired" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "status must be active, disabled or retired"})
		return
	}
	target, ok := s.findCodeScheme(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "code scheme not found"})
		return
	}
	if !s.canManageScheme(u, target) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "You cannot manage this code scheme"})
		return
	}
	if target.IsArchived() {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "code_scheme_archived",
			"message": "Archived code schemes must be reassigned to an active organization before changing status.",
		})
		return
	}
	if target.Status == "retired" && status != "retired" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":   "code_scheme_terminal",
			"message": "A retired format is terminal. Create a new scheme instead.",
		})
		return
	}
	if target.Status == status {
		writeJSON(w, http.StatusOK, map[string]any{"scheme": target, "unchanged": true})
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	err := s.cfgMgr.Update(func(c *config.Config) {
		for i := range c.CodeSchemes {
			if c.CodeSchemes[i].ID == id {
				c.CodeSchemes[i].Status = status
				c.CodeSchemes[i].UpdatedAt = now
				c.CodeSchemes[i].UpdatedBy = u.Username
			} else if status == "active" && c.CodeSchemes[i].Status == "active" &&
				c.CodeSchemes[i].OwnerOrgID == target.OwnerOrgID &&
				c.CodeSchemes[i].OwnerUserID == target.OwnerUserID {
				c.CodeSchemes[i].Status = "retired"
				c.CodeSchemes[i].UpdatedAt = now
				c.CodeSchemes[i].UpdatedBy = u.Username
			}
		}
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to persist code scheme"})
		return
	}
	updated, _ := s.findCodeScheme(id)
	s.writeAudit(r, u, "code_schemes.status", id, "success",
		fmt.Sprintf("Scheme %s (%s) status %s -> %s", id, target.Prefix, target.Status, status))
	availViews, allViews := s.codeSchemeViews(u)
	writeJSON(w, http.StatusOK, map[string]any{
		"scheme":     updated,
		"schemes":    availViews,
		"allSchemes": allViews,
	})
}

// handleReassignCodeScheme lets a super admin reassign an archived code scheme
// to an active target organization (and optionally activate it).
func (s *Server) handleReassignCodeScheme(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin may reassign archived code schemes"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		OwnerOrgID string `json:"ownerOrgId"`
		Status     string `json:"status"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	targetOrgID := strings.TrimSpace(req.OwnerOrgID)
	if targetOrgID == "" || !s.activeOrgExists(targetOrgID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please select an active target organization"})
		return
	}
	nextStatus := strings.TrimSpace(req.Status)
	if nextStatus == "" {
		nextStatus = "active"
	}
	if nextStatus != "active" && nextStatus != "disabled" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "status must be active or disabled"})
		return
	}
	target, ok := s.findCodeScheme(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "code scheme not found"})
		return
	}
	if !target.IsArchived() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Only archived code schemes can be reassigned from custody"})
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	err := s.cfgMgr.Update(func(c *config.Config) {
		for i := range c.CodeSchemes {
			if nextStatus == "active" && c.CodeSchemes[i].ID != id &&
				c.CodeSchemes[i].Status == "active" &&
				c.CodeSchemes[i].OwnerOrgID == targetOrgID &&
				c.CodeSchemes[i].OwnerUserID == "" {
				c.CodeSchemes[i].Status = "retired"
				c.CodeSchemes[i].UpdatedAt = now
				c.CodeSchemes[i].UpdatedBy = u.Username
			}
			if c.CodeSchemes[i].ID == id {
				c.CodeSchemes[i].OwnerOrgID = targetOrgID
				c.CodeSchemes[i].OwnerUserID = ""
				c.CodeSchemes[i].Status = nextStatus
				c.CodeSchemes[i].ArchivedFromOrgID = ""
				c.CodeSchemes[i].ArchivedFromOrgName = ""
				c.CodeSchemes[i].ArchivedAt = ""
				c.CodeSchemes[i].UpdatedAt = now
				c.CodeSchemes[i].UpdatedBy = u.Username
			}
		}
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to reassign code scheme"})
		return
	}
	updated, _ := s.findCodeScheme(id)
	s.writeAudit(r, u, "code_schemes.reassign", id, "success",
		fmt.Sprintf("Reassigned archived scheme %s (%s) -> org %s (%s)", id, target.Prefix, s.orgName(targetOrgID), nextStatus))
	availViews, allViews := s.codeSchemeViews(u)
	writeJSON(w, http.StatusOK, map[string]any{
		"scheme":     updated,
		"schemes":    availViews,
		"allSchemes": allViews,
	})
}

// handleDeleteCodeScheme physically removes ONLY schemes that never issued a
// code. Deleting a used scheme would make those codes permanently
// unverifiable, because verification resolves by prefix+length from this
// registry. Legacy rows without scheme_id are counted by prefix as a safety
// net, so an upgraded deployment can never delete a format it used.
func (s *Server) handleDeleteCodeScheme(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	id := strings.TrimSpace(r.PathValue("id"))
	target, ok := s.findCodeScheme(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "code scheme not found"})
		return
	}
	if !s.canManageScheme(u, target) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "You cannot manage this code scheme"})
		return
	}
	issued, err := s.schemeIssuedCount(id, target.Prefix)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to check issued codes"})
		return
	}
	if issued > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "code_scheme_in_use",
			"issuedCount": issued,
			"message":     fmt.Sprintf("This format has issued %d codes. Disabling it keeps every code verifiable; deleting it would not.", issued),
		})
		return
	}
	err = s.cfgMgr.Update(func(c *config.Config) {
		// Build a fresh slice: c.CodeSchemes[:0] would mutate the backing
		// array shared with the Manager's cached config.
		next := make([]config.CodeScheme, 0, len(c.CodeSchemes))
		for _, sc := range c.CodeSchemes {
			if sc.ID != id {
				next = append(next, sc)
			}
		}
		c.CodeSchemes = next
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to persist code scheme"})
		return
	}
	s.writeAudit(r, u, "code_schemes.delete", id, "success",
		fmt.Sprintf("Deleted unused scheme %s (%s / %d chars, owner %q)", id, target.Prefix, target.TotalLength, target.OwnerOrgID))
	availViews, allViews := s.codeSchemeViews(u)
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    id,
		"schemes":    availViews,
		"allSchemes": allViews,
	})
}
