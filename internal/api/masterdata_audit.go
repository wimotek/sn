package api

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// MasterDataChange is one field-level mutation of a dealer or warranty policy.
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

// handleListMasterDataChanges serves the master-data change log. Filters are
// pushed into SQL so a long-lived installation does not scan the whole table
// on every page load; only the free-text query is applied in Go.
func (s *Server) handleListMasterDataChanges(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	query := r.URL.Query()
	entityType := strings.ToLower(strings.TrimSpace(query.Get("entityType")))
	entityID := strings.TrimSpace(query.Get("entityId"))
	action := strings.ToLower(strings.TrimSpace(query.Get("action")))
	q := strings.ToLower(strings.TrimSpace(query.Get("q")))
	limit := 200
	if raw := query.Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 1000 {
		limit = 1000
	}

	where := []string{}
	args := []any{}
	if entityType == masterEntityDealer || entityType == masterEntityPolicy {
		where = append(where, "entity_type = ?")
		args = append(args, entityType)
	}
	if entityID != "" {
		where = append(where, "entity_id = ?")
		args = append(args, entityID)
	}
	if action != "" {
		where = append(where, "action = ?")
		args = append(args, action)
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
			if q != "" {
				hay := strings.ToLower(item.EntityName + " " + item.EntityID + " " + item.Actor + " " + item.Note)
				for _, change := range item.Changes {
					hay += " " + strings.ToLower(change.Field+" "+change.From+" "+change.To)
				}
				if !strings.Contains(hay, q) {
					continue
				}
			}
			if len(changes) >= limit {
				continue
			}
			changes = append(changes, item)
		}
		return rows.Err()
	})
	if err != nil {
		log.Printf("[sn] failed to load master data changes: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load master data changes"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": changes, "limit": limit})
}
