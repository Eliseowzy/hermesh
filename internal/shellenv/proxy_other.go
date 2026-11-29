//go:build !darwin

package shellenv

func systemProxyVars() []string { return nil }
