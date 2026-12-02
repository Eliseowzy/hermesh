package owner

import (
	"encoding/json"
	"strings"

	localv1 "github.com/hermeshai/hermesh/gen/go/hermesh/local/v1"
	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
)

const kMachineDevices = "machine_devices"

type machineDeviceInfo struct {
	Kind  string `json:"kind,omitempty"`
	Model string `json:"model,omitempty"`
}

// withDevice gives each machine its hardware/environment kind and model:
// from its live status while it answers, else as last seen on this device,
// so offline machines keep their device icon.
func (o *Owner) withDevice(machines []*localv1.Machine) {
	o.deviceMu.Lock()
	defer o.deviceMu.Unlock()

	if o.deviceSeen == nil {
		o.deviceSeen = map[string]machineDeviceInfo{}
		if o.st != nil {
			if b, err := o.st.get(kMachineDevices); err == nil && len(b) > 0 {
				_ = json.Unmarshal(b, &o.deviceSeen)
			}
		}
	}

	changed := false
	for _, m := range machines {
		if m.Status != nil {
			if info, ok := deviceFromStatus(m.Status); ok {
				if prev := o.deviceSeen[m.MachineId]; prev != info {
					o.deviceSeen[m.MachineId] = info
					changed = true
				}
			}
		}
		if info, ok := o.deviceSeen[m.MachineId]; ok {
			m.DeviceKind = info.Kind
			m.DeviceModel = info.Model
		}
	}

	if changed && o.st != nil {
		if b, err := json.Marshal(o.deviceSeen); err == nil {
			if err := o.st.set(kMachineDevices, b); err != nil {
				o.log.Warn("device info not kept", "err", err)
			}
		}
	}
}

func deviceFromStatus(st *machinev1.MachineStatus) (machineDeviceInfo, bool) {
	kind := strings.TrimSpace(st.DeviceKind)
	model := strings.TrimSpace(st.DeviceModel)
	if kind == "" {
		// Older hermeshd without device_kind: infer non-Mac platforms safely.
		// Darwin stays empty so clients fall back cleanly without guessing MacBook vs Mac mini.
		p := strings.ToLower(st.Platform)
		switch {
		case strings.HasPrefix(p, "windows"):
			kind = "windows"
		case strings.HasPrefix(p, "linux"):
			kind = "linux"
		}
	}
	if kind == "" && model == "" {
		return machineDeviceInfo{}, false
	}
	return machineDeviceInfo{Kind: kind, Model: model}, true
}
