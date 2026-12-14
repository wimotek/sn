package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// certCandidates 与旧版 docker/entrypoint.sh 保持一致：按优先级探测
// 挂载目录 (SN_CERTS_DIR, 默认 /certs) 里常见的证书/私钥命名组合。
var certCandidates = [][2]string{
	{"fullchain.pem", "privkey.pem"},
	{"fullchain.pem", "prikey.pem"},
	{"fullchain", "prikey"},
	{"tls.crt", "tls.key"},
	{"server.crt", "server.key"},
}

// EnsureTLS 返回可直接传给 http.ListenAndServeTLS 的证书与私钥路径。
//
// 优先级：
//  1. 挂载目录里的证书对（用户自备正式证书）；
//  2. ${SN_DATA_DIR}/certs 下已生成的自签证书（复用，避免每次启动重新签发）；
//  3. 用 Go 标准库现场生成自签证书并落盘。
//
// 该逻辑原先由容器 entrypoint.sh + openssl 完成；内聚到进程后可去掉
// shell/openssl 运行时依赖，并规避 Windows CRLF 脚本导致 exec 失败的问题。
func EnsureTLS(dataDir, certsDir string) (certFile, keyFile string, err error) {
	if cert, key, ok := findMountedCert(certsDir); ok {
		return cert, key, nil
	}
	return ensureSelfSignedCert(dataDir)
}

func usableFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func findMountedCert(certsDir string) (string, string, bool) {
	if certsDir == "" {
		return "", "", false
	}
	for _, pair := range certCandidates {
		cert := filepath.Join(certsDir, pair[0])
		key := filepath.Join(certsDir, pair[1])
		if usableFile(cert) && usableFile(key) {
			return cert, key, true
		}
	}
	return "", "", false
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
