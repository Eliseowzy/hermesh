//go:build !darwin && !ios

package screen

import (
	"errors"
	"net"
)

func bindUDPInterface(*net.UDPConn, *net.UDPAddr) error { return nil }

// Only an iPhone has a second route (routes.go).
func bindToInterface(*net.UDPConn, int, bool) error { return errors.ErrUnsupported }
