#!/usr/bin/env python3
"""Samples what a Simulator app costs while it sits in a state: CPU time, energy, wakeups and memory.

    power-probe.py sample <simulator-udid> <out.csv>     two lines a second, until killed
    power-probe.py report <out.csv> <xcodebuild.log>     a table, one row per POWER_MARK pair in the log;
                                                         fails when a state costs more CPU than its budget

The app runs as a process of this Mac, so the kernel's own accounting (proc_pid_rusage) reads it from
outside, with nothing in the app to disturb what is measured. Two processes are read: the app (Swift and the
Go core, every thread), and the Simulator's backboardd, which draws what the app's layers animate: an
animation the render server runs costs the app nothing and shows there. Energy is the kernel's estimate for
the CPU (Apple silicon); a phone's cores and its display differ, so read the figures against each other,
not as the phone's.
"""
import csv
import ctypes
import re
import subprocess
import sys
import time

BUNDLE_EXECUTABLE = "Hermesh.app/Hermesh"

# The most of a core (percent) the app may take in each state, on any Mac that runs the suite: several times what
# it takes now, and a fraction of what one animation SwiftUI drives costs (a fifth of a core and up), which is
# what this guards against. A reply streaming is work, at the demo's rate far more than any agent's.
BUDGET = {
    "01_her_conversation_idle": 12,
    "02_menu_open_running_sessions": 12,
    "03_overview_8_running": 10,
    "04_session_streaming_reply": 55,
    "05_session_running_tool": 10,
    "06_session_idle": 10,
    "07_background_streaming_page": 8,
    "08_foreground_again_streaming": 55,
}


class RUsageV6(ctypes.Structure):
    _fields_ = [("ri_uuid", ctypes.c_uint8 * 16)] + [(n, ctypes.c_uint64) for n in (
        "user_time", "system_time", "pkg_idle_wkups", "interrupt_wkups", "pageins", "wired_size", "resident_size",
        "phys_footprint", "proc_start_abstime", "proc_exit_abstime", "child_user_time", "child_system_time",
        "child_pkg_idle_wkups", "child_interrupt_wkups", "child_pageins", "child_elapsed_abstime",
        "diskio_bytesread", "diskio_byteswritten", "cpu_time_qos_default", "cpu_time_qos_maintenance",
        "cpu_time_qos_background", "cpu_time_qos_utility", "cpu_time_qos_legacy", "cpu_time_qos_user_initiated",
        "cpu_time_qos_user_interactive", "billed_system_time", "serviced_system_time", "logical_writes",
        "lifetime_max_phys_footprint", "instructions", "cycles", "billed_energy", "serviced_energy",
        "interval_max_phys_footprint", "runnable_time", "flags", "user_ptime", "system_ptime", "pinstructions",
        "pcycles", "energy_nj", "penergy_nj", "secure_time_in_system", "secure_ptime_in_system",
        "neural_footprint", "lifetime_max_neural_footprint", "interval_max_neural_footprint")] + [
        ("reserved", ctypes.c_uint64 * 9)]


class Timebase(ctypes.Structure):
    _fields_ = [("numer", ctypes.c_uint32), ("denom", ctypes.c_uint32)]


libc = ctypes.CDLL("/usr/lib/libSystem.B.dylib", use_errno=True)
_tb = Timebase()
libc.mach_timebase_info(ctypes.byref(_tb))


def usage(pid):
    """(cpu seconds, energy joules, wakeups, footprint MiB) of a process so far, or None once it is gone."""
    u = RUsageV6()
    if libc.proc_pid_rusage(pid, 6, ctypes.byref(u)) != 0:
        return None
    cpu = (u.user_time + u.system_time) * _tb.numer / _tb.denom / 1e9
    return cpu, u.energy_nj / 1e9, u.pkg_idle_wkups + u.interrupt_wkups, u.phys_footprint / 1048576


def pids(udid):
    """The app's process and backboardd, each a child of the device's launchd_sim."""
    out = subprocess.run(["ps", "-axo", "pid=,ppid=,command="], capture_output=True, text=True).stdout
    procs = [(int(f[0]), int(f[1]), f[2]) for f in (line.split(None, 2) for line in out.splitlines()) if len(f) == 3]
    launchd = next((pid for pid, _, cmd in procs if cmd.startswith("launchd_sim") and udid in cmd), None)
    app = next((pid for pid, ppid, cmd in procs if ppid == launchd and f"/{BUNDLE_EXECUTABLE}" in cmd), None)  # its arguments follow
    render = next((pid for pid, ppid, cmd in procs if ppid == launchd and cmd.rstrip().endswith("/backboardd")), None)
    return app, render


def sample(udid, path):
    with open(path, "w", newline="") as f:
        w = csv.writer(f)
        w.writerow(["t", "app_pid", "app_cpu", "app_j", "app_wk", "app_mb", "rs_cpu", "rs_j", "rs_wk"])
        app = render = None
        while True:
            if app is None or usage(app) is None or render is None:
                app, render = pids(udid)
            a = usage(app) if app else None
            r = usage(render) if render else None
            w.writerow([f"{time.time():.3f}", app or 0] + (list(a) if a else [0, 0, 0, 0]) + (list(r[:3]) if r else [0, 0, 0]))
            f.flush()
            time.sleep(0.5)


def report(path, log):
    rows = [dict(r) for r in csv.DictReader(open(path))]
    for r in rows:
        for k in r:
            r[k] = float(r[k])
    marks = {}
    order = []
    for m in re.finditer(r"POWER_MARK (\S+) (begin|end) ([0-9.]+)", open(log, errors="replace").read()):
        name, edge, t = m.group(1), m.group(2), float(m.group(3))
        if name not in marks:
            marks[name] = {}
            order.append(name)
        marks[name][edge] = t
    print(f"{'scenario':34} {'secs':>5} {'app CPU%':>9} {'app mW':>8} {'app wk/s':>9} {'app MB':>7} {'render CPU%':>12} {'render mW':>10}")
    over = []
    for name in order:
        b, e = marks[name].get("begin"), marks[name].get("end")
        if b is None or e is None:
            continue
        inside = [r for r in rows if b <= r["t"] <= e]
        # One process throughout: a relaunch inside the window would make the counters start again.
        inside = [r for r in inside if r["app_pid"] == inside[-1]["app_pid"]] if inside else inside
        if len(inside) < 2:
            print(f"{name:34} too few samples")
            continue
        first, last = inside[0], inside[-1]
        dt = last["t"] - first["t"]

        def rate(key, scale=1.0):
            return (last[key] - first[key]) / dt * scale

        print(f"{name:34} {dt:5.1f} {rate('app_cpu', 100):9.2f} {rate('app_j', 1000):8.1f} {rate('app_wk'):9.1f} "
              f"{last['app_mb']:7.1f} {rate('rs_cpu', 100):12.2f} {rate('rs_j', 1000):10.1f}")
        if rate("app_cpu", 100) > BUDGET.get(name, 100):
            over.append(f"{name}: {rate('app_cpu', 100):.1f}% CPU, over its budget of {BUDGET[name]}%")
    if over:
        sys.exit("\n".join(over))


if __name__ == "__main__":
    if len(sys.argv) == 4 and sys.argv[1] == "sample":
        sample(sys.argv[2], sys.argv[3])
    elif len(sys.argv) == 4 and sys.argv[1] == "report":
        report(sys.argv[2], sys.argv[3])
    else:
        sys.exit(__doc__)
