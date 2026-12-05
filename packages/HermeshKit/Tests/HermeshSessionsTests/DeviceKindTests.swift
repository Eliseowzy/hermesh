import HermeshProto
@testable import HermeshSessions
import Testing

struct DeviceKindTests {
    @Test func resolvesReportedAndCachedKinds() {
        var m = Hermesh_Local_V1_Machine()
        m.local = true
        m.status.platform = "darwin/arm64"
        m.status.deviceKind = "mac_mini"
        #expect(machineDeviceKind(m) == .macMini)
        #expect(machineDeviceKind(m).sfSymbolName == "macmini.fill")

        var offline = Hermesh_Local_V1_Machine()
        offline.deviceKind = "mac_studio"
        #expect(machineDeviceKind(offline) == .macStudio)
        #expect(machineDeviceKind(offline).sfSymbolName == "macstudio.fill")

        var imac = Hermesh_Local_V1_Machine()
        imac.deviceKind = "imac"
        #expect(machineDeviceKind(imac) == .imac)
        #expect(machineDeviceKind(imac).sfSymbolName == "desktopcomputer")

        var macPro = Hermesh_Local_V1_Machine()
        macPro.deviceKind = "mac_pro"
        #expect(machineDeviceKind(macPro) == .macPro)
        #expect(machineDeviceKind(macPro).sfSymbolName == "macpro.gen3.fill")
    }

    @Test func fallsBackToPlatformForOlderHermeshd() {
        var win = Hermesh_Local_V1_Machine()
        win.status.platform = "windows/amd64"
        #expect(machineDeviceKind(win) == .windows)

        var lin = Hermesh_Local_V1_Machine()
        lin.status.platform = "linux/amd64"
        #expect(machineDeviceKind(lin) == .linux)
        #expect(machineDeviceKind(lin).sfSymbolName == "server.rack")

        var localMac = Hermesh_Local_V1_Machine()
        localMac.local = true
        localMac.status.platform = "darwin/arm64"
        #expect(machineDeviceKind(localMac) == .macbook)
        #expect(machineDeviceKind(localMac).sfSymbolName == "macbook")

        var remoteMac = Hermesh_Local_V1_Machine()
        remoteMac.local = false
        remoteMac.status.platform = "darwin/arm64"
        #expect(machineDeviceKind(remoteMac) == .macMini)

        #expect(machineDeviceKind(nil) == .linux)
    }

    @Test func resolvesVisualDistrosAndConnectionStates() {
        var ubuntu = Hermesh_Local_V1_Machine()
        ubuntu.deviceKind = "linux"
        ubuntu.status.deviceModel = "Ubuntu"
        ubuntu.online = true
        #expect(machineVisualKind(ubuntu) == .linuxUbuntu)
        #expect(environmentConnectionState(ubuntu) == .online)
        #expect(environmentConnectionState(ubuntu).isLit == true)

        var arch = Hermesh_Local_V1_Machine()
        arch.deviceKind = "linux"
        arch.deviceModel = "Arch Linux"
        arch.online = false
        #expect(machineVisualKind(arch) == .linuxArch)
        #expect(environmentConnectionState(arch) == .offline)
        #expect(environmentConnectionState(arch).isLit == false)

        var nix = Hermesh_Local_V1_Machine()
        nix.deviceKind = "linux"
        nix.machineName = "nixos-builder"
        nix.online = true
        nix.status.paused = true
        #expect(machineVisualKind(nix) == .linuxNixos)
        #expect(environmentConnectionState(nix) == .paused)
        #expect(environmentConnectionState(nix).isLit == true)
    }
}
