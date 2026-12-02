package owner

import (
	"path/filepath"
	"testing"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
)

func TestWithDevicePersistsAcrossOfflineAndRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "owner.db")
	st, err := openStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.db.Close()

	o := &Owner{st: st}
	live := []*localv1.Machine{
		{
			MachineId: "m_mbp",
			Online:    true,
			Status:    &machinev1.MachineStatus{Platform: "darwin/arm64", DeviceKind: "macbook", DeviceModel: "MacBook Pro"},
		},
		{
			MachineId: "m_old_win",
			Online:    true,
			Status:    &machinev1.MachineStatus{Platform: "windows/amd64"},
		},
	}
	o.withDevice(live)
	if live[0].DeviceKind != "macbook" || live[0].DeviceModel != "MacBook Pro" {
		t.Fatalf("live[0] = (%q, %q)", live[0].DeviceKind, live[0].DeviceModel)
	}
	if live[1].DeviceKind != "windows" {
		t.Fatalf("live[1].DeviceKind = %q, want windows", live[1].DeviceKind)
	}

	// Simulate restart + machines going offline (Status == nil).
	o2 := &Owner{st: st}
	offline := []*localv1.Machine{
		{MachineId: "m_mbp", Online: false},
		{MachineId: "m_old_win", Online: false},
		{MachineId: "m_never_seen", Online: false},
	}
	o2.withDevice(offline)
	if offline[0].DeviceKind != "macbook" || offline[0].DeviceModel != "MacBook Pro" {
		t.Fatalf("offline[0] = (%q, %q)", offline[0].DeviceKind, offline[0].DeviceModel)
	}
	if offline[1].DeviceKind != "windows" {
		t.Fatalf("offline[1].DeviceKind = %q, want windows", offline[1].DeviceKind)
	}
	if offline[2].DeviceKind != "" || offline[2].DeviceModel != "" {
		t.Fatalf("offline[2] = (%q, %q), want empty", offline[2].DeviceKind, offline[2].DeviceModel)
	}
}
