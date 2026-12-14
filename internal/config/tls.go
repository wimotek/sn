package config

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// certCandidates 按优先级探测挂载目录 (SN_CERTS_DIR, 默认 /certs) 里常见的
// 证书/私钥命名组合，涵盖宝塔面板 (fullchain.pem/privkey.pem、cert.pem/key.pem、
// certificate.pem/privateKey.pem)、Let's Encrypt、Kubernetes 与 Nginx 常见命名。
var certCandidates = [][2]string{
	{"fullchain.pem", "privkey.pem"},
	{"fullchain.pem", "prikey.pem"},
	{"fullchain", "prikey"},
	{"fullchain.crt", "privkey.key"},
	{"cert.pem", "key.pem"},
	{"certificate.pem", "privateKey.pem"},
	{"tls.crt", "tls.key"},
	{"server.crt", "server.key"},
}

const (
	maxCertFileBytes    = 1 << 20 // 1 MiB safety cap for PEM scanning
	certReloadCheckFreq = 30 * time.Second
)

// TLSCertProvider holds an already-parsed TLS certificate in memory (so it can
// be loaded before dropping root privileges) and opportunistically hot-reloads
// when the backing files are readable and modified (e.g. Baota auto-renewal).
type TLSCertProvider struct {
	CertFile string
	KeyFile  string
	Source   string // "explicit", "mounted", or "self-signed"
	Subject  string
	DNSNames []string
	NotAfter time.Time

	mu              sync.RWMutex
	cert            *tls.Certificate
	certModTime     time.Time
	keyModTime      time.Time
	lastCheck       time.Time
	reloadErrLogged bool
}

// GetCertificate satisfies tls.Config.GetCertificate.
func (p *TLSCertProvider) GetCertificate(_ *tls.ClientHelloInfo) (*tls.Certificate, error) {
	p.mu.RLock()
	if time.Since(p.lastCheck) < certReloadCheckFreq {
		c := p.cert
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.lastCheck) < certReloadCheckFreq {
		return p.cert, nil
	}
	p.lastCheck = time.Now()

	certSt, err1 := os.Stat(p.CertFile)
	keySt, err2 := os.Stat(p.KeyFile)
	if err1 != nil || err2 != nil {
		// Common after dropping privileges from root to 10001 on a 0700 host dir:
		// keep serving the valid in-memory certificate without breaking TLS.
		return p.cert, nil
	}
	if certSt.ModTime().Equal(p.certModTime) && keySt.ModTime().Equal(p.keyModTime) {
		return p.cert, nil
	}

	nextCert, subject, dnsNames, notAfter, err := loadAndParseKeyPair(p.CertFile, p.KeyFile)
	if err != nil {
		if !errors.Is(err, os.ErrPermission) && !p.reloadErrLogged {
			log.Printf("[sn] TLS certificate hot-reload skipped (%s): %v (keeping active cert)", p.CertFile, err)
			p.reloadErrLogged = true
		}
		return p.cert, nil
	}
	p.cert = nextCert
	p.Subject = subject
	p.DNSNames = dnsNames
	p.NotAfter = notAfter
	p.certModTime = certSt.ModTime()
	p.keyModTime = keySt.ModTime()
	p.reloadErrLogged = false
	log.Printf("[sn] TLS certificate hot-reloaded (cert=%s, subject=%s, expires=%s)", p.CertFile, subject, notAfter.Format(time.RFC3339))
	return p.cert, nil
}

// LoadMountedTLS attempts to load an explicit cert/key pair (SN_TLS_CERT /
// SN_TLS_KEY) or discover and validate a mounted certificate pair under
// certsDir (SN_CERTS_DIR, default /certs).
//
// Returns (nil, nil) when no mounted certificate is present.
// Returns (nil, err) with actionable diagnostics when a mounted directory or
// cert/key exists but cannot be read (e.g. root:root 0600 permission denied) or
// fails PEM/keypair validation.
func LoadMountedTLS(explicitCert, explicitKey, certsDir string) (*TLSCertProvider, error) {
	if explicitCert != "" || explicitKey != "" {
		if explicitCert == "" || explicitKey == "" {
			return nil, fmt.Errorf("SN_TLS_CERT and SN_TLS_KEY must both be set")
		}
		p, err := loadProviderFromFiles(explicitCert, explicitKey, "explicit")
		if err != nil {
			return nil, enrichPermissionHint(err, explicitCert, explicitKey)
		}
		return p, nil
	}

	if certsDir == "" {
		return nil, nil
	}

	entries, err := os.ReadDir(certsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("cannot read %s as uid=%d gid=%d: %w (host/Baota cert directories are typically owned by root; run without forcing --user 10001 so sn can load /certs before dropping privileges, or grant read+exec permission to uid 10001)", certsDir, os.Geteuid(), os.Getegid(), err)
		}
		return nil, fmt.Errorf("read certs directory %s: %w", certsDir, err)
	}
	if len(entries) == 0 {
		return nil, nil
	}

	p, issues := probeCertDir(certsDir, entries)
	if p != nil {
		return p, nil
	}

	// If the user mounted a parent directory (e.g. /www/server/panel/vhost/cert)
	// containing a single domain subdirectory, inspect that subdirectory too.
	var subDirs []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			subDirs = append(subDirs, filepath.Join(certsDir, e.Name()))
		}
	}
	if len(subDirs) == 1 {
		subEntries, subErr := os.ReadDir(subDirs[0])
		if subErr != nil {
			issues = append(issues, fmt.Sprintf("%s: %v", subDirs[0], subErr))
		} else if len(subEntries) > 0 {
			if subP, subIssues := probeCertDir(subDirs[0], subEntries); subP != nil {
				return subP, nil
			} else {
				issues = append(issues, subIssues...)
			}
		}
	}

	if len(issues) > 0 {
		return nil, fmt.Errorf("mounted certificates under %s failed validation (uid=%d gid=%d): %s", certsDir, os.Geteuid(), os.Getegid(), strings.Join(issues, "; "))
	}
	return nil, nil
}

// EnsureSelfSignedTLS reuses or generates a self-signed TLS certificate under
// ${dataDir}/certs and returns a ready TLSCertProvider.
func EnsureSelfSignedTLS(dataDir string) (*TLSCertProvider, error) {
	certPath, keyPath, err := ensureSelfSignedCert(dataDir)
	if err != nil {
		return nil, err
	}
	return loadProviderFromFiles(certPath, keyPath, "self-signed")
}

// EnsureTLS 返回可直接传给 http.ListenAndServeTLS 的证书与私钥路径（保留兼容）。
//
// 优先级：
//  1. 挂载目录里的可读且有效的证书对（用户自备正式证书）；
//  2. ${SN_DATA_DIR}/certs 下已生成的自签证书（复用，避免每次启动重新签发）；
//  3. 用 Go 标准库现场生成自签证书并落盘。
func EnsureTLS(dataDir, certsDir string) (certFile, keyFile string, err error) {
	if p, mountErr := LoadMountedTLS("", "", certsDir); p != nil {
		return p.CertFile, p.KeyFile, nil
	} else if mountErr != nil {
		log.Printf("[sn] WARNING: %v; falling back to self-signed certificate", mountErr)
	}
	return ensureSelfSignedCert(dataDir)
}

func probeCertDir(dir string, entries []os.DirEntry) (*TLSCertProvider, []string) {
	var issues []string

	// 1. Check well-known filename pairs first (Baota / Let's Encrypt / Nginx / K8s).
	for _, pair := range certCandidates {
		certPath := filepath.Join(dir, pair[0])
		keyPath := filepath.Join(dir, pair[1])

		certState := inspectCandidatePath(certPath)
		keyState := inspectCandidatePath(keyPath)
		if !certState.exists && !keyState.exists {
			continue
		}
		if certState.danglingSymlink {
			issues = append(issues, fmt.Sprintf("%s is a dangling symlink (target unreachable inside container)", certPath))
			continue
		}
		if keyState.danglingSymlink {
			issues = append(issues, fmt.Sprintf("%s is a dangling symlink (target unreachable inside container)", keyPath))
			continue
		}
		if certState.permErr != nil {
			issues = append(issues, formatPermIssue(certPath, certState.permErr))
			continue
		}
		if keyState.permErr != nil {
			issues = append(issues, formatPermIssue(keyPath, keyState.permErr))
			continue
		}
		if !certState.exists || !keyState.exists {
			continue
		}

		p, err := loadProviderFromFiles(certPath, keyPath, "mounted")
		if err == nil {
			return p, nil
		}
		issues = append(issues, fmt.Sprintf("(%s, %s): %v", pair[0], pair[1], enrichPermissionHint(err, certPath, keyPath)))
	}

	// 2. Generic fallback: scan arbitrary *.pem / *.crt / *.cer / *.key filenames
	//    (e.g. domain.pem + domain.key or example.com_bundle.crt + example.com.key).
	var certFiles []string
	var keyFiles []string
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		full := filepath.Join(dir, name)
		st, err := os.Stat(full)
		if err != nil {
			if _, lerr := os.Lstat(full); lerr == nil && os.IsNotExist(err) {
				issues = append(issues, fmt.Sprintf("%s is a dangling symlink", full))
			} else if errors.Is(err, os.ErrPermission) {
				issues = append(issues, formatPermIssue(full, err))
			}
			continue
		}
		if st.IsDir() || st.Size() == 0 || st.Size() > maxCertFileBytes {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			if errors.Is(err, os.ErrPermission) {
				issues = append(issues, formatPermIssue(full, err))
			}
			continue
		}
		hasCert := bytes.Contains(raw, []byte("-----BEGIN CERTIFICATE-----"))
		hasKey := bytes.Contains(raw, []byte("PRIVATE KEY-----"))
		if hasCert && hasKey {
			// Combined PEM file containing both cert chain and private key.
			if p, err := loadProviderFromFiles(full, full, "mounted"); err == nil {
				return p, nil
			}
		}
		if hasCert {
			certFiles = append(certFiles, full)
		}
		if hasKey {
			keyFiles = append(keyFiles, full)
		}
	}

	for _, cf := range certFiles {
		for _, kf := range keyFiles {
			if p, err := loadProviderFromFiles(cf, kf, "mounted"); err == nil {
				return p, nil
			}
		}
	}
	if len(certFiles) > 0 && len(keyFiles) > 0 {
		issues = append(issues, fmt.Sprintf("found %d cert file(s) and %d key file(s) in %s but none formed a matching X.509 keypair", len(certFiles), len(keyFiles), dir))
	}

	return nil, issues
}

type pathInspect struct {
	exists          bool
	danglingSymlink bool
	permErr         error
}

func inspectCandidatePath(p string) pathInspect {
	st, err := os.Stat(p)
	if err == nil {
		return pathInspect{exists: !st.IsDir() && st.Size() > 0}
	}
	if errors.Is(err, os.ErrPermission) {
		return pathInspect{exists: true, permErr: err}
	}
	if os.IsNotExist(err) {
		if lst, lerr := os.Lstat(p); lerr == nil && lst.Mode()&os.ModeSymlink != 0 {
			return pathInspect{exists: true, danglingSymlink: true}
		}
	}
	return pathInspect{}
}

func formatPermIssue(p string, err error) string {
	modeHint := ""
	if st, serr := os.Stat(p); serr == nil {
		modeHint = fmt.Sprintf(" (mode=%04o)", st.Mode().Perm())
	}
	return fmt.Sprintf("permission denied reading %s%s as uid=%d gid=%d: %v — remove `user: 10001:10001` so sn can load /certs before dropping privileges, or grant read access to uid 10001", p, modeHint, os.Geteuid(), os.Getegid(), err)
}

func enrichPermissionHint(err error, certPath, keyPath string) error {
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	return fmt.Errorf("%w (uid=%d gid=%d; host/Baota private keys like %s are often root:root 0600 — avoid forcing --user 10001 so sn can load certs before dropping privileges, or grant read access to uid 10001; cert=%s)", err, os.Geteuid(), os.Getegid(), keyPath, certPath)
}

func loadProviderFromFiles(certPath, keyPath, source string) (*TLSCertProvider, error) {
	cert, subject, dnsNames, notAfter, err := loadAndParseKeyPair(certPath, keyPath)
	if err != nil {
		return nil, err
	}
	var certMod, keyMod time.Time
	if st, err := os.Stat(certPath); err == nil {
		certMod = st.ModTime()
	}
	if st, err := os.Stat(keyPath); err == nil {
		keyMod = st.ModTime()
	}
	return &TLSCertProvider{
		CertFile:    certPath,
		KeyFile:     keyPath,
		Source:      source,
		Subject:     subject,
		DNSNames:    dnsNames,
		NotAfter:    notAfter,
		cert:        cert,
		certModTime: certMod,
		keyModTime:  keyMod,
		lastCheck:   time.Now(),
	}, nil
}

func loadAndParseKeyPair(certPath, keyPath string) (*tls.Certificate, string, []string, time.Time, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, "", nil, time.Time{}, fmt.Errorf("read cert %s: %w", certPath, err)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, "", nil, time.Time{}, fmt.Errorf("read key %s: %w", keyPath, err)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, "", nil, time.Time{}, fmt.Errorf("parse keypair (%s, %s): %w", certPath, keyPath, err)
	}

	subject := ""
	var dnsNames []string
	var notAfter time.Time
	if len(pair.Certificate) > 0 {
		if leaf, err := x509.ParseCertificate(pair.Certificate[0]); err == nil {
			pair.Leaf = leaf
			subject = leaf.Subject.CommonName
			dnsNames = leaf.DNSNames
			notAfter = leaf.NotAfter
		}
	}
	return &pair, subject, dnsNames, notAfter, nil
}

func usableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func ensureSelfSignedCert(dataDir string) (string, string, error) {
	dir := filepath.Join(dataDir, "certs")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", "", fmt.Errorf("create certificate directory %s: %w", dir, err)
	}

	certPath := filepath.Join(dir, "selfsigned.crt")
	keyPath := filepath.Join(dir, "selfsigned.key")
	if usableFile(certPath) && usableFile(keyPath) {
		return certPath, keyPath, nil
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", fmt.Errorf("generate RSA private key: %w", err)
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return "", "", fmt.Errorf("generate certificate serial: %w", err)
	}

	commonName := os.Getenv("SN_TLS_CN")
	if commonName == "" {
		commonName = "sn.local"
	}
	dnsNames := []string{"localhost", "sn.local"}
	if commonName != "localhost" && commonName != "sn.local" {
		dnsNames = append(dnsNames, commonName)
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   commonName,
			Organization: []string{"SN Anti-Counterfeit"},
		},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(825 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", "", fmt.Errorf("create self-signed certificate: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	// 先写私钥再写证书：证书一旦存在，私钥必然已可读取。
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return "", "", fmt.Errorf("write private key %s: %w", keyPath, err)
	}
	if err := os.Chmod(keyPath, 0o600); err != nil {
		return "", "", fmt.Errorf("chmod private key %s: %w", keyPath, err)
	}
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return "", "", fmt.Errorf("write certificate %s: %w", certPath, err)
	}
	return certPath, keyPath, nil
}
