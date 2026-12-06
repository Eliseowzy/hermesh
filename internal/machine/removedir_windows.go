package machine

import (
	"os"
	"time"
)

// removeWorktreeDir removes a worktree directory. Windows refuses to delete a
// directory another process holds open for a moment (a git command finishing
// in it, an antivirus scan), so it tries again for up to about 2.75 s.
func removeWorktreeDir(path string) error {
	err := os.RemoveAll(path)
	for i := 1; err != nil && i <= 10; i++ {
		time.Sleep(time.Duration(i) * 50 * time.Millisecond)
		err = os.RemoveAll(path)
	}
	return err
}
