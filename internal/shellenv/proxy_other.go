//go:build !darwin && !windows

package shellenv

func systemProxyVars() []string { return nil }
