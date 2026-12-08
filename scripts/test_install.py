"""Installer terminal tests: python3 scripts/test_install.py.

Run the published shell script through a pipe in a real pseudo-terminal,
with signed fixture downloads. Only the OS/mount inventory and the final
pairing binary are fixtures; curl, signature verification and filesystem
operations are real. Full daemon/service coverage lives in LinuxUpdate.
"""

import errno
import hashlib
import io
import os
from pathlib import Path
import pty
import select
import signal
import subprocess
import tarfile
import tempfile
import time
import unittest


class InstallerTest(unittest.TestCase):
    def setUp(self):
        tmp_base = "/tmp" if Path("/tmp").is_dir() else None
        self.temp = tempfile.TemporaryDirectory(dir=tmp_base)
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        self.home = self.root / "home"
        self.home.mkdir()
        self.entry = self.home / ".local/share/hermesh"
        self.mock = self.root / "commands"
        self.mock.mkdir()
        self.release = self.root / "release"
        self.release.mkdir()
        self.env = {k: v for k, v in os.environ.items()
                    if not k.startswith(("HERMESH_", "XDG_")) and k != "NO_COLOR"}
        self.env.update(HOME=str(self.home), TERM="xterm-256color",
                        PATH=f"{self.mock}:{os.environ['PATH']}",
                        HERMESH_DOWNLOAD_BASE=self.release.as_uri())
        self.command("uname", 'case "$1" in -s) echo Linux;; -m) echo x86_64;; esac')
        self.command("id", 'echo 1000')
        self.command("df", 'printf "Filesystem 1024-blocks Used Available Capacity Mounted\\nfixture 100000000 0 90000000 0%% /\\n"')

        self.key = self.root / "key.pem"
        subprocess.run(["openssl", "ecparam", "-name", "prime256v1", "-genkey",
                        "-noout", "-out", str(self.key)], check=True, capture_output=True)
        pub = subprocess.check_output(["openssl", "pkey", "-in", str(self.key), "-pubout"],
                                      stderr=subprocess.DEVNULL).decode().strip()
        fixture = b'#!/bin/sh\nprintf "PAIRING %s\\n" "$*"\n'
        self.sums = {}
        for binary in ("hermeshd", "hermesh"):
            self.publish(f"{binary}-linux-amd64", fixture)
        self.script = self.root / "install.sh"
        self.source = Path(__file__).with_name("install.sh").read_text().replace(
            "__HERMESH_RELEASE_PUBKEY__", pub)
        self.source = self.source.replace("/etc.defaults/VERSION", str(self.root / "VERSION"))
        self.source = self.source.replace("/etc/trim_version", str(self.root / "trim_version"))
        self.source = self.source.replace("/usr/trim", str(self.root / "usr_trim"))
        self.source = self.source.replace("/proc/mounts", str(self.root / "mounts"))
        # Relocate NAS fixtures without requiring root or mounting host disks.
        self.source = self.source.replace(r"\/volume", str(self.root).replace("/", r"\/") + r"\/volume")
        self.source = self.source.replace(r"\/vol[", str(self.root).replace("/", r"\/") + r"\/vol[")

    def publish(self, name, data):
        """Puts a file in the release, and in its signed checksum list."""
        (self.release / name).write_bytes(data)
        self.sums[name] = hashlib.sha256(data).hexdigest()
        (self.release / "checksums.txt").write_text("".join(f"{h}  {n}\n" for n, h in self.sums.items()))
        subprocess.run(["openssl", "dgst", "-sha256", "-sign", str(self.key), "-out",
                        str(self.release / "checksums.txt.sig"),
                        str(self.release / "checksums.txt")], check=True, capture_output=True)

    def publish_her(self, index):
        """her for Linux and her console, as release.sh makes it (tar -C dist .)."""
        self.publish("her-linux-amd64", b"#!/bin/sh\necho her 0.2.0\n")
        archive = io.BytesIO()
        with tarfile.open(fileobj=archive, mode="w:gz") as tar:
            for name, data in (("./index.html", index), ("./assets/app.js", b"app")):
                info = tarfile.TarInfo(name)
                info.size = len(data)
                tar.addfile(info, io.BytesIO(data))
        self.publish("her-console.tar.gz", archive.getvalue())

    def command(self, name, body):
        path = self.mock / name
        path.write_text("#!/bin/sh\n" + body + "\n")
        path.chmod(0o755)

    def run_install(self, responses=(), *, terminal=True, args=""):
        self.script.write_text(self.source)
        command = f'cat "{self.script}" | sh -s -- {args}'
        if not terminal:
            result = subprocess.run(["sh", "-c", command], env=self.env,
                                    start_new_session=True, capture_output=True, timeout=15)
            return result.returncode, (result.stdout + result.stderr).decode()
        pid, fd = pty.fork()
        if pid == 0:
            os.execve("/bin/sh", ["sh", "-c", command], self.env)
        output = b""
        remaining = list(responses)
        consumed = 0
        deadline = time.monotonic() + 15
        try:
            while time.monotonic() < deadline:
                if select.select([fd], [], [], 0.1)[0]:
                    try:
                        chunk = os.read(fd, 65536)
                    except OSError as error:
                        if error.errno != errno.EIO:
                            raise
                        break
                    if not chunk:
                        break
                    output += chunk
                if remaining:
                    prompt, answer = remaining[0]
                    found = output.find(prompt.encode(), consumed)
                    if found >= 0:
                        os.write(fd, answer.encode() + b"\n")
                        consumed = len(output)
                        remaining.pop(0)
            else:
                self.fail("installer timed out:\n" + output.decode())
        finally:
            os.close(fd)
            # A completed shell is already a zombie; on failure this prevents leaks.
            try:
                os.kill(pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
            _, status = os.waitpid(pid, 0)
        self.assertFalse(remaining, output.decode())
        return os.waitstatus_to_exitcode(status), output.decode()

    def choose(self, *answers):
        return self.run_install([("Data location [", answer) for answer in answers])

    def test_enter_keeps_linux_default_and_colors(self):
        code, output = self.choose("")
        self.assertEqual(code, 0, output)
        self.assertTrue(self.entry.is_dir())
        self.assertFalse(self.entry.is_symlink())
        self.assertIn("PAIRING pair", output)
        self.assertIn("\033[36m", output)

    def test_custom_path_with_spaces_persists_on_reinstall(self):
        target = self.root / "data with spaces"
        code, output = self.choose(str(target))
        self.assertEqual(code, 0, output)
        self.assertEqual(self.entry.resolve(), target)
        (target / "identity").write_text("keep me")
        code, output = self.run_install()
        self.assertEqual(code, 0, output)
        self.assertIn("Keeping this location", output)
        self.assertNotIn("Data location [", output)
        self.assertEqual((target / "identity").read_text(), "keep me")

    def test_pasted_default_with_trailing_slash(self):
        code, output = self.choose(str(self.entry) + "/")
        self.assertEqual(code, 0, output)
        self.assertTrue(self.entry.is_dir())
        self.assertFalse(self.entry.is_symlink())

    def test_explicit_environment_default_is_respected(self):
        target = self.root / "configured data"
        self.env["HERMESH_DATA_DIR"] = str(target)
        code, output = self.choose("")
        self.assertEqual(code, 0, output)
        self.assertTrue(target.is_dir())
        self.assertFalse(self.entry.exists())

    def test_invalid_inputs_retry_and_tilde_expands(self):
        code, output = self.choose("0", "999", "relative/path", "~/hermesh data")
        self.assertEqual(code, 0, output)
        self.assertEqual(output.count("Please enter an absolute path"), 3)
        self.assertEqual(self.entry.resolve(), self.home / "hermesh data")

    def test_nonempty_directory_is_not_adopted(self):
        target = self.root / "other installation"
        target.mkdir()
        (target / "identity").write_text("other machine")
        code, output = self.choose(str(target), "")
        self.assertEqual(code, 0, output)
        self.assertIn("folder is not empty", output)
        self.assertFalse(self.entry.is_symlink())
        self.assertEqual((target / "identity").read_text(), "other machine")

    def test_no_terminal_and_no_color(self):
        code, output = self.run_install(terminal=False)
        self.assertEqual(code, 0, output)
        self.assertIn("No terminal", output)
        self.assertNotIn("\033[", output)

    def test_no_color_environment_and_quit(self):
        self.env["NO_COLOR"] = ""
        code, output = self.choose("q")
        self.assertEqual(code, 0, output)
        self.assertNotIn("\033[", output)
        self.assertFalse(self.entry.exists())
        self.assertFalse((self.home / ".local/bin/hermeshd").exists())

    def test_unavailable_volume_does_not_create_new_data(self):
        self.entry.parent.mkdir(parents=True)
        self.entry.symlink_to(self.root / "unmounted/data")
        code, output = self.run_install(terminal=False)
        self.assertNotEqual(code, 0, output)
        self.assertIn("Mount its disk", output)
        self.assertFalse((self.root / "unmounted").exists())

    def test_low_space_can_be_corrected(self):
        self.command("df", 'case "$*" in *home*) free=500000;; *) free=90000000;; esac\n'
                     'printf "Filesystem 1024-blocks Used Available Capacity Mounted\\nfixture 100000000 0 %s 0%% /\\n" "$free"')
        code, output = self.run_install([
            ("Data location [", ""), ("Use this location anyway?", ""),
            ("Data location [", str(self.root / "larger disk/data"))])
        self.assertEqual(code, 0, output)
        self.assertIn("Less than 2 GiB", output)
        self.assertTrue(self.entry.is_symlink())

    def test_low_space_is_a_warning_for_unattended_installs(self):
        self.command("df", 'printf "Filesystem 1024-blocks Used Available Capacity Mounted\\nfixture 1000000 0 500000 0%% /\\n"')
        code, output = self.run_install(terminal=False)
        self.assertEqual(code, 0, output)
        self.assertIn("larger disk is recommended", output)
        self.assertTrue(self.entry.is_dir())

    def test_nas_only_offers_local_writable_mounted_volumes(self):
        (self.root / "VERSION").touch()
        mounts = []
        for number, filesystem, mode in [(1, "btrfs", "rw"), (2, "ext4", "rw"),
                                         (3, "nfs", "rw"), (4, "btrfs", "ro")]:
            volume = self.root / f"volume{number}"
            volume.mkdir()
            mounts.append(f"disk {volume} {filesystem} {mode} 0 0\n")
        (self.root / "mounts").write_text("".join(mounts))
        self.command("df", 'case "$*" in *volume2*) free=90000000;; *) free=3000000;; esac\n'
                     'printf "Filesystem 1024-blocks Used Available Capacity Mounted\\nfixture 100000000 0 %s 0%% /\\n" "$free"')
        code, output = self.choose("1")
        self.assertEqual(code, 0, output)
        self.assertIn("Synology storage volumes", output)
        self.assertIn(f"Default: {self.root}/volume2/@hermesh-1000", output)
        self.assertNotIn(str(self.root / "volume3"), output)
        self.assertNotIn(str(self.root / "volume4"), output)
        self.assertEqual(self.entry.resolve(), self.root / "volume1/@hermesh-1000")

    def test_fnos_nas_recommends_data_volume_or_user_subdir(self):
        (self.root / "trim_version").write_text("0.8.29\n")
        vol1 = self.root / "vol1"
        vol1.mkdir(mode=0o755)
        user_sub = vol1 / "1000"
        user_sub.mkdir(mode=0o755)
        vol1.chmod(0o555)
        self.addCleanup(lambda: vol1.chmod(0o755))
        vol2 = self.root / "vol2"
        vol2.mkdir(mode=0o755)
        (self.root / "mounts").write_text(
            f"disk1 {vol1} ext4 rw 0 0\n"
            f"disk2 {vol2} btrfs rw 0 0\n"
        )
        self.command("df", 'case "$*" in *vol1*) free=95000000;; *) free=4000000;; esac\n'
                     'printf "Filesystem 1024-blocks Used Available Capacity Mounted\\nfixture 100000000 0 %s 0%% /\\n" "$free"')
        code, output = self.choose("")
        self.assertEqual(code, 0, output)
        self.assertIn("NAS storage volumes:", output)
        self.assertIn(f"Default: {vol1}/1000/.hermesh", output)
        self.assertEqual(self.entry.resolve(), vol1 / "1000/.hermesh")

    def test_her_and_its_console_beside_hermeshd(self):
        bin = self.home / ".local/bin"
        code, output = self.run_install(terminal=False)
        self.assertEqual(code, 0, output)
        self.assertFalse((bin / "her").exists(), "a release without her")
        self.publish_her(b"console one")
        code, output = self.run_install(terminal=False)
        self.assertEqual(code, 0, output)
        self.assertTrue(os.access(bin / "her", os.X_OK), output)
        self.assertEqual((bin / "her-console/index.html").read_bytes(), b"console one")
        # Again with another console: it replaces the old one whole.
        (bin / "her-console/stale.js").write_text("old")
        self.publish_her(b"console two")
        code, output = self.run_install(terminal=False)
        self.assertEqual(code, 0, output)
        self.assertEqual((bin / "her-console/index.html").read_bytes(), b"console two")
        self.assertFalse((bin / "her-console/stale.js").exists())

    def test_cli_and_device_have_no_her(self):
        self.publish_her(b"console")
        for args in ("--cli", "--device"):
            code, output = self.run_install(terminal=False, args=args)
            self.assertEqual(code, 0, output)
            self.assertFalse((self.home / ".local/bin/her").exists(), args)
            self.assertFalse((self.home / ".local/bin/her-console").exists(), args)

    def test_cli_does_not_ask_for_daemon_data(self):
        code, output = self.run_install(args="--cli")
        self.assertEqual(code, 0, output)
        self.assertNotIn("Where should Hermesh", output)
        self.assertFalse(self.entry.exists())

    def test_root_installs_for_named_user_without_root_env_leaks(self):
        dev_home = self.root / "devhome"
        dev_home.mkdir()
        self.command("id", 'case "$*" in "-u dev") echo 1001;; "-gn dev") echo dev;; "dev") exit 0;; "-u") echo 0;; *) echo 0;; esac')
        self.command("getent", f'echo "dev:x:1001:1001::"{dev_home}":/bin/bash"')
        self.command("loginctl", 'exit 0')
        self.command("install", 'cp "$7" "$8" && chmod 0755 "$8"')
        self.command("chown", 'exit 0')
        self.command("su", 'exit 0')
        self.command("runuser", 'shift; shift; shift; exec "$@"')
        self.publish("hermeshd-linux-amd64",
                     b'#!/bin/sh\nprintf "PAIR_ENV HOME=%s USER=%s SHELL=%s XDG=%s DBUS=%s PWD=%s ARGS=%s\\n" '
                     b'"$HOME" "$USER" "$SHELL" "${XDG_DATA_HOME:-unset}" "${DBUS_SESSION_BUS_ADDRESS:-unset}" "$(pwd -P)" "$*"\n')
        self.env.update(
            XDG_DATA_HOME="/root/.local/share",
            DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/0/bus",
            SHELL="/usr/bin/zsh",
        )
        code, output = self.run_install(
            [("type another user to install for", "dev"), ("Data location [", "")],
            args="connect.hermesh.io/o_abcdefghijklmnopqrstuvwx",
        )
        self.assertEqual(code, 0, output)
        self.assertIn("Remote CLI install from the Hermesh app requires a non-root user", output)
        self.assertTrue((dev_home / ".local/share/hermesh").is_dir(), output)
        self.assertFalse(self.entry.exists())
        self.assertIn(
            f"PAIR_ENV HOME={dev_home} USER=dev SHELL=/bin/bash XDG=unset DBUS=unset PWD={dev_home.resolve()} "
            f"ARGS=pair connect.hermesh.io/o_abcdefghijklmnopqrstuvwx",
            output,
        )


if __name__ == "__main__":
    unittest.main(verbosity=2)
