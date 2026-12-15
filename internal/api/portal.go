package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type OrgPortalFaqItem struct {
	Q string `json:"q"`
	A string `json:"a"`
}

type OrgPortalTemplate struct {
	BrandTitle           string             `json:"brandTitle"`
	Tagline              string             `json:"tagline"`
	HeroTitle            string             `json:"heroTitle"`
	HeroSubtitle         string             `json:"heroSubtitle"`
	SearchPlaceholder    string             `json:"searchPlaceholder"`
	AccentPreset         string             `json:"accentPreset"`
	LogoURL              string             `json:"logoUrl"`
	BannerNotice         string             `json:"bannerNotice"`
	SupportEmail         string             `json:"supportEmail"`
	SupportPhone         string             `json:"supportPhone"`
	OfficialWebsite      string             `json:"officialWebsite"`
	FooterCopyright      string             `json:"footerCopyright"`
	ShowGuideSection     bool               `json:"showGuideSection"`
	ShowStandardsSection bool               `json:"showStandardsSection"`
	ShowFaqSection       bool               `json:"showFaqSection"`
	CustomFaq            []OrgPortalFaqItem `json:"customFaq"`
}

type OrgCustomPortal struct {
	Enabled          bool              `json:"enabled"`
	CustomDomain     string            `json:"customDomain"`
	DomainStatus     string            `json:"domainStatus"` // unconfigured | pending | verified
	DNSRecordType    string            `json:"dnsRecordType"` // TXT | CNAME
	DNSRecordHost    string            `json:"dnsRecordHost"`
	DNSRecordValue   string            `json:"dnsRecordValue"`
	CnameTarget      string            `json:"cnameTarget"`
	VerificationTok  string            `json:"verificationToken"`
	VerifiedAt       *string           `json:"verifiedAt"`
	LastCheckedAt    *string           `json:"lastCheckedAt"`
	LastCheckMessage string            `json:"lastCheckMessage"`
	Template         OrgPortalTemplate `json:"template"`
}

type ResolvedOrgPortal struct {
	OrgID    string            `json:"orgId"`
	OrgName  string            `json:"orgName"`
	Domain   string            `json:"domain"`
	Template OrgPortalTemplate `json:"template"`
}

var (
	portalFQDNRe = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	portalIPv4Re = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)
	portalBlock  = []string{".local", ".localhost", ".internal", ".lan", ".home.arpa"}
	portalThemes = map[string]bool{
		"cobalt-trust":     true,
		"emerald-medical":  true,
		"obsidian-luxury":  true,
		"slate-industrial": true,
	}
)

func normalizePortalHostname(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	if strings.Contains(trimmed, ":") && !strings.HasPrefix(trimmed, "[") {
		trimmed = strings.SplitN(trimmed, ":", 2)[0]
	}
	return strings.TrimRight(trimmed, ".")
}

func validatePortalDomain(raw, platformHost string) (string, string) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", "Domain is required"
	}
	if strings.Contains(trimmed, "://") || strings.ContainsAny(trimmed, "/?# \t\r\n") {
		return "", "Enter only the hostname (e.g. verify.example.com), without http:// or paths"
	}
	if strings.Contains(trimmed, ":") {
		return "", "Domain must not include a port number"
	}
	norm := strings.TrimRight(trimmed, ".")
	if len(norm) < 4 || len(norm) > 253 {
		return "", "Invalid domain format (expected e.g. verify.yourbrand.com)"
	}
	if norm == "localhost" || portalIPv4Re.MatchString(norm) {
		return "", "Localhost, IP addresses, and internal hostnames are not permitted"
	}
	for _, sfx := range portalBlock {
		if strings.HasSuffix(norm, sfx) {
			return "", "Localhost, IP addresses, and internal hostnames are not permitted"
		}
	}
	if !portalFQDNRe.MatchString(norm) {
		return "", "Invalid domain format (expected e.g. verify.yourbrand.com)"
	}
	cleanPlat := normalizePortalHostname(platformHost)
	if cleanPlat != "" && norm == cleanPlat {
		return "", "Custom domain cannot be the same as the platform primary domain"
	}
	return norm, ""
}

func validateSafeHTTPSURL(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", "Invalid URL format"
	}
	if strings.ToLower(u.Scheme) != "https" {
		return "", "Only https:// URLs are allowed"
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "0.0.0.0" || host == "::1" || host == "169.254.169.254" ||
		strings.HasPrefix(host, "10.") || strings.HasPrefix(host, "192.168.") {
		return "", "Private or loopback URLs are not allowed"
	}
	for _, sfx := range portalBlock {
		if strings.HasSuffix(host, sfx) {
			return "", "Private or loopback URLs are not allowed"
		}
	}
	return u.String(), ""
}

func buildDefaultPortalTemplate(orgName string) OrgPortalTemplate {
	safe := strings.TrimSpace(orgName)
	if safe == "" {
		safe = "Brand"
	}
	return OrgPortalTemplate{
		BrandTitle:           safe + " 官方防伪查验中心",
		Tagline:              safe + " · GS1 Digital Link · OpenEPCIS 2.0",
		HeroTitle:            safe + " 官方正品查验与溯源",
		HeroSubtitle:         fmt.Sprintf("输入包装上的 %s 专属防伪码或扫描 GS1 二维码，实时验证真伪并查看官方供应链流转记录。", safe),
		SearchPlaceholder:    "输入防伪码（如 SN-XXXX-XXXX-XXXX-CC）或 GS1 链接",
		AccentPreset:         "cobalt-trust",
		LogoURL:              "",
		BannerNotice:         "",
		SupportEmail:         "",
		SupportPhone:         "",
		OfficialWebsite:      "",
		FooterCopyright:      fmt.Sprintf("© %d %s. All rights reserved.", time.Now().Year(), safe),
		ShowGuideSection:     true,
		ShowStandardsSection: true,
		ShowFaqSection:       true,
		CustomFaq:            []OrgPortalFaqItem{},
	}
}

func cnameTargetFromIssuer(issuerURL string) string {
	u, err := url.Parse(strings.TrimSpace(issuerURL))
	if err == nil && u.Hostname() != "" {
		return normalizePortalHostname(u.Hostname())
	}
	return "verify.sn-platform.io"
}

func buildDNSVerificationRecord(domain, recordType, token, cnameTarget string) (string, string, string) {
	cleanDomain := normalizePortalHostname(domain)
	cleanTarget := normalizePortalHostname(cnameTarget)
	if cleanTarget == "" {
		cleanTarget = "verify.sn-platform.io"
	}
	if recordType == "CNAME" {
		return cleanDomain, cleanTarget, cleanTarget
	}
	host := ""
	if cleanDomain != "" {
		host = "_sn-verify." + cleanDomain
	}
	val := ""
	if token != "" {
		val = "sn-verify=" + token
	}
	return host, val, cleanTarget
}

func buildDefaultOrgPortal(orgName, issuerURL string) *OrgCustomPortal {
	return &OrgCustomPortal{
		Enabled:          false,
		CustomDomain:     "",
		DomainStatus:     "unconfigured",
		DNSRecordType:    "TXT",
		DNSRecordHost:    "",
		DNSRecordValue:   "",
		CnameTarget:      cnameTargetFromIssuer(issuerURL),
		VerificationTok:  randomHex(12),
		VerifiedAt:       nil,
		LastCheckedAt:    nil,
		LastCheckMessage: "",
		Template:         buildDefaultPortalTemplate(orgName),
	}
}

func parseOrgCustomPortal(rawJSON, orgName, issuerURL string) *OrgCustomPortal {
	def := buildDefaultOrgPortal(orgName, issuerURL)
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return def
	}
	var parsed OrgCustomPortal
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return def
	}
	if parsed.DomainStatus == "" {
		parsed.DomainStatus = "unconfigured"
	}
	if parsed.DNSRecordType != "CNAME" {
		parsed.DNSRecordType = "TXT"
	}
	if parsed.CnameTarget == "" {
		parsed.CnameTarget = def.CnameTarget
	}
	if parsed.VerificationTok == "" {
		parsed.VerificationTok = def.VerificationTok
	}
	if parsed.Template.BrandTitle == "" {
		parsed.Template = def.Template
	}
	if !portalThemes[parsed.Template.AccentPreset] {
		parsed.Template.AccentPreset = "cobalt-trust"
	}
	if parsed.Template.CustomFaq == nil {
		parsed.Template.CustomFaq = []OrgPortalFaqItem{}
	}
	return &parsed
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		return string(r[:max])
	}
	return string(r)
}

func (s *Server) loadOrgPortalRecord(orgID string) (string, string, *OrgCustomPortal, error) {
	var name, status, raw string
	err := s.withStore(func(db *sql.DB) error {
		return db.QueryRow(
			`SELECT name, COALESCE(NULLIF(status,''),'active'), COALESCE(custom_portal_json,'') FROM organizations WHERE id = ?`,
			orgID,
		).Scan(&name, &status, &raw)
	})
	if err != nil {
		return "", "", nil, err
	}
	return name, status, parseOrgCustomPortal(raw, name, s.cfgMgr.Get().IssuerURL), nil
}

func (s *Server) saveOrgCustomPortal(ctx context.Context, orgID string, p *OrgCustomPortal) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.withStore(func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, `UPDATE organizations SET custom_portal_json = ? WHERE id = ?`, string(b), orgID)
		return err
	})
}

func (s *Server) resolveOrgPortalForHost(host string) *ResolvedOrgPortal {
	clean := normalizePortalHostname(host)
	if clean == "" {
		return nil
	}
	orgs := s.listOrganizations()
	for _, o := range orgs {
		if o.Status == "archived" || o.CustomPortal == nil {
			continue
		}
		p := o.CustomPortal
		if !p.Enabled || p.DomainStatus != "verified" {
			continue
		}
		if normalizePortalHostname(p.CustomDomain) == clean {
			return &ResolvedOrgPortal{
				OrgID:    o.ID,
				OrgName:  o.Name,
				Domain:   p.CustomDomain,
				Template: p.Template,
			}
		}
	}
	return nil
}

// PATCH /api/organizations/{id}/portal-access — Super Admin only.
func (s *Server) handleToggleOrgPortalAccess(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	if !u.isPlatformSuper() {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "Only platform super administrators can enable or disable custom domain portal access",
		})
		return
	}
	orgID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	orgName, status, portal, err := s.loadOrgPortalRecord(orgID)
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load organization"})
		return
	}
	if status == "archived" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Cannot modify custom portal access for an archived organization"})
		return
	}
	portal.Enabled = req.Enabled
	if err := s.saveOrgCustomPortal(r.Context(), orgID, portal); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save portal access"})
		return
	}
	actionMsg := fmt.Sprintf("Disabled custom domain & branded portal access for %s", orgID)
	if req.Enabled {
		actionMsg = fmt.Sprintf("Enabled custom domain & branded portal access for %s", orgID)
	}
	s.writeAudit(r, u, "org.portal.access", orgName, "success", actionMsg)
	org, ok := s.getOrganizationFor(u, orgID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"organization": org})
}

// PUT /api/organizations/{id}/portal — Super Admin or Org Admin (requires portal.Enabled).
func (s *Server) handleUpdateOrgPortal(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	orgID := strings.TrimSpace(r.PathValue("id"))
	if !s.canManageOrg(u, orgID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only organization admins or super admins can configure this portal"})
		return
	}
	orgName, status, portal, err := s.loadOrgPortalRecord(orgID)
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load organization"})
		return
	}
	if status == "archived" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Archived organizations cannot update custom portals"})
		return
	}
	if !portal.Enabled {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "Custom domain and branded portal access is not enabled for this organization. Please contact the platform super administrator.",
		})
		return
	}

	var req struct {
		CustomDomain  *string `json:"customDomain"`
		DNSRecordType *string `json:"dnsRecordType"`
		Template      *struct {
			BrandTitle           *string            `json:"brandTitle"`
			Tagline              *string            `json:"tagline"`
			HeroTitle            *string            `json:"heroTitle"`
			HeroSubtitle         *string            `json:"heroSubtitle"`
			SearchPlaceholder    *string            `json:"searchPlaceholder"`
			AccentPreset         *string            `json:"accentPreset"`
			LogoURL              *string            `json:"logoUrl"`
			BannerNotice         *string            `json:"bannerNotice"`
			SupportEmail         *string            `json:"supportEmail"`
			SupportPhone         *string            `json:"supportPhone"`
			OfficialWebsite      *string            `json:"officialWebsite"`
			FooterCopyright      *string            `json:"footerCopyright"`
			ShowGuideSection     *bool              `json:"showGuideSection"`
			ShowStandardsSection *bool              `json:"showStandardsSection"`
			ShowFaqSection       *bool              `json:"showFaqSection"`
			CustomFaq            []OrgPortalFaqItem `json:"customFaq"`
		} `json:"template"`
	}
	if decodeJSON(r, &req) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}

	cnameTarget := cnameTargetFromIssuer(s.cfgMgr.Get().IssuerURL)
	if req.CustomDomain != nil || req.DNSRecordType != nil {
		nextType := portal.DNSRecordType
		if req.DNSRecordType != nil {
			if *req.DNSRecordType == "CNAME" {
				nextType = "CNAME"
			} else {
				nextType = "TXT"
			}
		}
		rawDomain := portal.CustomDomain
		if req.CustomDomain != nil {
			rawDomain = strings.TrimSpace(*req.CustomDomain)
		}
		if rawDomain == "" {
			portal.CustomDomain = ""
			portal.DNSRecordType = nextType
			portal.DNSRecordHost = ""
			portal.DNSRecordValue = ""
			portal.CnameTarget = cnameTarget
			portal.DomainStatus = "unconfigured"
			portal.VerifiedAt = nil
			portal.LastCheckMessage = ""
		} else {
			normDomain, verr := validatePortalDomain(rawDomain, cnameTarget)
			if verr != "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": verr})
				return
			}
			for _, other := range s.listOrganizations() {
				if other.ID != orgID && other.Status != "archived" && other.CustomPortal != nil &&
					normalizePortalHostname(other.CustomPortal.CustomDomain) == normDomain {
					writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("Domain %s is already bound to another organization", normDomain)})
					return
				}
			}
			domainChanged := normalizePortalHostname(portal.CustomDomain) != normDomain
			typeChanged := portal.DNSRecordType != nextType
			portal.CustomDomain = normDomain
			portal.DNSRecordType = nextType
			if domainChanged || typeChanged || portal.DNSRecordValue == "" {
				if portal.VerificationTok == "" {
					portal.VerificationTok = randomHex(12)
				}
				host, val, target := buildDNSVerificationRecord(normDomain, nextType, portal.VerificationTok, cnameTarget)
				portal.DNSRecordHost = host
				portal.DNSRecordValue = val
				portal.CnameTarget = target
				portal.DomainStatus = "pending"
				portal.VerifiedAt = nil
				portal.LastCheckMessage = ""
			}
		}
	}

	if req.Template != nil {
		t := portal.Template
		if req.Template.LogoURL != nil {
			norm, verr := validateSafeHTTPSURL(*req.Template.LogoURL)
			if verr != "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Logo URL: " + verr})
				return
			}
			t.LogoURL = norm
		}
		if req.Template.OfficialWebsite != nil {
			norm, verr := validateSafeHTTPSURL(*req.Template.OfficialWebsite)
			if verr != "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Official website URL: " + verr})
				return
			}
			t.OfficialWebsite = norm
		}
		if req.Template.BrandTitle != nil {
			v := truncateRunes(*req.Template.BrandTitle, 80)
			if v == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Brand title cannot be empty"})
				return
			}
			t.BrandTitle = v
		}
		if req.Template.HeroTitle != nil {
			v := truncateRunes(*req.Template.HeroTitle, 100)
			if v == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Hero headline cannot be empty"})
				return
			}
			t.HeroTitle = v
		}
		if req.Template.Tagline != nil {
			t.Tagline = truncateRunes(*req.Template.Tagline, 120)
		}
		if req.Template.HeroSubtitle != nil {
			t.HeroSubtitle = truncateRunes(*req.Template.HeroSubtitle, 260)
		}
		if req.Template.SearchPlaceholder != nil {
			t.SearchPlaceholder = truncateRunes(*req.Template.SearchPlaceholder, 120)
		}
		if req.Template.AccentPreset != nil && portalThemes[*req.Template.AccentPreset] {
			t.AccentPreset = *req.Template.AccentPreset
		}
		if req.Template.BannerNotice != nil {
			t.BannerNotice = truncateRunes(*req.Template.BannerNotice, 160)
		}
		if req.Template.SupportEmail != nil {
			t.SupportEmail = truncateRunes(*req.Template.SupportEmail, 120)
		}
		if req.Template.SupportPhone != nil {
			t.SupportPhone = truncateRunes(*req.Template.SupportPhone, 60)
		}
		if req.Template.FooterCopyright != nil {
			t.FooterCopyright = truncateRunes(*req.Template.FooterCopyright, 140)
		}
		if req.Template.ShowGuideSection != nil {
			t.ShowGuideSection = *req.Template.ShowGuideSection
		}
		if req.Template.ShowStandardsSection != nil {
			t.ShowStandardsSection = *req.Template.ShowStandardsSection
		}
		if req.Template.ShowFaqSection != nil {
			t.ShowFaqSection = *req.Template.ShowFaqSection
		}
		if req.Template.CustomFaq != nil {
			faqs := make([]OrgPortalFaqItem, 0, len(req.Template.CustomFaq))
			for _, f := range req.Template.CustomFaq {
				if len(faqs) >= 8 {
					break
				}
				q := truncateRunes(f.Q, 160)
				a := truncateRunes(f.A, 600)
				if q != "" && a != "" {
					faqs = append(faqs, OrgPortalFaqItem{Q: q, A: a})
				}
			}
			t.CustomFaq = faqs
		}
		portal.Template = t
	}

	if err := s.saveOrgCustomPortal(r.Context(), orgID, portal); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save custom portal"})
		return
	}
	s.writeAudit(r, u, "org.portal.update", orgName, "success",
		fmt.Sprintf("Updated custom portal settings (domain=%s, status=%s)", portal.CustomDomain, portal.DomainStatus))
	org, ok := s.getOrganizationFor(u, orgID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"organization": org})
}

// POST /api/organizations/{id}/portal/verify-dns — real TXT / CNAME DNS lookup.
func (s *Server) handleVerifyOrgPortalDNS(w http.ResponseWriter, r *http.Request, u *AuthedRequest) {
	orgID := strings.TrimSpace(r.PathValue("id"))
	if !s.canManageOrg(u, orgID) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Only organization admins or super admins can verify this domain"})
		return
	}
	_, status, portal, err := s.loadOrgPortalRecord(orgID)
	if err != nil {
		if err == sql.ErrNoRows {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load organization"})
		return
	}
	if status == "archived" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Archived organizations cannot verify custom domains"})
		return
	}
	if !portal.Enabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Custom domain portal access is not enabled for this organization"})
		return
	}
	if portal.CustomDomain == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please configure a custom domain first"})
		return
	}

	now := nowISO()
	portal.LastCheckedAt = &now
	verified := false
	detailMessage := ""

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	resolver := &net.Resolver{}

	if portal.DNSRecordType == "CNAME" {
		cname, lookupErr := resolver.LookupCNAME(ctx, portal.CustomDomain)
		if lookupErr != nil {
			detailMessage = fmt.Sprintf("DNS query for %s did not find the required CNAME record (%v)", portal.CustomDomain, lookupErr)
		} else {
			got := normalizePortalHostname(cname)
			expected := normalizePortalHostname(portal.DNSRecordValue)
			if got == expected {
				verified = true
				detailMessage = fmt.Sprintf("CNAME record verified (%s → %s)", portal.CustomDomain, expected)
			} else {
				detailMessage = fmt.Sprintf("CNAME record points to %s (expected %s)", got, expected)
			}
		}
	} else {
		txts, lookupErr := resolver.LookupTXT(ctx, portal.DNSRecordHost)
		if lookupErr != nil {
			detailMessage = fmt.Sprintf("DNS query for %s did not find the required TXT record (%v)", portal.DNSRecordHost, lookupErr)
		} else {
			for _, v := range txts {
				if strings.TrimSpace(v) == portal.DNSRecordValue {
					verified = true
					break
				}
			}
			if verified {
				detailMessage = fmt.Sprintf("TXT record verified on %s", portal.DNSRecordHost)
			} else {
				detailMessage = fmt.Sprintf("TXT record not matched on %s (expected %s)", portal.DNSRecordHost, portal.DNSRecordValue)
			}
		}
	}

	if verified {
		portal.DomainStatus = "verified"
		portal.VerifiedAt = &now
	} else {
		portal.DomainStatus = "pending"
		portal.VerifiedAt = nil
	}
	portal.LastCheckMessage = detailMessage
	if err := s.saveOrgCustomPortal(r.Context(), orgID, portal); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save DNS verification result"})
		return
	}
	resultStr := "denied"
	if verified {
		resultStr = "success"
	}
	s.writeAudit(r, u, "org.portal.verify_dns", portal.CustomDomain, resultStr, detailMessage)
	org, ok := s.getOrganizationFor(u, orgID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Organization not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"verified":     verified,
		"message":      detailMessage,
		"organization": org,
	})
}
