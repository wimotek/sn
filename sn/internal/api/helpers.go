package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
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

// emailLocalRe validates the local (before-@) part. It accepts the RFC 5321
// "atom" character set plus a single dot, and forbids a leading/trailing dot or
// consecutive dots (handled separately). It is a shape gate, not a full RFC 5322
// grammar: quoted strings and angle-addr forms are deliberately not supported.
var emailLocalRe = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+/=?^_` + "`" + `.-]+$`)

// emailDomainLabelRe validates one dot-separated domain label: starts and ends
// with an alphanumeric, with alphanumerics or hyphens in between. This accepts
// punycode (xn--p1ai) and numeric labels (IP-literal domains) while rejecting
// hyphen-anchored or empty labels.
var emailDomainLabelRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)

func validEmail(raw string) bool {
	e := strings.TrimSpace(raw)
	if len(e) == 0 || len(e) > 254 {
		return false
	}
	// Exactly one structural '@'; a local part containing more than one '@' is
	// rejected outright (quoted-local-parts are not supported).
	at := strings.Index(e, "@")
	if at <= 0 || at == len(e)-1 || strings.Count(e, "@") != 1 {
		return false
	}
	local := e[:at]
	domain := e[at+1:]
	// Local part: length, no leading/trailing dot, no consecutive dots.
	if len(local) > 64 || local[0] == '.' || local[len(local)-1] == '.' ||
		strings.Contains(local, "..") || !emailLocalRe.MatchString(local) {
		return false
	}
	// Domain: length, no leading/trailing dot, no consecutive dots, at least one
	// dot (a TLD), and every label must be a valid DNS label with the final
	// label (TLD) at least two characters long.
	if len(domain) > 253 || strings.Contains(domain, "..") ||
		domain[0] == '.' || domain[len(domain)-1] == '.' || !strings.Contains(domain, ".") {
		return false
	}
	labels := strings.Split(domain, ".")
	for i, label := range labels {
		if !emailDomainLabelRe.MatchString(label) {
			return false
		}
		if i == len(labels)-1 && len(label) < 2 {
			return false
		}
	}
	return true
}

// permissionSubset reports whether every permission in `granted` is also held
// by `holder`. A holder containing "*" (super admin bootstrap) grants everything.
// This is the core of the permission-isolation rule: an admin may only grant what
// they already possess, so privilege cannot be escalated through user management.
func permissionSubset(granted, holder []string) bool {
	for _, p := range holder {
		if p == "*" {
			return true
		}
	}
	held := make(map[string]struct{}, len(holder))
	for _, p := range holder {
		held[p] = struct{}{}
	}
	for _, p := range granted {
		if p == "*" {
			// Granting the wildcard is an escalation; only an existing
			// super-admin (holder containing "*") passes the early return above.
			return false
		}
		if _, ok := held[p]; !ok {
			return false
		}
	}
	return true
}
