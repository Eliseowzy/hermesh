package machine

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
)

// Updater manages Hermesh self-updates on this machine (either in-place binary
// replacement by hermeshd or app-bundle replacement coordinated with the
// desktop app).
type Updater interface {
	Bind(busy func() int, interrupt func(context.Context), onChange func(), onFailed func(errMsg string))
	Status() *machinev1.MachineUpdateStatus
	CheckNow(ctx context.Context)
	Trigger(ctx context.Context, whenIdle bool) error
	ReportLocal(availableVersion, requestID, phase, errMsg string)
	ClaimNotice(currentVersion string) (to string, ok bool)
}

func (n *Machine) providerBusy() int {
	m := &n.maintenance
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, j := range m.state.Jobs {
		if providerActive(j.Phase) {
			count++
		}
	}
	return count
}

func (n *Machine) machineUpdateNotice(kind, text string) {
	nt := &sessionv1.Notice{
		Kind:      kind,
		At:        timestamppb.Now(),
		MachineId: n.MachineID(),
		Text:      cleanNoticeText(text, 240),
	}
	n.notify(nt, "machine-update:"+n.MachineID(), func() {
		nt.Machine = n.Name()
	})
}

func (n *Machine) flushPendingUpdateNotice() {
	if n.cfg.Updater == nil {
		return
	}
	if to, ok := n.cfg.Updater.ClaimNotice(Version); ok {
		n.machineUpdateNotice("machine_updated", to)
	}
}
