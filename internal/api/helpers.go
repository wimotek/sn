package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newID(prefix string) string {
	return prefix + "-" + strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + randomHex(2)
}

func strPtr(s string) *string { return &s }

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func intToBool(i int) bool { return i != 0 }

func parseJSONArray(raw string) []string {
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func marshalJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// writeAudit appends an audit log entry. Failures are non-fatal.
func (s *Server) writeAudit(r *http.Request, u *AuthedRequest, action, target, result, detail string) {
	actor, role := "system", "system"
	if u != nil {
		actor, role = u.Username, u.Role
	}
	s.mu.RLock()
	store := s.store
	s.mu.RUnlock()
	if store == nil {
		return
	}
	_, _ = store.DB.ExecContext(r.Context(),
		`INSERT INTO audit_logs (id, actor, actor_role, action, target, result, ip, detail, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID("log"), actor, role, action, target, result, extractClientIP(r), detail, nowISO())
}

func decodeJSON(r *http.Request, out any) error {
	return json.NewDecoder(r.Body).Decode(out)
}

// geoBucket resolves a deterministic region label from an IP using a fixed preset table.
var geoPresets = []struct {
	IP, Country, Region, City, Label string
}{
	{"116.228.89.14", "CN", "Shanghai", "Shanghai", "CN / Shanghai"},
	{"113.108.16.42", "CN", "Guangdong", "Shenzhen", "CN / Shenzhen"},
	{"122.224.198.7", "CN", "Zhejiang", "Hangzhou", "CN / Hangzhou"},
	{"123.125.114.99", "CN", "Beijing", "Beijing", "CN / Beijing"},
	{"133.130.98.21", "JP", "Tokyo", "Shibuya", "JP / Tokyo"},
	{"103.21.244.18", "SG", "Singapore", "Singapore", "SG / Singapore"},
	{"198.51.100.44", "US", "California", "San Jose", "US / San Jose"},
	{"85.214.132.11", "DE", "Bavaria", "Munich", "DE / Munich"},
}

type GeoInfo struct {
	Country string
	Region  string
	City    string
	Label   string
}

func resolveGeo(ip, override string) GeoInfo {
	if strings.TrimSpace(override) != "" {
		for _, g := range geoPresets {
			if strings.EqualFold(g.Label, strings.TrimSpace(override)) {
				return GeoInfo{g.Country, g.Region, g.City, g.Label}
			}
		}
		parts := strings.SplitN(override, "/", 2)
		country := strings.TrimSpace(parts[0])
		city := country
		if len(parts) == 2 {
			city = strings.TrimSpace(parts[1])
		}
		return GeoInfo{country, city, city, country + " / " + city}
	}
	for _, g := range geoPresets {
		if g.IP == ip {
			return GeoInfo{g.Country, g.Region, g.City, g.Label}
		}
	}
	// deterministic bucket from IP bytes
	sum := 0
	for _, c := range ip {
		sum += int(c)
	}
	g := geoPresets[sum%len(geoPresets)]
	return GeoInfo{g.Country, g.Region, g.City, g.Label}
}

// deviceHashOf derives a stable device identifier from the User-Agent.
func deviceHashOf(ua string) string {
	sum := uint32(2166136261)
	for _, c := range ua {
		sum ^= uint32(c)
		sum *= 16777619
	}
	return "dev-" + strconv.FormatUint(uint64(sum), 16)
}

func isSafeWebhookURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return false
	}
	lower := strings.ToLower(raw)
	for _, blocked := range []string{"localhost", "127.0.0.1", "0.0.0.0", "::1", "192.168.", "10.", "172.16."} {
		if strings.Contains(lower, blocked) {
			return false
		}
	}
	return true
}
