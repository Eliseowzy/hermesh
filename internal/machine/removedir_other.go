//go:build !windows

package machine

import "os"

// removeWorktreeDir removes a worktree directory.
func removeWorktreeDir(path string) error { return os.RemoveAll(path) }
