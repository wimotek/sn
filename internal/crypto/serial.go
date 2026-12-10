package crypto

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

const CrockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// MinTotalLength / MaxTotalLength bound the normalized code length. The GS1
// AI(21) serial itself stays within 1..20 CSET 82 characters.
const MinTotalLength = 8
const MaxTotalLength = 20

var alphaMap = func() map[byte]int {
	m := make(map[byte]int, len(CrockfordAlphabet))
	for i := 0; i < len(CrockfordAlphabet); i++ {
		m[CrockfordAlphabet[i]] = i
	}
	return m
}()

var gs1Regex = regexp.MustCompile(`/01/(\d{8,14})/21/([A-Za-z0-9\-_]+)`)

// internalLinkRegex matches the platform's own product link for
// internal-identity products (no GS1 GTIN): /p/{skuCode}/{serial}. The SKU
// code is the second-to-last segment, so the serial (last segment) is
// captured unambiguously; the returned code has an empty GTIN.
var internalLinkRegex = regexp.MustCompile(`/p/([^/]+)/([A-Za-z0-9\-_]+)$`)

// Scheme describes one registered code format. It is deliberately independent
// of config.CodeScheme so this package stays free of configuration concerns;
// the API layer converts between the two.
type Scheme struct {
	Prefix      string
	TotalLength int
}

func (s Scheme) PayloadLength() int { return s.TotalLength - len(s.Prefix) - 2 }

// Validate enforces the 8..20 total-length range, a 1..4 character Crockford
// prefix (no I/L/O/U ambiguity), and at least two payload characters.
func (s Scheme) Validate() error {
	if s.TotalLength < MinTotalLength || s.TotalLength > MaxTotalLength {
		return fmt.Errorf("total length must be between %d and %d", MinTotalLength, MaxTotalLength)
	}
	if len(s.Prefix) < 1 || len(s.Prefix) > 4 {
		return errors.New("prefix must be 1 to 4 characters")
	}
	for i := 0; i < len(s.Prefix); i++ {
		if _, ok := alphaMap[s.Prefix[i]]; !ok {
			return fmt.Errorf("prefix contains ambiguous character %q (use 0-9 A-Z excluding I, L, O, U)", s.Prefix[i])
		}
	}
	if s.PayloadLength() < 2 {
		return errors.New("total length leaves no room for a payload")
	}
	return nil
}

func NormalizeCode(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	replacer := strings.NewReplacer("-", "", "_", "", " ", "", "O", "0", "I", "1", "L", "1")
	return replacer.Replace(s)
}

// NormalizeAlias canonicalizes a legacy code for exact-match lookup. Unlike
// NormalizeCode it does NOT fold O/I/L into digits: two distinct historical
// codes must never collapse onto the same alias key.
func NormalizeAlias(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	replacer := strings.NewReplacer("-", "", "_", "", " ", "", "\t", "")
	return replacer.Replace(s)
}

// schemesLongestFirst avoids ambiguity when one registered prefix is a prefix
// of another (e.g. "S" and "SN" at the same total length).
func schemesLongestFirst(in []Scheme) []Scheme {
	out := append([]Scheme(nil), in...)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Prefix) > len(out[j].Prefix) })
	return out
}

// ResolveScheme finds the registered format matching a normalized code.
func ResolveScheme(norm string, schemes []Scheme) (Scheme, bool) {
	for _, s := range schemesLongestFirst(schemes) {
		if len(norm) == s.TotalLength && strings.HasPrefix(norm, s.Prefix) {
			return s, true
		}
	}
	return Scheme{}, false
}

// FormatSerialCode renders a normalized code in grouped display form. Grouping
// is purely presentational and driven by the matched prefix, so any registered
// format works; the common 16-character case renders as PREFIX-XXXX-XXXX-XXXX-CC.
func FormatSerialCode(normalized string, prefix string) string {
	clean := NormalizeCode(normalized)
	if prefix == "" || !strings.HasPrefix(clean, prefix) {
		return strings.ToUpper(strings.TrimSpace(normalized))
	}
	body := clean[len(prefix):]
	if len(body) < 4 {
		return strings.ToUpper(strings.TrimSpace(normalized))
	}
	payload, check := body[:len(body)-2], body[len(body)-2:]
	parts := []string{}
	for i := 0; i < len(payload); i += 4 {
		end := i + 4
		if end > len(payload) {
			end = len(payload)
		}
		parts = append(parts, payload[i:end])
	}
	parts = append(parts, check)
	return prefix + "-" + strings.Join(parts, "-")
}

// ComputeCheckDigits is length-agnostic. The weighting formula and the HMAC
// domain separator are intentionally unchanged from V1, so a 12-character
// payload yields exactly the same two digits as before the refactor.
func ComputeCheckDigits(payload, secretKey string) (string, error) {
	if len(payload) < 2 {
		return "", errors.New("payload must be at least 2 characters")
	}
	weightedSum := 0
	for i := 0; i < len(payload); i++ {
		val, ok := alphaMap[payload[i]]
		if !ok {
			return "", fmt.Errorf("invalid Crockford character: %c", payload[i])
		}
		weight := 1
		if i%2 == 1 {
			weight = 3
		}
		weight += i % 5
		weightedSum = (weightedSum + val*weight) % 32
	}
	structural := CrockfordAlphabet[(32-weightedSum)%32]

	// "SN:V1:" is a fixed HMAC domain separator for the check-digit algorithm.
	// Despite the name it has nothing to do with the configured prefix: it is a
	// namespace tag chosen when the algorithm was introduced. Its bytes MUST NOT
	// change, otherwise every code ever issued would fail verification.
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte("SN:V1:" + payload))
	sum := mac.Sum(nil)
	cryptoDigit := CrockfordAlphabet[sum[0]&31]

	return string([]byte{structural, cryptoDigit}), nil
}

// VerifyCodeChecksum checks the two trailing digits against ALL registered
// schemes, including retired ones. The returned prefix is the matched scheme's
// prefix (empty when no scheme matched, e.g. a legacy alias code).
func VerifyCodeChecksum(rawCode, secretKey string, schemes []Scheme) (bool, string, string) {
	norm := NormalizeCode(rawCode)
	s, ok := ResolveScheme(norm, schemes)
	if !ok {
		return false, strings.ToUpper(strings.TrimSpace(rawCode)), ""
	}
	payload := norm[len(s.Prefix) : len(norm)-2]
	supplied := norm[len(norm)-2:]
	expected, err := ComputeCheckDigits(payload, secretKey)
	if err != nil {
		return false, FormatSerialCode(norm, s.Prefix), s.Prefix
	}
	return hmac.Equal([]byte(expected), []byte(supplied)), FormatSerialCode(norm, s.Prefix), s.Prefix
}

func GenerateSingleCode(secretKey, batchSalt string, scheme Scheme) (code string, serial string, err error) {
	if err := scheme.Validate(); err != nil {
		return "", "", err
	}
	payloadLen := scheme.PayloadLength()
	// SHA-256 gives 32 bytes; digest[i]^digest[i+12] needs i+12 < 32, so up to
	// 19 payload characters are safe (max here is 17 for a 1-char prefix).
	entropy := make([]byte, 16)
	if _, err := rand.Read(entropy); err != nil {
		return "", "", err
	}
	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(tsBuf, uint64(time.Now().UnixNano()))

	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write(entropy)
	mac.Write([]byte(batchSalt))
	mac.Write(tsBuf)
	digest := mac.Sum(nil)

	var b strings.Builder
	b.Grow(payloadLen)
	for i := 0; i < payloadLen; i++ {
		idx := (digest[i] ^ digest[i+12]) & 31
		b.WriteByte(CrockfordAlphabet[idx])
	}
	payload := b.String()
	ck, err := ComputeCheckDigits(payload, secretKey)
	if err != nil {
		return "", "", err
	}
	norm := scheme.Prefix + payload + ck
	return FormatSerialCode(norm, scheme.Prefix), payload + ck, nil
}

// ExtractFromInput accepts a raw code, a GS1 Digital Link URL, or an
// internal product link (/p/{skuCode}/{serial}). For AI(21) serials the
// scheme is inferred from the serial length; otherwise the code is
// matched against the registry by prefix and length.
func ExtractFromInput(input string, schemes []Scheme) (code string, gtin string) {
	trimmed := strings.TrimSpace(input)
	if m := internalLinkRegex.FindStringSubmatch(trimmed); len(m) == 3 {
		serial := NormalizeCode(m[2])
		for _, s := range schemesLongestFirst(schemes) {
			if len(s.Prefix)+len(serial) == s.TotalLength {
				return FormatSerialCode(s.Prefix+serial, s.Prefix), ""
			}
		}
		if len(schemes) > 0 {
			return FormatSerialCode(schemes[0].Prefix+serial, schemes[0].Prefix), ""
		}
		return strings.ToUpper(serial), ""
	}
	if m := gs1Regex.FindStringSubmatch(trimmed); len(m) == 3 {
		serial := NormalizeCode(m[2])
		for _, s := range schemesLongestFirst(schemes) {
			if len(s.Prefix)+len(serial) == s.TotalLength {
				return FormatSerialCode(s.Prefix+serial, s.Prefix), m[1]
			}
		}
		// Fall back to the first scheme so an unknown serial still round-trips
		// into a well-formed candidate (verification will reject it).
		if len(schemes) > 0 {
			return FormatSerialCode(schemes[0].Prefix+serial, schemes[0].Prefix), m[1]
		}
		return strings.ToUpper(serial), m[1]
	}
	norm := NormalizeCode(trimmed)
	if s, ok := ResolveScheme(norm, schemes); ok {
		return FormatSerialCode(norm, s.Prefix), ""
	}
	return strings.ToUpper(trimmed), ""
}

// ResolveSerial reconstructs and verifies an official code from a GS1 AI(21)
// serial alone. Used by the GS1 resolver, which has no prefix in the URL.
func ResolveSerial(serial, secretKey string, schemes []Scheme) (formatted string, ok bool) {
	clean := NormalizeCode(serial)
	if len(clean) < 4 {
		return strings.ToUpper(strings.TrimSpace(serial)), false
	}
	for _, s := range schemesLongestFirst(schemes) {
		if len(s.Prefix)+len(clean) != s.TotalLength {
			continue
		}
		payload, supplied := clean[:len(clean)-2], clean[len(clean)-2:]
		expected, err := ComputeCheckDigits(payload, secretKey)
		if err != nil {
			continue
		}
		if hmac.Equal([]byte(expected), []byte(supplied)) {
			return FormatSerialCode(s.Prefix+clean, s.Prefix), true
		}
	}
	return strings.ToUpper(strings.TrimSpace(serial)), false
}
