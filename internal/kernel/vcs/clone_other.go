//go:build !darwin && !linux

package vcs

import "errors"

func cloneFile(string, string) error { return errors.ErrUnsupported }
