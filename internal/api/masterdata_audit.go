package api

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MasterDataChange is one field-level mutation of a dealer, warranty policy or
// SKU master record.
// It is stored in its own table rather than audit_logs because audit_logs is
// pruned by retention policy: "who suspended this dealer, and when" has to stay
// readable for as long as the codes bound to that dealer are still in the field.
type MasterDataChange struct {
	ID            string        `json:"id"`
	EntityType    string        `json:"entityType"`
	EntityID      string        `json:"entityId"`
	EntityName    string        `json:"entityName"`
	EntityVersion int           `json:"entityVersion"`
	Action        string        `json:"action"`
	Actor         string        `json:"actor"`
	ActorRole     string        `json:"actorRole"`
	Changes       []FieldChange `json:"changes"`
	Note          string        `json:"note"`
	CreatedAt     string        `json:"createdAt"`
}

// FieldChange is a single "field went from A to B" entry. Values are stored as
// strings so the console can render dealers and policies through one component.
type FieldChange struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

const (
	masterEntityDealer = "dealer"
	masterEntityPolicy = "policy"
	masterEntitySku    = "sku"
	// The console page shows a short recent window; an export is expected to
	// contain the whole filtered history, capped only to protect memory.
	masterChangePageLimit   = 200
	masterChangeExportLimit = 100000
)

// masterChange builds a MasterDataChange, dropping unchanged fields so the log
// only carries real edits (PATCH with empty fields keeps stored values).
func masterChange(entityType, entityID, entityName string, entityVersion int, action string, fields ...FieldChange) MasterDataChange {
	changes := make([]FieldChange, 0, len(fields))
	for _, f := range fields {
		if f.From != f.To {
			changes = append(changes, f)
		}
	}
	return MasterDataChange{
		EntityType: entityType, EntityID: entityID, EntityName: entityName,
		EntityVersion: entityVersion, Action: action, Changes: changes,
	}
}

// withNote attaches a free-text explanation (impact counts, override reasons)
// to a change entry.
func (c MasterDataChange) withNote(note string) MasterDataChange {
	c.Note = note
	return c
}

// recordMasterChange persists a change entry. Bookkeeping failures are logged
// but never fail the mutation itself: refusing to suspend a counterfeit-leaking
// dealer because a log insert failed would be the worse outcome. The console
// surfaces an empty history instead of a false "nothing changed" claim.
func (s *Server) recordMasterChange(r *http.Request, u *AuthedRequest, change MasterDataChange) {
	actor, role := "system", "system"
	if u != nil {
		actor, role = u.Username, u.Role
	}
	payload, err := json.Marshal(change.Changes)
	if err != nil || payload == nil {
		payload = []byte("[]")
	}
	note := change.Note
	if len([]rune(note)) > 512 {
		note = string([]rune(note)[:512])
	}
	s.mu.RLock()
	store := s.store
	s.mu.RUnlock()
	if store == nil {
		return
	}
	_, err = store.DB.ExecContext(r.Context(),
		`INSERT INTO master_data_changes (id, entity_type, entity_id, entity_name, entity_version, action, actor, actor_role, changes_json, note, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		newID("mdc"), change.EntityType, change.EntityID, change.EntityName, change.EntityVersion,
		change.Action, actor, role, string(payload), note, nowISO())
	if err != nil {
		log.Printf("[sn] failed to record master data change %s/%s: %v", change.EntityType, change.EntityID, err)
	}
}

// masterChangeFilter is shared by the console list and the CSV export so a
// filtered view always exports exactly what the operator is looking at.
// From/To are inclusive calendar days (YYYY-MM-DD); created_at is stored as an
// ISO timestamp, so the comparison uses a date prefix that works on both
// SQLite and MySQL without depending on driver-specific date functions.
type masterChangeFilter struct {
	EntityType string
	EntityID   string
	Action     string
	Query      string
	From       string
	To         string
	Limit      int
}

// normalizeDateParam accepts only a strict YYYY-MM-DD calendar day. A malformed
// value is dropped rather than rejected: a half-typed date in the console must
// not blow up the whole page load.
func normalizeDateParam(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return ""
	}
	return v
}

func masterChangeFilterFromQuery(r *http.Request) masterChangeFilter {
	query := r.URL.Query()
	limit := masterChangePageLimit
	if raw := query.Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 1000 {
		limit = 1000
	}
	from := normalizeDateParam(query.Get("from"))
	to := normalizeDateParam(query.Get("to"))
	// A reversed range is almost always a typo; swap it rather than returning
	// an empty export that looks like "no changes were ever recorded".
	if from != "" && to != "" && from > to {
		from, to = to, from
	}
	return masterChangeFilter{
		EntityType: strings.ToLower(strings.TrimSpace(query.Get("entityType"))),
		EntityID:   strings.TrimSpace(query.Get("entityId")),
		Action:     strings.ToLower(strings.TrimSpace(query.Get("action"))),
		Query:      strings.ToLower(strings.TrimSpace(query.Get("q"))),
		From:       from,
		To:         to,
		Limit:      limit,
	}
}

// queryMasterDataChanges pushes the structured filters into SQL so a
// long-lived installation does not scan the whole table on every page load;
// only the free-text query is applied in Go.
func (s *Server) queryMasterDataChanges(f masterChangeFilter) ([]MasterDataChange, error) {
	where := []string{}
	args := []any{}
	if f.EntityType == masterEntityDealer || f.EntityType == masterEntityPolicy || f.EntityType == masterEntitySku {
		where = append(where, "entity_type = ?")
		args = append(args, f.EntityType)
	}
	if f.EntityID != "" {
		where = append(where, "entity_id = ?")
		args = append(args, f.EntityID)
	}
	if f.Action != "" {
		where = append(where, "action = ?")
		args = append(args, f.Action)
	}
	// The date prefix keeps the comparison purely lexical, so an installation
	// that stored timestamps with a timezone offset is filtered the same way.
	// This table is small (master-data edits, not scans), so the lost index on
	// created_at is a fair trade for driver-independent calendar semantics.
	if f.From != "" {
		where = append(where, "SUBSTR(created_at,1,10) >= ?")
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, "SUBSTR(created_at,1,10) <= ?")
		args = append(args, f.To)
	}
	stmt := "SELECT id, entity_type, entity_id, entity_name, entity_version, action, actor, actor_role, changes_json, note, created_at FROM master_data_changes"
	if len(where) > 0 {
		stmt += " WHERE " + strings.Join(where, " AND ")
	}
	stmt += " ORDER BY created_at DESC, id DESC"

	changes := []MasterDataChange{}
	err := s.withStore(func(db *sql.DB) error {
		rows, err := db.Query(stmt, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item MasterDataChange
			var changesJSON string
			if err := rows.Scan(&item.ID, &item.EntityType, &item.EntityID, &item.EntityName, &item.EntityVersion,
				&item.Action, &item.Actor, &item.ActorRole, &changesJSON, &item.Note, &item.CreatedAt); err != nil {
				return err
			}
			item.Changes = []FieldChange{}
			if changesJSON != "" {
				_ = json.Unmarshal([]byte(changesJSON), &item.Changes)
			}
			if item.Changes == nil {
				item.Changes = []FieldChange{}
			}
			if f.Query != "" {
				hay := strings.ToLower(item.EntityName + " " + item.EntityID + " " + item.Actor + " " + item.Note)
				for _, change := range item.Changes {
					hay += " " + strings.ToLower(change.Field+" "+change.From+" "+change.To)
				}
				if !strings.Contains(hay, f.Query) {
					continue
				}
			}
			if len(changes) >= f.Limit {
				continue
			}
			changes = append(changes, item)
		}
		return rows.Err()
	})
	return changes, err
}

func (s *Server) handleListMasterDataChanges(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	f := masterChangeFilterFromQuery(r)
	changes, err := s.queryMasterDataChanges(f)
	if err != nil {
		log.Printf("[sn] failed to load master data changes: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load master data changes"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"changes": changes, "limit": f.Limit, "from": f.From, "to": f.To,
	})
}

// handleExportMasterDataChanges streams the filtered change log as CSV. It
// accepts exactly the same filters as the list endpoint but deliberately
// ignores the 200-row page window: an export that silently drops history would
// be worse than no export at all for a compliance audit.
func (s *Server) handleExportMasterDataChanges(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	f := masterChangeFilterFromQuery(r)
	f.Limit = masterChangeExportLimit
	changes, err := s.queryMasterDataChanges(f)
	if err != nil {
		log.Printf("[sn] failed to export master data changes: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to export master data changes"})
		return
	}
	truncated := len(changes) >= masterChangeExportLimit
	s.writeAudit(r, u, "master_data.export", fmt.Sprintf("%d changes", len(changes)), "success",
		fmt.Sprintf("Exported %d master data changes (truncated=%t, filters: type=%s id=%s action=%s q=%s from=%s to=%s)",
			len(changes), truncated, f.EntityType, f.EntityID, f.Action, f.Query, f.From, f.To))

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="sn-master-data-changes-`+nowISO()[:10]+`.csv"`)
	w.Header().Set("X-SN-Exported-Rows", strconv.Itoa(len(changes)))
	w.Header().Set("X-SN-Truncated", strconv.FormatBool(truncated))
	w.Header().Set("X-SN-Filter-From", f.From)
	w.Header().Set("X-SN-Filter-To", f.To)
	_, _ = w.Write([]byte("\uFEFF"))
	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{
		"created_at", "entity_type", "entity_id", "entity_name", "entity_version",
		"action", "actor", "actor_role", "changes", "note",
	})
	for _, item := range changes {
		parts := make([]string, 0, len(item.Changes))
		for _, change := range item.Changes {
			parts = append(parts, fmt.Sprintf("%s: %s -> %s", change.Field, change.From, change.To))
		}
		_ = cw.Write([]string{
			csvSafeCell(item.CreatedAt), csvSafeCell(item.EntityType), csvSafeCell(item.EntityID),
			csvSafeCell(item.EntityName), strconv.Itoa(item.EntityVersion), csvSafeCell(item.Action),
			csvSafeCell(item.Actor), csvSafeCell(item.ActorRole),
			csvSafeCell(strings.Join(parts, "; ")), csvSafeCell(item.Note),
		})
	}
}

// csvSafeCell neutralises spreadsheet formula injection. csv.Writer quotes
// separators correctly but Excel still evaluates a leading =, +, - or @.
func csvSafeCell(value string) string {
	if strings.HasPrefix(value, "=") || strings.HasPrefix(value, "+") ||
		strings.HasPrefix(value, "-") || strings.HasPrefix(value, "@") {
		return "'" + value
	}
	return value
}
