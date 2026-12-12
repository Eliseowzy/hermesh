package main

/*
#include <android/multinetwork.h>
static int bindfd2(unsigned long long h, int fd) { return android_setsocknetwork((net_handle_t)h, fd); }
*/
import "C"

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"
)

// N6: with a VPN that takes every route, does a socket reach a host on the LAN, unbound and bound to the Wi-Fi network?
func vpnProbe(host string, handle uint64) []result {
	control := func(_, _ string, rc syscall.RawConn) error {
		var r C.int
		rc.Control(func(fd uintptr) { r = C.bindfd2(C.ulonglong(handle), C.int(fd)) })
		if r != 0 {
			return fmt.Errorf("android_setsocknetwork failed: %d", int(r))
		}
		return nil
	}
	tcp := func(bound bool) func() ([]string, error) {
		return func() ([]string, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			if bound {
				d.Control = control
			}
			c, err := d.Dial("tcp4", net.JoinHostPort(host, "18080"))
			if err != nil {
				return nil, err
			}
			defer c.Close()
			return []string{"local " + c.LocalAddr().String()}, nil
		}
	}
	udp := func(bound bool) func() ([]string, error) {
		return func() ([]string, error) {
			lc := net.ListenConfig{}
			if bound {
				lc.Control = control
			}
			pc, err := lc.ListenPacket(context.Background(), "udp4", ":0")
			if err != nil {
				return nil, err
			}
			defer pc.Close()
			to, _ := net.ResolveUDPAddr("udp4", net.JoinHostPort(host, "18090"))
			if _, err := pc.WriteTo([]byte("ping"), to); err != nil {
				return nil, err
			}
			pc.SetReadDeadline(time.Now().Add(2 * time.Second))
			b := make([]byte, 64)
			n, _, err := pc.ReadFrom(b)
			if err != nil {
				return nil, err
			}
			return []string{"echo " + string(b[:n])}, nil
		}
	}
	return []result{
		timed("tcp, not bound", 3, tcp(false)),
		timed("tcp, bound to the Wi-Fi network (android_setsocknetwork)", 3, tcp(true)),
		timed("udp, not bound", 3, udp(false)),
		timed("udp, bound to the Wi-Fi network (android_setsocknetwork)", 3, udp(true)),
	}
}
