package api

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wimotek/sn/internal/db"
)

func newSkuTestServer(t *testing.T) (*Server, func()) {
	t.Helper()
	store, err := db.Open("sqlite3", filepath.Join(t.TempDir(), "sn.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return &Server{store: store}, func() { _ = store.Close() }
}

func skuRequest(s *Server, method, path, id, body string, u *AuthedRequest) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if id != "" {
		r.SetPathValue("id", id)
	}
	w := httptest.NewRecorder()
	switch method {
	case "POST":
		s.handleCreateSku(w, r, u)
	case "PATCH":
		s.handleUpdateSku(w, r, u)
	case "GET":
		s.handleListSkus(w, r, u)
	}
	return w
}

func decodeSku(t *testing.T, w *httptest.ResponseRecorder) SKU {
	t.Helper()
	var out struct {
		Sku SKU `json:"sku"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode sku response (%d): %v / %s", w.Code, err, w.Body.String())
	}
	return out.Sku
}

func TestValidSkuCode(t *testing.T) {
	cases := map[string]bool{
		"SN-PRO-01":             true,
		"A":                     true,
		"SKU_1.V2":              true,
		"":                      false,
		"bad space":             false,
		"bad/slash":             false,
		"中文":                    false,
		strings.Repeat("X", 65): false,
	}
	for in, want := range cases {
		if got := validSkuCode(normalizeSkuCode(in)); got != want {
			t.Errorf("validSkuCode(%q) = %v, want %v", in, got, want)
		}
	}
	if normalizeSkuCode("  sn-pro-01 ") != "SN-PRO-01" {
		t.Fatal("sku code must be trimmed and uppercased")
	}
}

// A new version of the same sku_code auto-retires the previously active one,
// and an identical identity is refused instead of creating junk versions.
func TestSkuVersioning(t *testing.T) {
	s, closeFn := newSkuTestServer(t)
	defer closeFn()
	u := &AuthedRequest{UserID: "u1", Username: "admin", Role: "super_admin"}

	v1 := decodeSku(t, skuRequest(s, "POST", "/api/reference/skus", "",
		`{"skuCode":"SN-PRO-01","gtin":"06971234567892","productName":"Alpine Reserve","brand":"Kestrel"}`, u))
	if v1.Version != 1 || v1.Status != "active" || len(v1.GTIN) != 14 {
		t.Fatalf("v1 = %+v", v1)
	}

	dup := skuRequest(s, "POST", "/api/reference/skus", "",
		`{"skuCode":"SN-PRO-01","gtin":"06971234567892","productName":"Alpine Reserve","brand":"Kestrel"}`, u)
	if dup.Code != 409 {
		t.Fatalf("identical identity should be 409, got %d: %s", dup.Code, dup.Body.String())
	}

	v2 := decodeSku(t, skuRequest(s, "POST", "/api/reference/skus", "",
		`{"skuCode":"SN-PRO-01","gtin":"06971234567892","productName":"Alpine Reserve 2027","brand":"Kestrel"}`, u))
	if v2.Version != 2 || v2.Status != "active" {
		t.Fatalf("v2 = %+v", v2)
	}

	list := skuRequest(s, "GET", "/api/reference/skus", "", "", u)
	var payload struct {
		Skus []SKU `json:"skus"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	statuses := map[int]string{}
	for _, k := range payload.Skus {
		statuses[k.Version] = k.Status
	}
	if statuses[1] != "retired" || statuses[2] != "active" {
		t.Fatalf("expected v1 retired / v2 active, got %v", statuses)
	}

	immutable := skuRequest(s, "PATCH", "/api/reference/skus/"+v2.ID, v2.ID,
		`{"productName":"tampered"}`, u)
	if immutable.Code != 400 {
		t.Fatalf("key fields must be immutable, got %d", immutable.Code)
	}
}

// Retiring a SKU that still owns a batch is blocked unless force is explicit,
// and both the blocked attempt and the forced one land in the change log.
func TestSkuRetireGuardAndChangeLog(t *testing.T) {
	s, closeFn := newSkuTestServer(t)
	defer closeFn()
	u := &AuthedRequest{UserID: "u1", Username: "admin", Role: "super_admin"}
	sku := decodeSku(t, skuRequest(s, "POST", "/api/reference/skus", "",
		`{"skuCode":"SN-GUARD-01","gtin":"06971234567892","productName":"Guarded Product","brand":"Kestrel"}`, u))

	if _, err := s.store.DB.Exec(
		`INSERT INTO batches (id, gtin, sku, sku_id, product_name, brand, batch_no, origin, mfg_date, exp_date, created_at)
		 VALUES ('batch-test-1','06971234567892','SN-GUARD-01',?,'Guarded Product','Kestrel','B-GUARD-1','CN','2026-12-01','2030-12-01','2026-12-01T00:00:00Z')`,
		sku.ID); err != nil {
		t.Fatalf("insert batch: %v", err)
	}

	blocked := skuRequest(s, "PATCH", "/api/reference/skus/"+sku.ID, sku.ID, `{"status":"retired"}`, u)
	if blocked.Code != 409 {
		t.Fatalf("expected 409 sku_in_use, got %d: %s", blocked.Code, blocked.Body.String())
	}
	if !strings.Contains(blocked.Body.String(), `"code":"sku_in_use"`) || !strings.Contains(blocked.Body.String(), `"batchRefs":1`) {
		t.Fatalf("409 must carry impact: %s", blocked.Body.String())
	}

	forced := skuRequest(s, "PATCH", "/api/reference/skus/"+sku.ID, sku.ID, `{"status":"retired","force":true}`, u)
	if forced.Code != 200 {
		t.Fatalf("forced retire should succeed, got %d: %s", forced.Code, forced.Body.String())
	}

	var actions []string
	rows, err := s.store.DB.Query(`SELECT action FROM master_data_changes WHERE entity_type = 'sku' ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if rows.Scan(&a) == nil {
			actions = append(actions, a)
		}
	}
	joined := strings.Join(actions, ",")
	if !strings.Contains(joined, "create") || !strings.Contains(joined, "retire_blocked") || !strings.Contains(joined, "retire") {
		t.Fatalf("change log missing expected actions: %v", actions)
	}
}

// Strong reference: generation refuses a missing or unknown skuId before it
// ever reaches the code-format / quota logic.
func TestGenerateCodesRequiresActiveSku(t *testing.T) {
	s, closeFn := newSkuTestServer(t)
	defer closeFn()
	u := &AuthedRequest{UserID: "u1", Username: "admin", Role: "super_admin"}
	call := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/codes/generate", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleGenerateCodes(w, r, u)
		return w
	}
	if w := call(`{"batchNo":"B-1","quantity":1,"productName":"Legacy"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "sku_id_required") {
		t.Fatalf("missing skuId must be 400: %d %s", w.Code, w.Body.String())
	}
	if w := call(`{"batchNo":"B-1","quantity":1,"skuId":"sku-does-not-exist"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "sku_not_found") {
		t.Fatalf("unknown skuId must be 400: %d %s", w.Code, w.Body.String())
	}
}
