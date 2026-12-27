//go:build harmonyos

package mobile

import (
	"crypto/rand"
	"net"
)

func listenLocal() (net.Listener, error) {
	return net.Listen("unix", "@hermesh-screen-"+rand.Text())
}
