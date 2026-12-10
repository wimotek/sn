package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"regexp"
	"testing"
)

// legacyComputeCheckDigits is a verbatim copy of the pre-refactor V1
// algorithm. It exists only to prove that generalizing the payload length did
// not change a single check digit for codes already in the database.
func legacyComputeCheckDigits(payload12, secretKey string) (string, error) {
	if len(payload12) != 12 {
		return "", errBadLength
	}
	weightedSum := 0
	for i := 0; i < len(payload12); i++ {
		val, ok := alphaMap[payload12[i]]
		if !ok {
			return "", errBadChar
		}
		weight := 1
		if i%2 == 1 {
			weight = 3
		}
		weight += i % 5
		weightedSum = (weightedSum + val*weight) % 32
	}
	structural := CrockfordAlphabet[(32-weightedSum)%32]
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte("SN:V1:" + payload12))
	sum := mac.Sum(nil)
	cryptoDigit := CrockfordAlphabet[sum[0]&31]
	return string([]byte{structural, cryptoDigit}), nil
}

var (
	errBadLength = &testErr{"payload must be 12 characters"}
	errBadChar   = &testErr{"invalid Crockford character"}
)

type testErr struct{ msg string }

func (e *testErr) Error() string { return e.msg }

func TestV1CheckDigitsUnchanged(t *testing.T) {
	payloads := []string{
		"0123456789AB",
		"ABCDEFGHJKMN",
		"ZZZZZZZZZZZZ",
		"000000000000",
		"M0N9PQRSTVWX",
	}
	keys := []string{"unit-test-key", "", "a-very-long-production-hmac-key-0123456789"}
	for _, key := range keys {
		for _, p := range payloads {
			got, err := ComputeCheckDigits(p, key)
			if err != nil {
				t.Fatalf("ComputeCheckDigits(%q): %v", p, err)
			}
			want, err := legacyComputeCheckDigits(p, key)
			if err != nil {
				t.Fatalf("legacy(%q): %v", p, err)
			}
			if got != want {
				t.Fatalf("V1 regression: key=%q payload=%q got %q want %q", key, p, got, want)
			}
		}
	}
}

func TestV1FormatUnchanged(t *testing.T) {
	// Use a payload free of I/L/O/U: NormalizeCode intentionally folds those,
	// exactly as the original V1 FormatSerialCode did.
	got := FormatSerialCode("SNABCDEFGHJKMNXY", "SN")
	want := "SN-ABCD-EFGH-JKMN-XY"
	if got != want {
		t.Fatalf("V1 display format changed: got %q want %q", got, want)
	}
	if s := FormatSerialCode("not-a-code", "SN"); s != "NOT-A-CODE" {
		t.Fatalf("unmatched input should round-trip uppercased, got %q", s)
	}
}

func TestV1RoundTrip(t *testing.T) {
	v1 := Scheme{Prefix: "SN", TotalLength: 16}
	code, serial, err := GenerateSingleCode("round-trip-key", "BATCH-1", v1)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^SN-[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{2}$`).MatchString(code) {
		t.Fatalf("unexpected V1 code shape: %q", code)
	}
	if len(serial) != 14 {
		t.Fatalf("V1 serial (GS1 AI 21) length = %d, want 14", len(serial))
	}
	ok, formatted, prefix := VerifyCodeChecksum(code, "round-trip-key", []Scheme{v1})
	if !ok || formatted != code || prefix != "SN" {
		t.Fatalf("V1 round trip failed: ok=%t formatted=%q prefix=%q", ok, formatted, prefix)
	}
}

func TestCustomSchemesAcrossFullRange(t *testing.T) {
	for total := MinTotalLength; total <= MaxTotalLength; total++ {
		for _, prefix := range []string{"S", "WX", "AB3"} {
			s := Scheme{Prefix: prefix, TotalLength: total}
			if err := s.Validate(); err != nil {
				t.Fatalf("scheme %s/%d rejected: %v", prefix, total, err)
			}
			code, serial, err := GenerateSingleCode("custom-key", "BATCH", s)
			if err != nil {
				t.Fatalf("generate %s/%d: %v", prefix, total, err)
			}
			if len(NormalizeCode(code)) != total {
				t.Fatalf("normalized length = %d, want %d for %q", len(NormalizeCode(code)), total, code)
			}
			if len(serial) < 1 || len(serial) > 20 {
				t.Fatalf("GS1 AI(21) serial out of 1..20 range: %q", serial)
			}
			ok, formatted, matched := VerifyCodeChecksum(code, "custom-key", []Scheme{s})
			if !ok || matched != prefix || formatted != code {
				t.Fatalf("verify %s/%d failed: ok=%t matched=%q formatted=%q", prefix, total, ok, matched, formatted)
			}
		}
	}
}

func TestRetiredSchemeStillVerifies(t *testing.T) {
	v1 := Scheme{Prefix: "SN", TotalLength: 16}
	wx := Scheme{Prefix: "WX", TotalLength: 12}
	oldCode, _, err := GenerateSingleCode("mix-key", "B", v1)
	if err != nil {
		t.Fatal(err)
	}
	newCode, _, err := GenerateSingleCode("mix-key", "B", wx)
	if err != nil {
		t.Fatal(err)
	}
	// The registry keeps retired entries; both generations must still pass.
	schemes := []Scheme{v1, wx}
	for _, c := range []string{oldCode, newCode} {
		ok, _, _ := VerifyCodeChecksum(c, "mix-key", schemes)
		if !ok {
			t.Fatalf("code %q no longer verifies after switching the active scheme", c)
		}
	}
}

func TestSchemeValidation(t *testing.T) {
	bad := []Scheme{
		{Prefix: "SN", TotalLength: 7},
		{Prefix: "SN", TotalLength: 21},
		{Prefix: "", TotalLength: 16},
		{Prefix: "TOOLONG", TotalLength: 16},
		{Prefix: "O", TotalLength: 16},
		{Prefix: "SN", TotalLength: 5},
	}
	for _, s := range bad {
		if err := s.Validate(); err == nil {
			t.Fatalf("expected rejection for %+v", s)
		}
	}
}

func TestNormalizeAliasDoesNotFoldAmbiguousChars(t *testing.T) {
	a := NormalizeAlias(" ab-o1 ")
	b := NormalizeAlias("ABO1")
	if a != "ABO1" || b != "ABO1" {
		t.Fatalf("separator normalization broken: %q %q", a, b)
	}
	if NormalizeAlias("O1") == NormalizeCode("O1") {
		t.Fatal("alias normalization must NOT apply the Crockford O/I/L folding")
	}
}

func TestResolveSerialAndGS1Extraction(t *testing.T) {
	wx := Scheme{Prefix: "WX", TotalLength: 12}
	_, serial, err := GenerateSingleCode("gs1-key", "BATCH", wx)
	if err != nil {
		t.Fatal(err)
	}
	formatted, ok := ResolveSerial(serial, "gs1-key", []Scheme{wx})
	if !ok {
		t.Fatal("GS1 resolver could not reconstruct the official code")
	}
	code, gtin := ExtractFromInput("https://verify.example.com/01/06971234567892/21/"+serial, []Scheme{wx})
	if gtin != "06971234567892" || code != formatted {
		t.Fatalf("GS1 Digital Link extraction: code=%q want=%q gtin=%q", code, formatted, gtin)
	}
}

func TestInternalProductLinkExtraction(t *testing.T) {
	wx := Scheme{Prefix: "WX", TotalLength: 12}
	_, serial, err := GenerateSingleCode("internal-key", "BATCH", wx)
	if err != nil {
		t.Fatal(err)
	}
	formatted, ok := ResolveSerial(serial, "internal-key", []Scheme{wx})
	if !ok {
		t.Fatal("internal resolver could not reconstruct the official code")
	}
	code, gtin := ExtractFromInput("https://verify.example.com/p/SKU-INTERNAL-01/"+serial, []Scheme{wx})
	if gtin != "" || code != formatted {
		t.Fatalf("internal product link extraction: code=%q want=%q gtin=%q (want empty)", code, formatted, gtin)
	}
}
