package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func generateTestCertPair(t *testing.T, cn string) ([]byte, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{cn},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return certPEM, keyPEM
}

func TestLoadMountedTLSBaotaStandardPair(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM := generateTestCertPair(t, "sn.example.com")
	if err := os.WriteFile(filepath.Join(dir, "fullchain.pem"), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "privkey.pem"), keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	p, err := LoadMountedTLS("", "", dir)
	if err != nil {
		t.Fatalf("LoadMountedTLS returned error: %v", err)
	}
	if p == nil {
		t.Fatal("expected mounted TLSCertProvider, got nil")
	}
	if p.Source != "mounted" || p.Subject != "sn.example.com" {
		t.Fatalf("unexpected provider metadata: source=%q subject=%q", p.Source, p.Subject)
	}
	if got, err := p.GetCertificate(nil); err != nil || got == nil {
		t.Fatalf("GetCertificate failed: cert=%v err=%v", got, err)
	}
}

func TestLoadMountedTLSDomainNamedAndSubdir(t *testing.T) {
	// Arbitrary domain-named PEM + key
	dir := t.TempDir()
	certPEM, keyPEM := generateTestCertPair(t, "verify.brand.cn")
	if err := os.WriteFile(filepath.Join(dir, "verify.brand.cn_bundle.crt"), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "verify.brand.cn.key"), keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	p, err := LoadMountedTLS("", "", dir)
	if err != nil || p == nil || p.Subject != "verify.brand.cn" {
		t.Fatalf("domain-named discovery failed: p=%+v err=%v", p, err)
	}

	// Single domain subdirectory (e.g. mounting /www/server/panel/vhost/cert)
	parent := t.TempDir()
	sub := filepath.Join(parent, "verify.brand.cn")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "fullchain.pem"), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "privkey.pem"), keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	p2, err := LoadMountedTLS("", "", parent)
	if err != nil || p2 == nil || p2.Subject != "verify.brand.cn" {
		t.Fatalf("single-subdir discovery failed: p=%+v err=%v", p2, err)
	}
}

func TestLoadMountedTLSPermissionDeniedReportsDiagnostic(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses 0000 file mode; skipping permission-denied assertion")
	}
	dir := t.TempDir()
	certPEM, keyPEM := generateTestCertPair(t, "locked.example.com")
	if err := os.WriteFile(filepath.Join(dir, "fullchain.pem"), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "privkey.pem")
	if err := os.WriteFile(keyPath, keyPEM, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(keyPath, 0o600) }()

	p, err := LoadMountedTLS("", "", dir)
	if p != nil {
		t.Fatalf("expected nil provider for unreadable key, got %+v", p)
	}
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission") {
		t.Fatalf("expected permission diagnostic error, got %v", err)
	}
}

func TestEnsureSelfSignedTLSAndHotReload(t *testing.T) {
	dataDir := t.TempDir()
	p, err := EnsureSelfSignedTLS(dataDir)
	if err != nil || p == nil || p.Source != "self-signed" {
		t.Fatalf("EnsureSelfSignedTLS failed: p=%+v err=%v", p, err)
	}

	// Simulate hot-reload of a mounted cert
	certsDir := t.TempDir()
	cert1, key1 := generateTestCertPair(t, "v1.example.com")
	certPath := filepath.Join(certsDir, "fullchain.pem")
	keyPath := filepath.Join(certsDir, "privkey.pem")
	if err := os.WriteFile(certPath, cert1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, key1, 0o600); err != nil {
		t.Fatal(err)
	}
	mp, err := LoadMountedTLS("", "", certsDir)
	if err != nil || mp == nil || mp.Subject != "v1.example.com" {
		t.Fatalf("initial mounted load failed: %+v %v", mp, err)
	}

	cert2, key2 := generateTestCertPair(t, "v2.example.com")
	future := time.Now().Add(2 * time.Minute)
	if err := os.WriteFile(certPath, cert2, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, key2, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(certPath, future, future)
	_ = os.Chtimes(keyPath, future, future)

	// Expire reload throttle so GetCertificate checks immediately.
	mp.mu.Lock()
	mp.lastCheck = time.Now().Add(-time.Hour)
	mp.mu.Unlock()

	got, err := mp.GetCertificate(nil)
	if err != nil || got == nil || got.Leaf == nil || got.Leaf.Subject.CommonName != "v2.example.com" {
		t.Fatalf("hot-reload did not pick up renewed cert: got=%+v err=%v", got, err)
	}
}
