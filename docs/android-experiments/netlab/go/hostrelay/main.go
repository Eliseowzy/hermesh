// hostrelay: the relay end of the recovery experiment, run on the Mac. It is the
// fake relay of pkg/transport's tests: it admits anyone and serves the control stream.
package main

import (
	"bufio"
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1/relayv1connect"
	"github.com/hermeshai/hermesh/pkg/transport"
)

type grants struct {
	relayv1connect.UnimplementedClientControlServiceHandler
}

func (grants) GetLatestGrant(context.Context, *relayv1.GetLatestGrantRequest) (*relayv1.GetLatestGrantResponse, error) {
	return &relayv1.GetLatestGrantResponse{}, nil
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c bufConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func main() {
	addr := "127.0.0.1:18080"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	// Plain TCP peers for the raw connections: one that never sends, one that sends a byte every 5 seconds.
	for port, chatty := range map[string]bool{"127.0.0.1:18081": false, "127.0.0.1:18082": true} {
		ln, err := net.Listen("tcp", port)
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					if chatty {
						go func() {
							for {
								time.Sleep(5 * time.Second)
								if _, err := c.Write([]byte{1}); err != nil {
									return
								}
							}
						}()
					}
					buf := make([]byte, 16)
					for {
						if _, err := c.Read(buf); err != nil {
							return
						}
					}
				}()
			}
		}()
	}
	log.Fatal(http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"hermesh.v1"}})
		if err != nil {
			return
		}
		conn := transport.NetConnFromWS(ws)
		defer conn.Close()
		transport.WriteFrame(conn, &relayv1.Challenge{Nonce: make([]byte, 32), RelayId: "r"})
		br := bufio.NewReader(conn)
		var hello relayv1.Hello
		if err := transport.ReadFrame(br, &hello); err != nil {
			return
		}
		transport.WriteFrame(conn, &relayv1.HelloResult{Ok: true})
		sess, err := yamux.Server(bufConn{conn, br}, transport.YamuxConfig())
		if err != nil {
			return
		}
		log.Printf("admitted %s", r.RemoteAddr)
		for {
			st, err := sess.AcceptStream()
			if err != nil {
				log.Printf("closed %s: %v", r.RemoteAddr, err)
				return
			}
			go func() {
				var h relayv1.StreamHeader
				transport.ReadFrame(st, &h)
				mux := http.NewServeMux()
				mux.Handle(relayv1connect.NewClientControlServiceHandler(grants{}))
				transport.ServeH2(context.Background(), st, mux)
			}()
		}
	})))
}
