// netlab: side-by-side probes run inside an Android app's sandbox.
package main

/*
#include <ifaddrs.h>
#include <net/if.h>
#include <arpa/inet.h>
#include <netinet/in.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
static int list_ifaddrs(char *buf, int cap) {
  struct ifaddrs *ifa, *p; if (getifaddrs(&ifa) != 0) return -errno; int n = 0;
  for (p = ifa; p; p = p->ifa_next) {
    if (!p->ifa_addr) continue; char host[64] = ""; int fam = p->ifa_addr->sa_family;
    if (fam == AF_INET) inet_ntop(AF_INET, &((struct sockaddr_in *)p->ifa_addr)->sin_addr, host, 64);
    else if (fam == AF_INET6) inet_ntop(AF_INET6, &((struct sockaddr_in6 *)p->ifa_addr)->sin6_addr, host, 64);
    else continue;
    n += snprintf(buf + n, cap - n, "%s %s %u\n", p->ifa_name, host, p->ifa_flags);
    if (n >= cap - 128) break;
  }
  freeifaddrs(ifa); return n;
}
*/
import "C"

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
	"unsafe"

	"github.com/quic-go/quic-go/http3"
	"github.com/wlynxg/anet"
)

type result struct {
	Method string   `json:"method"`
	OK     bool     `json:"ok"`
	Err    string   `json:"err,omitempty"`
	MedMs  float64  `json:"median_ms"`
	Data   []string `json:"data,omitempty"`
}

func timed(method string, runs int, f func() ([]string, error)) result {
	var ds []float64
	var data []string
	var err error
	for i := 0; i < runs; i++ {
		t := time.Now()
		data, err = f()
		ds = append(ds, float64(time.Since(t).Microseconds())/1000)
		if err != nil {
			break
		}
	}
	sort.Float64s(ds)
	r := result{Method: method, OK: err == nil, MedMs: ds[len(ds)/2], Data: data}
	if err != nil {
		r.Err = err.Error()
	}
	return r
}

func ifaces() []result {
	var out []result
	out = append(out, timed("go net.Interfaces + Addrs", 20, func() ([]string, error) {
		ifs, err := net.Interfaces()
		if err != nil {
			return nil, err
		}
		var s []string
		for _, i := range ifs {
			as, err := i.Addrs()
			if err != nil {
				return s, fmt.Errorf("%s.Addrs: %w", i.Name, err)
			}
			s = append(s, fmt.Sprintf("%s flags=%s mtu=%d %v", i.Name, i.Flags, i.MTU, as))
		}
		return s, nil
	}))
	out = append(out, timed("go net.InterfaceAddrs", 20, func() ([]string, error) {
		as, err := net.InterfaceAddrs()
		var s []string
		for _, a := range as {
			s = append(s, a.String())
		}
		return s, err
	}))
	out = append(out, timed("anet.Interfaces + anet.InterfaceAddrsByInterface", 20, func() ([]string, error) {
		ifs, err := anet.Interfaces()
		if err != nil {
			return nil, err
		}
		var s []string
		for _, i := range ifs {
			as, err := anet.InterfaceAddrsByInterface(&i)
			if err != nil {
				return s, fmt.Errorf("%s: %w", i.Name, err)
			}
			s = append(s, fmt.Sprintf("%s flags=%s mtu=%d %v", i.Name, i.Flags, i.MTU, as))
		}
		return s, nil
	}))
	out = append(out, timed("cgo getifaddrs", 20, func() ([]string, error) {
		buf := (*C.char)(C.malloc(16384))
		defer C.free(unsafe.Pointer(buf))
		n := C.list_ifaddrs(buf, 16384)
		if n < 0 {
			return nil, fmt.Errorf("getifaddrs errno %d", -n)
		}
		return strings.Split(strings.TrimSpace(C.GoStringN(buf, n)), "\n"), nil
	}))
	out = append(out, timed("udp connect trick (default route source address)", 20, func() ([]string, error) {
		var s []string
		var first error
		for _, t := range []string{"udp4|8.8.8.8:53", "udp6|[2001:4860:4860::8888]:53"} {
			p := strings.SplitN(t, "|", 2)
			c, err := net.Dial(p[0], p[1])
			if err != nil {
				s = append(s, p[0]+": "+err.Error())
				if first == nil && p[0] == "udp4" {
					first = err
				}
				continue
			}
			s = append(s, p[0]+": "+c.LocalAddr().String())
			c.Close()
		}
		return s, first
	}))
	return out
}

func dns(host string, servers []string) []result {
	var out []result
	look := func(r *net.Resolver) func() ([]string, error) {
		return func() ([]string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return r.LookupHost(ctx, host)
		}
	}
	out = append(out, timed("go default resolver (cgo getaddrinfo)", 5, look(net.DefaultResolver)))
	out = append(out, timed("go pure resolver (PreferGo, system config)", 2, look(&net.Resolver{PreferGo: true})))
	if len(servers) > 0 {
		out = append(out, timed("go pure resolver + DNS servers injected from LinkProperties", 5, look(&net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, net.JoinHostPort(servers[0], "53"))
		}})))
	}
	return out
}

func dial(host string) []result {
	var out []result
	out = append(out, timed("tcp+tls 1.3 dial "+host+":443", 3, func() ([]string, error) {
		d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 6 * time.Second}, Config: &tls.Config{MinVersion: tls.VersionTLS13}}
		c, err := d.Dial("tcp", host+":443")
		if err != nil {
			return nil, err
		}
		defer c.Close()
		st := c.(*tls.Conn).ConnectionState()
		return []string{fmt.Sprintf("local=%s remote=%s tls=%x", c.LocalAddr(), c.RemoteAddr(), st.Version)}, nil
	}))
	return out
}

func quicGet(url string) []result {
	return []result{timed("quic-go http3 GET "+url, 2, func() ([]string, error) {
		tr := &http3.Transport{}
		defer tr.Close()
		cl := &http.Client{Transport: tr, Timeout: 10 * time.Second}
		resp, err := cl.Get(url)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return []string{fmt.Sprintf("proto=%s status=%d bytes=%d", resp.Proto, resp.StatusCode, len(b))}, nil
	})}
}

//export netlabRun
func netlabRun(arg *C.char) *C.char {
	var a struct {
		Probe   string   `json:"probe"`
		Host    string   `json:"host"`
		URL     string   `json:"url"`
		Servers []string `json:"servers"`
		Handle  uint64   `json:"handle"`
	}
	_ = json.Unmarshal([]byte(C.GoString(arg)), &a)
	var r []result
	switch a.Probe {
	case "ifaces":
		r = ifaces()
	case "dns":
		r = dns(a.Host, a.Servers)
	case "dial":
		r = dial(a.Host)
	case "quic":
		r = quicGet(a.URL)
	case "vpn":
		r = vpnProbe(a.Host, a.Handle)
	case "relay_start":
		relayStart(a.URL)
	case "freeze_start":
		freezeStart(a.URL)
	case "app_pause":
		appPaused()
	case "app_resume":
		appResumed()
	case "quic_start":
		quicStart(a.Host)
	case "net_changed":
		netChanged(a.Handle)
		quicNetChanged(a.Handle)
	}
	b, _ := json.Marshal(r)
	return C.CString(string(b))
}

func main() {}
