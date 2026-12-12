// hostdial: times the kernel's relay dial from the Mac itself, to tell the relay's share of a dial time from the emulator's.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	identityv1 "github.com/hermeshai/hermesh/gen/go/hermesh/identity/v1"
	relayv1 "github.com/hermeshai/hermesh/gen/go/hermesh/relay/v1"
	"github.com/hermeshai/hermesh/pkg/identity"
	"github.com/hermeshai/hermesh/pkg/transport"
)

func main() {
	key, _ := identity.GenerateKey()
	for i := 0; i < 5; i++ {
		d := &transport.Dialer{RelayURL: os.Args[1], Role: relayv1.Role_ROLE_CLIENT, Key: key, Credentials: func() *identityv1.Credentials { return &identityv1.Credentials{} }}
		t := time.Now()
		c, err := d.Dial(context.Background())
		fmt.Println(time.Since(t).Milliseconds(), "ms", err)
		if c != nil {
			c.Close()
		}
		time.Sleep(300 * time.Millisecond)
	}
}
