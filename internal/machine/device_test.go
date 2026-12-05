package machine

import (
	"runtime"
	"testing"
)

func TestClassifyDevice(t *testing.T) {
	cases := []struct {
		name        string
		goos        string
		productName string
		hwModel     string
		wantKind    string
		wantModel   string
	}{
		{"apple silicon macbook air", "darwin", "MacBook Air (13-inch, M4, 2025)", "Mac16,12", DeviceKindMacBook, "MacBook Air"},
		{"apple silicon macbook pro", "darwin", "MacBook Pro (14-inch, M3 Pro, 2023)", "Mac15,6", DeviceKindMacBook, "MacBook Pro"},
		{"apple silicon mac mini", "darwin", "Mac mini (2024)", "Mac16,10", DeviceKindMacMini, "Mac mini"},
		{"apple silicon mac studio", "darwin", "Mac Studio (2023)", "Mac14,13", DeviceKindMacStudio, "Mac Studio"},
		{"apple silicon imac", "darwin", "iMac (24-inch, M3, 2023)", "Mac15,5", DeviceKindIMac, "iMac"},
		{"apple silicon mac pro", "darwin", "Mac Pro (2023)", "Mac14,8", DeviceKindMacPro, "Mac Pro"},
		{"intel macbook fallback", "darwin", "", "MacBookPro16,1", DeviceKindMacBook, "MacBook"},
		{"intel mac mini fallback", "darwin", "", "Macmini8,1", DeviceKindMacMini, "Mac mini"},
		{"intel imac fallback", "darwin", "", "iMac20,1", DeviceKindIMac, "iMac"},
		{"intel mac pro fallback", "darwin", "", "MacPro7,1", DeviceKindMacPro, "Mac Pro"},
		{"unknown darwin model", "darwin", "", "Mac99,1", "", "Mac99,1"},
		{"windows", "windows", "", "", DeviceKindWindows, "Windows"},
		{"linux", "linux", "", "", DeviceKindLinux, "Linux"},
		{"linux ubuntu", "linux", "Ubuntu", "", DeviceKindLinux, "Ubuntu"},
		{"linux debian", "linux", "Debian GNU/Linux", "", DeviceKindLinux, "Debian"},
		{"linux arch", "linux", "Arch Linux", "", DeviceKindLinux, "Arch Linux"},
		{"linux nixos", "linux", "NixOS", "", DeviceKindLinux, "NixOS"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, model := classifyDevice(tc.goos, tc.productName, tc.hwModel)
			if kind != tc.wantKind || model != tc.wantModel {
				t.Fatalf("classifyDevice(%q, %q, %q) = (%q, %q), want (%q, %q)",
					tc.goos, tc.productName, tc.hwModel, kind, model, tc.wantKind, tc.wantModel)
			}
		})
	}
}

func TestParseIORegProductName(t *testing.T) {
	sample := `+-o product  <class IOPlatformDevice, id 0x10000024c>
    {
      "product-name" = <"MacBook Air (13-inch, M4, 2025)">
      "product-description" = <"MacBook Air">
    }`
	if got := parseIORegProductName(sample); got != "MacBook Air (13-inch, M4, 2025)" {
		t.Fatalf("parseIORegProductName = %q", got)
	}
}

func TestParseOSRelease(t *testing.T) {
	ubuntu := "NAME=\"Ubuntu\"\nID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n"
	if got := parseOSRelease(ubuntu); got != "Ubuntu" {
		t.Fatalf("parseOSRelease(ubuntu) = %q, want Ubuntu", got)
	}
	arch := "NAME=\"Arch Linux\"\nPRETTY_NAME=\"Arch Linux\"\nID=arch\n"
	if got := parseOSRelease(arch); got != "Arch Linux" {
		t.Fatalf("parseOSRelease(arch) = %q, want Arch Linux", got)
	}
	nixos := "ID=nixos\nNAME=NixOS\n"
	if got := parseOSRelease(nixos); got != "NixOS" {
		t.Fatalf("parseOSRelease(nixos) = %q, want NixOS", got)
	}
}

func TestDetectHostDevice(t *testing.T) {
	kind, model := hostDevice()
	// A Mac it doesn't recognize (as the virtual Macs of GitHub's macOS runners) has no kind, but still has its model.
	if runtime.GOOS == "darwin" && model == "" {
		t.Fatalf("expected a device model on darwin, got kind %q", kind)
	}
	if runtime.GOOS == "linux" && kind != DeviceKindLinux {
		t.Fatalf("expected linux, got %q", kind)
	}
	if runtime.GOOS == "windows" && kind != DeviceKindWindows {
		t.Fatalf("expected windows, got %q", kind)
	}
}
