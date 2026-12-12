// A UDP echo on the Mac, for the VPN experiment (N6).
package main

import (
	"log"
	"net"
)

func main() {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:18090")
	if err != nil {
		log.Fatal(err)
	}
	b := make([]byte, 2048)
	for {
		n, from, err := pc.ReadFrom(b)
		if err != nil {
			log.Fatal(err)
		}
		pc.WriteTo(append([]byte("from "+from.String()+" "), b[:n]...), from)
	}
}
