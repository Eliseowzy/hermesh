package owner

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// What the owner saw of a session on a machine that is off is kept, the
// latest only, and is no change waiting to be sent: the outbox does not
// list it, and nothing calls the machine again and again for it.
func TestSeenWaitsForTheMachine(t *testing.T) {
	ctx := context.Background()
	d, err := Open(Config{DataDir: filepath.Join(t.TempDir(), "owner"), NoLocalMachine: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	o := d.owner()
	svc := &ownerSessionService{d: d}
	o.cacheSession(&sessionv1.Session{SessionId: "s_far", MachineId: "m_off", Progress: &sessionv1.SessionProgress{TurnCount: 3}}, nil)

	for _, turns := range []uint32{2, 3} {
		if _, err := svc.MarkSessionsSeen(ctx, &sessionv1.MarkSessionsSeenRequest{Sessions: []*sessionv1.SeenSession{{SessionId: "s_far", Turns: turns}}}); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	var payload []byte
	if err := o.st.db.QueryRow(`SELECT COUNT(*), MAX(req_payload) FROM sessions_outbox WHERE machine_id = 'm_off'`).Scan(&rows, &payload); err != nil {
		t.Fatal(err)
	}
	kept := &sessionv1.MarkSessionsSeenRequest{}
	if err := proto.Unmarshal(payload, kept); err != nil || rows != 1 || len(kept.Sessions) != 1 || kept.Sessions[0].Turns != 3 {
		t.Fatalf("kept %d rows, %v (%v); want the latest alone", rows, kept, err)
	}
	if list, err := svc.ListOutbox(ctx, &sessionv1.ListOutboxRequest{}); err != nil || len(list.Entries) != 0 {
		t.Fatalf("the outbox lists it: %v (%v)", list, err)
	}

	time.Sleep(time.Second) // the calls the two marks woke are over
	before := mOutboxPolls.Value()
	time.Sleep(4 * time.Second)
	if n := mOutboxPolls.Value() - before; n != 0 {
		t.Fatalf("looked at the outbox %d times in 4 s with only this in it", n)
	}
}
