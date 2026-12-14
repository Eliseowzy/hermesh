package vcs

import (
	"io"
	"os"
)

// CloneFile makes dst a copy of the regular file src that is its own: a clone where the file
// system shares blocks until one side is written (APFS, Btrfs, XFS), else a full copy. Never
// a link: a write to dst must not reach src (docs/project-groups.md §6.2). dst must not exist.
func CloneFile(src, dst string) error {
	if cloneFile(src, dst) == nil {
		return nil
	}
	_ = os.Remove(dst)
	return copyFile(src, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
