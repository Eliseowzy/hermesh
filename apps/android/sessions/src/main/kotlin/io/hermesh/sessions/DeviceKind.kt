package io.hermesh.sessions

import hermesh.local.v1.Local

// A port of HermeshSessions/DeviceKind.swift (its SF Symbol names stay on iOS: the app maps each kind to its own icon).

/** Hardware/environment kind for a Hermesh machine, mirroring Go/TS `device_kind`. */
enum class MachineDeviceKind(val raw: String) {
    Macbook("macbook"), MacMini("mac_mini"), MacStudio("mac_studio"), Imac("imac"), MacPro("mac_pro"), Windows("windows"), Linux("linux");

    companion object {
        fun of(raw: String) = entries.firstOrNull { it.raw == raw }
    }
}

/** Visual artwork kind for an environment badge, distinguishing specific Linux distributions. */
enum class MachineVisualKind(val raw: String) {
    Macbook("macbook"), MacMini("mac_mini"), MacStudio("mac_studio"), Imac("imac"), MacPro("mac_pro"), Windows("windows"), Linux("linux"),
    LinuxUbuntu("linux_ubuntu"), LinuxDebian("linux_debian"), LinuxArch("linux_arch"), LinuxNixos("linux_nixos"),
}

/** Unified connection state across environment capsules, menus, rows, and map nodes. */
enum class EnvironmentConnectionState(val raw: String) {
    Online("online"), Slow("slow"), Connecting("connecting"), Paused("paused"), Unreachable("unreachable"), Offline("offline");

    /** Powered-on / reachable environments use Lit artwork; offline or unreachable ones use Unlit artwork. */
    val isLit get() = this == Online || this == Slow || this == Connecting || this == Paused

    val isStandby get() = this == Connecting || this == Paused
}

/** A machine's hardware kind, from live status or cached `device_kind`, else from `platform` + `local`. */
fun machineDeviceKind(machine: Local.Machine?): MachineDeviceKind {
    if (machine == null) return MachineDeviceKind.Linux
    MachineDeviceKind.of(machine.status.deviceKind.ifEmpty { machine.deviceKind })?.let { return it }
    val platform = machine.status.platform.lowercase()
    if (platform.startsWith("windows")) return MachineDeviceKind.Windows
    if (platform.startsWith("linux")) return MachineDeviceKind.Linux
    if (platform.contains("darwin") || platform.contains("mac")) return if (machine.local) MachineDeviceKind.Macbook else MachineDeviceKind.MacMini
    return if (machine.local) MachineDeviceKind.Macbook else MachineDeviceKind.Linux
}

private val reArch = Regex("(^|[^a-z])arch([^a-z]|$)")
private val reNix = Regex("(^|[^a-z])nix([^a-z]|$)")

private fun classifyLinuxVisualKind(hint: String): MachineVisualKind? {
    val low = hint.lowercase()
    return when {
        low.contains("ubuntu") -> MachineVisualKind.LinuxUbuntu
        low.contains("debian") -> MachineVisualKind.LinuxDebian
        low.contains("archlinux") || reArch.containsMatchIn(low) -> MachineVisualKind.LinuxArch
        low.contains("nixos") || reNix.containsMatchIn(low) -> MachineVisualKind.LinuxNixos
        else -> null
    }
}

/** The visual artwork kind for a machine, recognizing Ubuntu, Debian, Arch, and NixOS. */
fun machineVisualKind(machine: Local.Machine?): MachineVisualKind {
    val base = machineDeviceKind(machine)
    if (base != MachineDeviceKind.Linux) return MachineVisualKind.valueOf(base.name)
    if (machine == null) return MachineVisualKind.Linux
    for (hint in listOf(machine.status.deviceModel, machine.deviceModel, machine.machineName)) {
        if (hint.isEmpty()) continue
        classifyLinuxVisualKind(hint)?.let { return it }
    }
    return MachineVisualKind.Linux
}

/** The unified real-time connection state of a machine. */
fun environmentConnectionState(m: Local.Machine?, networkOffline: Boolean = false, relayConnecting: Boolean = false): EnvironmentConnectionState {
    if (m == null) return EnvironmentConnectionState.Offline
    if (m.local) return if (m.status.paused) EnvironmentConnectionState.Paused else EnvironmentConnectionState.Online
    if (networkOffline) return EnvironmentConnectionState.Offline
    if (relayConnecting) return EnvironmentConnectionState.Connecting
    if (!m.online) return EnvironmentConnectionState.Offline
    if (m.unreachable.isNotEmpty() || (m.hasTunnel() && m.tunnel.phase == "unreachable")) return EnvironmentConnectionState.Unreachable
    if (m.syncing || (m.hasTunnel() && (m.tunnel.phase == "dialing" || m.tunnel.phase == "retrying"))) return EnvironmentConnectionState.Connecting
    if (m.status.paused) return EnvironmentConnectionState.Paused
    if (m.hasTunnel() && m.tunnel.phase == "ready" && m.tunnel.rttMs >= 250) return EnvironmentConnectionState.Slow
    return EnvironmentConnectionState.Online
}
