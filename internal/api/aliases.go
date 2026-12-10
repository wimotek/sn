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
// format descriptors. Retired entries are kept on purpose: verification must
// accept every code ever issued, not just the currently active format. An empty
// registry yields an empty slice; callers must not invent a fallback format,
// since that would silently issue codes no later registry could verify.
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
	cfg := s.cfgMgr.Get()
	available := cfg.AvailableCodeSchemes(u.GroupID)
	var defaultOut any
	if len(available) > 0 {
		defaultOut = available[0]
	}
	// Group list lets an admin create a scheme owned by a specific group.
	groups := []UserGroup{}
	_ = s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(`SELECT id, name FROM user_groups ORDER BY is_default DESC, name ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g UserGroup
			if err := rows.Scan(&g.ID, &g.Name); err == nil {
				groups = append(groups, g)
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"scheme":        defaultOut,      // legacy field: first scheme available to caller
		"schemes":       available,       // active schemes the caller may generate under
		"allSchemes":    cfg.CodeSchemes, // full registry incl. retired / other groups
		"groupID":       u.GroupID,
		"groups":        groups,
		"canManageAll":  u.Role == "super_admin" || u.hasPermission("*"),
		"minLength":     sncrypto.MinTotalLength,
		"maxLength":     sncrypto.MaxTotalLength,
		"serialMaxNote": "GS1 AI(21) serial stays within 1..20 CSET 82 characters.",
	})
}

// handleCreateCodeScheme appends a new active format for an owner (global or a
// user group) instead of editing in place, so codes already issued under any
// prefix/length stay verifiable. Within one owner only the latest scheme is
// active: creating a new one retires that owner's previous active entry, while
// leaving every other owner's active scheme untouched. This is what enables
// multiple code schemes to coexist across groups.
func (s *Server) handleCreateCodeScheme(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	var req struct {
		Prefix       string `json:"prefix"`
		TotalLength  int    `json:"totalLength"`
		OwnerGroupID string `json:"ownerGroupId"`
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

	owner := strings.TrimSpace(req.OwnerGroupID)
	isAdmin := u.Role == "super_admin" || u.hasPermission("*")
	if owner == "" {
		// A global scheme affects everyone: only a super admin may create one.
		if !isAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only a super admin can create a global code scheme"})
			return
		}
	} else {
		if !s.groupExists(owner) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown user group"})
			return
		}
		// Operators may only create a scheme for their own group.
		if !isAdmin && owner != u.GroupID {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "You can only create a code scheme for your own group"})
			return
		}
	}

	cfg := s.cfgMgr.Get()
	// Reject duplicate active prefix within the same owner (would make
	// verification ambiguous for that namespace). Different owners may reuse a
	// prefix — verification still resolves by prefix+length across all schemes.
	for _, existing := range cfg.CodeSchemes {
		if existing.Status == "active" && existing.OwnerGroupID == owner &&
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
		ID:           id,
		Prefix:       prefix,
		TotalLength:  req.TotalLength,
		Status:       "active",
		OwnerGroupID: owner,
		CreatedAt:    now,
		CreatedBy:    u.Username,
	}
	err := s.cfgMgr.Update(func(c *config.Config) {
		for i := range c.CodeSchemes {
			if c.CodeSchemes[i].Status == "active" && c.CodeSchemes[i].OwnerGroupID == owner {
				c.CodeSchemes[i].Status = "retired"
			}
		}
		c.CodeSchemes = append(c.CodeSchemes, newEntry)
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to persist code scheme"})
		return
	}
	ownerLabel := "global"
	if owner != "" {
		ownerLabel = "group " + owner
	}
	s.writeAudit(r, u, "code_schemes.create", newEntry.ID, "success",
		fmt.Sprintf("Active format for %s -> prefix %s / %d chars (previous formats remain verifiable)", ownerLabel, prefix, req.TotalLength))
	writeJSON(w, http.StatusCreated, map[string]any{
		"scheme":     newEntry,
		"schemes":    s.cfgMgr.Get().AvailableCodeSchemes(u.GroupID),
		"allSchemes": s.cfgMgr.Get().CodeSchemes,
	})
}
