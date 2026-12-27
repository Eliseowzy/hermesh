//go:build !android && !harmonyos

package mobile

import "net"

func listenLocal() (net.Listener, error) {
	return net.Listen("tcp", "127.0.0.1:0")
}
