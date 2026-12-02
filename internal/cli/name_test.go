package cli

import (
	"testing"

	"github.com/hermeshai/hermesh/internal/peer"
)

// TestCheckName: an agent uses a machine picked by name only if the
// machine presents that name on the end-to-end connection, so a relay that
// swaps the names of an owner's machines cannot misdirect work.
func TestCheckName(t *testing.T) {
	listed := machineRef{ID: "m_a", Name: "prod"}
	if err := checkName(listed, &peer.Machine{MachineID: "m_a", Name: "prod"}); err != nil {
		t.Fatalf("same name: %v", err)
	}
	if err := checkName(listed, &peer.Machine{MachineID: "m_a", Name: "staging"}); err == nil {
		t.Fatal("a machine calling itself staging was used as prod")
	}
	// Listed without a name (by id): nothing to hold it to.
	if err := checkName(machineRef{ID: "m_a", Name: "m_a"}, &peer.Machine{MachineID: "m_a", Name: "staging"}); err != nil {
		t.Fatalf("by id: %v", err)
	}
}

func TestFindMachine(t *testing.T) {
	ms := []machineRef{
		{ID: "m_1", Name: "MacBook Pro"},
		{ID: "m_2", Name: "工作室 Mac"},
	}
	for _, q := range []string{"MacBook Pro", "macbook pro", "MACBOOK PRO", "m_1"} {
		m, ok := findMachine(ms, q)
		if !ok || m.ID != "m_1" {
			t.Errorf("findMachine(%q) = %+v, %v; want m_1", q, m, ok)
		}
	}
	for _, q := range []string{"工作室 Mac", "工作室 mac", "m_2"} {
		m, ok := findMachine(ms, q)
		if !ok || m.ID != "m_2" {
			t.Errorf("findMachine(%q) = %+v, %v; want m_2", q, m, ok)
		}
	}
	if _, ok := findMachine(ms, "nope"); ok {
		t.Error("findMachine(\"nope\") succeeded, want false")
	}
}
