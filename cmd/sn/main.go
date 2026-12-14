package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wimotek/sn/internal/api"
	"github.com/wimotek/sn/internal/config"
	"github.com/wimotek/sn/web"
)

var BuildCommit = "dev"

func main() {
	dataDir := envOr("SN_DATA_DIR", "/data")
	certsDir := envOr("SN_CERTS_DIR", "/certs")
	httpAddr := envOr("SN_HTTP_ADDR", ":8080")
	httpsAddr := envOr("SN_HTTPS_ADDR", ":8443")

	// 1. 先在降权前读取显式指定或宿主机挂载的 TLS 证书（例如宝塔面板默认
	//    root:root 0600 的 /www/server/panel/vhost/cert/<domain>/privkey.pem），
	//    加载到内存后再降权运行，既无需放宽宿主机私钥权限，也保留非 root 运行时隔离。
	certFile := os.Getenv("SN_TLS_CERT")
	keyFile := os.Getenv("SN_TLS_KEY")
	tlsProvider, tlsMountErr := config.LoadMountedTLS(certFile, keyFile, certsDir)
	if tlsMountErr != nil {
		log.Printf("[sn] WARNING: mounted TLS certificate could not be loaded: %v", tlsMountErr)
	}

	// 2. 准备数据目录；若以 root 启动则修正 /data 属主并降权到非 root 用户（默认 10001:10001）。
	if err := os.MkdirAll(filepath.Join(dataDir, "backups"), 0o750); err != nil {
		log.Fatalf("[sn] failed to prepare data directory %s: %v", dataDir, err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "certs"), 0o750); err != nil {
		log.Fatalf("[sn] failed to prepare certs directory %s: %v", dataDir, err)
	}
	dropPrivilegesIfRoot(dataDir)

	// 3. 若未挂载有效证书，则以当前非 root 身份在 /data/certs 下复用或生成自签证书。
	if tlsProvider == nil {
		p, selfErr := config.EnsureSelfSignedTLS(dataDir)
		if selfErr != nil {
			log.Printf("[sn] TLS bootstrap unavailable, HTTPS disabled: %v", selfErr)
		} else {
			tlsProvider = p
		}
	}
	if tlsProvider != nil {
		log.Printf("[sn] TLS enabled (source=%s, cert=%s, subject=%s, expires=%s)",
			tlsProvider.Source, tlsProvider.CertFile, tlsProvider.Subject, tlsProvider.NotAfter.Format(time.RFC3339))
	}

	store := config.NewManager(dataDir)
	srv, err := api.NewServer(store, web.SPAHandler(), BuildCommit)
	if err != nil {
		log.Fatalf("[sn] server init failed: %v", err)
	}
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go srv.StartScheduler(ctx)

	httpServer := &http.Server{
		Addr:              httpAddr,
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	var httpsServer *http.Server
	if tlsProvider != nil {
		httpsServer = &http.Server{
			Addr:              httpsAddr,
			Handler:           srv.Router(),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       120 * time.Second,
			TLSConfig: &tls.Config{
				MinVersion:     tls.VersionTLS12,
				GetCertificate: tlsProvider.GetCertificate,
			},
		}
		go func() {
			log.Printf("[sn] HTTPS listening on %s (commit=%s)", httpsAddr, BuildCommit)
			if err := httpsServer.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("[sn] HTTPS listener stopped: %v", err)
			}
		}()
	}

	go func() {
		log.Printf("[sn] HTTP listening on %s (data=%s, initialized=%v)", httpAddr, dataDir, store.IsInitialized())
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[sn] HTTP server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("[sn] shutting down gracefully...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_ = httpServer.Shutdown(shutdownCtx)
	if httpsServer != nil {
		_ = httpsServer.Shutdown(shutdownCtx)
	}
}

func dropPrivilegesIfRoot(dataDir string) {
	if os.Geteuid() != 0 {
		return
	}
	if v := strings.TrimSpace(os.Getenv("SN_DROP_PRIVILEGES")); strings.EqualFold(v, "false") || v == "0" {
		log.Printf("[sn] SN_DROP_PRIVILEGES=%s; staying as root (uid=0)", v)
		return
	}
	uid := envInt("SN_RUN_UID", 10001)
	gid := envInt("SN_RUN_GID", 10001)
	if uid <= 0 {
		return
	}
	if err := config.EnsureDirOwnership(dataDir, uid, gid); err != nil {
		log.Printf("[sn] WARNING: failed to adjust ownership on %s to %d:%d: %v", dataDir, uid, gid, err)
	}
	dropped, err := config.DropPrivileges(uid, gid)
	if err != nil {
		log.Printf("[sn] WARNING: failed to drop privileges to %d:%d: %v (continuing as uid=%d)", uid, gid, err, os.Geteuid())
		return
	}
	if dropped {
		log.Printf("[sn] dropped privileges from root to uid=%d gid=%d", uid, gid)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
