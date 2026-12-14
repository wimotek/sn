//go:build linux

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// EnsureDirOwnership recursively chowns regular files and directories under dir
// to uid:gid when the process is running as root. Symlinks are skipped so host
// paths outside dir can never be targeted.
func EnsureDirOwnership(dir string, uid, gid int) error {
	if os.Geteuid() != 0 || uid <= 0 {
		return nil
	}
	if gid <= 0 {
		gid = uid
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			if int(st.Uid) == uid && int(st.Gid) == gid {
				return nil
			}
		}
		return os.Chown(p, uid, gid)
	})
}

// DropPrivileges drops root privileges across all OS threads (Go >= 1.16 uses
// AllThreadsSyscall on Linux) to uid:gid. Returns (false, nil) if the process
// is already running unprivileged or uid <= 0.
func DropPrivileges(uid, gid int) (bool, error) {
	if os.Geteuid() != 0 || uid <= 0 {
		return false, nil
	}
	if gid <= 0 {
		gid = uid
	}
	// Clear supplementary groups first while still holding CAP_SETGID.
	// Rootless containers / user namespaces may forbid setgroups (EPERM/EINVAL);
	// tolerate that and proceed to setgid/setuid.
	if err := syscall.Setgroups([]int{gid}); err != nil {
		if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EINVAL) {
			return false, fmt.Errorf("setgroups(%d): %w", gid, err)
		}
	}
	if err := syscall.Setgid(gid); err != nil {
		return false, fmt.Errorf("setgid(%d): %w", gid, err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return false, fmt.Errorf("setuid(%d): %w", uid, err)
	}
	if os.Geteuid() != uid || os.Getegid() != gid {
		return false, fmt.Errorf("privilege drop verification failed: got uid=%d gid=%d, want %d:%d", os.Geteuid(), os.Getegid(), uid, gid)
	}
	return true, nil
}
