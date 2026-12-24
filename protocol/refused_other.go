// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-fabric-server Authors.

//go:build !windows

package protocol

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// connRefused reports whether a dial was refused: nothing listens there.
func connRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

// privateDir checks the directory of the default socket: a directory
// itself (no symlink), owned by the daemon's user, which others may not
// write, nor a group other than the daemon's own — the socket's group
// (mode 0660, [Listen.Open]) may connect to the API anyway; that it can
// also replace the socket in a group-writable directory is documented
// (docs/operations.md, --listen), not refused.
func privateDir(dir string) error {
	fi, err := os.Lstat(dir) //nolint:gosec // G703: $XDG_RUNTIME_DIR, the operator's own variable
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return errors.New("not a directory (a symlink is not followed)")
	}
	perm := fi.Mode().Perm()
	if perm&0o002 != 0 {
		return fmt.Errorf("every local user may write it (mode %v)", fi.Mode())
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if int(st.Uid) != os.Getuid() {
		return fmt.Errorf("it belongs to user %d, not to the daemon's user %d", st.Uid, os.Getuid())
	}
	if perm&0o020 != 0 && int(st.Gid) != os.Getgid() {
		return fmt.Errorf("group %d, not the daemon's, may write it (mode %v)", st.Gid, fi.Mode())
	}
	return nil
}
