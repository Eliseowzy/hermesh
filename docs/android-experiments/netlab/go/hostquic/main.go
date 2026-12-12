// hostquic: the QUIC end of the migration experiment, run on the Mac. It echoes what
// each stream sends and says when a connection's peer address changes.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log"
	"math/big"
	"os"
	"time"

	"github.com/quic-go/quic-go"
)

func main() {
	addr := "127.0.0.1:18443"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "netlab"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(240 * time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	conf := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"netlab"}}
	// The kernel's own settings (pkg/transport quicConfig).
	ln, err := quic.ListenAddr(addr, conf, &quic.Config{HandshakeIdleTimeout: 5 * time.Second, MaxIdleTimeout: 15 * time.Second, KeepAlivePeriod: 5 * time.Second, MaxIncomingStreams: 4096})
	if err != nil {
		log.Fatal(err)
	}
	for {
		c, err := ln.Accept(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			peer := c.RemoteAddr().String()
			log.Printf("accepted %s", peer)
			for {
				st, err := c.AcceptStream(context.Background())
				if err != nil {
					log.Printf("closed %s: %v", peer, err)
					return
				}
				go func() {
					buf := make([]byte, 8)
					for {
						if _, err := io.ReadFull(st, buf); err != nil {
							return
						}
						if now := c.RemoteAddr().String(); now != peer {
							log.Printf("peer moved %s -> %s", peer, now)
							peer = now
						}
						st.Write(buf)
					}
				}()
			}
		}()
	}
}
