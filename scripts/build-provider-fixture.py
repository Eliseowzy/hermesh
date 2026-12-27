"""Build the daemon and clients for TestProviderMaintenanceReal."""
import argparse
import os
from pathlib import Path
import subprocess

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("out", type=Path)
parser.add_argument("--os", choices=["linux", "darwin"], default="linux")
parser.add_argument("--arch", choices=["arm64", "amd64"], default="arm64")
args = parser.parse_args()
out = args.out.resolve()
out.mkdir(parents=True, exist_ok=True)
env = dict(os.environ, GOOS=args.os, GOARCH=args.arch, CGO_ENABLED="0")


def go(*argv):
    subprocess.run(["go", *argv], env=env, check=True)


go("build", "-o", str(out) + "/", "./cmd/hermeshd", "./cmd/hermesh-relay", "./cmd/hermesh",
   "./internal/runtime/acp/fakeacp", "./bench/fakecodex")
go("test", "-c", "-o", str(out / "test"), "./e2e")
