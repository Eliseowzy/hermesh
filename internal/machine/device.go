package machine

import (
	"strings"
	"sync"
)

// Standard hardware/environment kinds reported in MachineStatus.device_kind.
const (
	DeviceKindMacBook   = "macbook"
	DeviceKindMacMini   = "mac_mini"
	DeviceKindMacStudio = "mac_studio"
	DeviceKindIMac      = "imac"
	DeviceKindMacPro    = "mac_pro"
	DeviceKindWindows   = "windows"
	DeviceKindLinux     = "linux"
)

var (
	hostDeviceOnce  sync.Once
	hostDeviceKind  string
	hostDeviceModel string
)

// hostDevice returns the cached (device_kind, device_model) of this machine.
func hostDevice() (string, string) {
	hostDeviceOnce.Do(func() {
		hostDeviceKind, hostDeviceModel = detectHostDevice()
	})
	return hostDeviceKind, hostDeviceModel
}

// classifyDevice maps OS and optional macOS product-name / hw.model strings
// into a standard device_kind and clean human-readable device_model.
func classifyDevice(goos, productName, hwModel string) (string, string) {
	switch goos {
	case "windows":
		return DeviceKindWindows, "Windows"
	case "linux":
		return DeviceKindLinux, cleanLinuxModel(productName)
	case "darwin":
		model := cleanProductName(productName)
		if kind := classifyMacString(model); kind != "" {
			return kind, model
		}
		if kind := classifyMacString(hwModel); kind != "" {
			if model == "" {
				model = friendlyMacModel(kind)
			}
			return kind, model
		}
		if model == "" {
			model = strings.TrimSpace(hwModel)
		}
		return "", model
	default:
		return "", ""
	}
}

func classifyMacString(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return ""
	}
	switch {
	case strings.Contains(low, "macbook"):
		return DeviceKindMacBook
	case strings.Contains(low, "mac mini") || strings.HasPrefix(low, "macmini"):
		return DeviceKindMacMini
	case strings.Contains(low, "mac studio") || strings.HasPrefix(low, "macstudio"):
		return DeviceKindMacStudio
	case strings.Contains(low, "imac"):
		return DeviceKindIMac
	case strings.Contains(low, "mac pro") || strings.HasPrefix(low, "macpro"):
		return DeviceKindMacPro
	default:
		return ""
	}
}

// cleanProductName turns `"MacBook Air (13-inch, M4, 2025)"` into `"MacBook Air"`.
func cleanProductName(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.Index(s, " ("); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func friendlyMacModel(kind string) string {
	switch kind {
	case DeviceKindMacBook:
		return "MacBook"
	case DeviceKindMacMini:
		return "Mac mini"
	case DeviceKindMacStudio:
		return "Mac Studio"
	case DeviceKindIMac:
		return "iMac"
	case DeviceKindMacPro:
		return "Mac Pro"
	default:
		return "Mac"
	}
}

// parseIORegProductName extracts the value of `"product-name" = <"...">` from ioreg output.
func parseIORegProductName(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `"product-name"`) {
			continue
		}
		_, rhs, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		rhs = strings.TrimSpace(rhs)
		rhs = strings.TrimPrefix(rhs, "<")
		rhs = strings.TrimSuffix(rhs, ">")
		rhs = strings.Trim(rhs, `"`)
		rhs = strings.TrimRight(rhs, "\x00")
		if rhs != "" {
			return strings.TrimSpace(rhs)
		}
	}
	return ""
}

// parseOSRelease extracts a human-readable distro name from /etc/os-release content.
func parseOSRelease(out string) string {
	var id, name, pretty string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "ID":
			id = v
		case "NAME":
			name = v
		case "PRETTY_NAME":
			pretty = v
		}
	}
	for _, candidate := range []string{id, name, pretty} {
		if canon := canonicalLinuxDistro(candidate); canon != "" {
			return canon
		}
	}
	if name != "" {
		return name
	}
	if pretty != "" {
		return pretty
	}
	return ""
}

func cleanLinuxModel(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Linux"
	}
	if canon := canonicalLinuxDistro(s); canon != "" {
		return canon
	}
	return s
}

func canonicalLinuxDistro(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	switch {
	case strings.Contains(low, "ubuntu"):
		return "Ubuntu"
	case strings.Contains(low, "debian"):
		return "Debian"
	case low == "arch" || strings.Contains(low, "arch linux") || strings.HasPrefix(low, "archlinux"):
		return "Arch Linux"
	case strings.Contains(low, "nixos") || low == "nix":
		return "NixOS"
	case strings.Contains(low, "fedora"):
		return "Fedora"
	case strings.Contains(low, "alpine"):
		return "Alpine Linux"
	default:
		return ""
	}
}
