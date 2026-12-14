//go:build !linux

package config

// EnsureDirOwnership is a no-op on non-Linux targets.
func EnsureDirOwnership(dir string, uid, gid int) error {
	return nil
}

// DropPrivileges is a no-op on non-Linux targets.
func DropPrivileges(uid, gid int) (bool, error) {
	return false, nil
}
