"""Run updater/server regressions with an isolated native PostgreSQL cluster."""
import subprocess
import sys

from native_checks import ROOT, database


with database() as environment:
    subprocess.run([
        "go", "test", "-p", "1", "./selfupdate", "./server", "./internal/backend",
        "./internal/startuptrace", "./internal/windowsbuild", "-count=1", "-v",
    ], cwd=ROOT, env=environment, check=True)
    if sys.platform == "win32":
        subprocess.run([
            "go", "test", "-p", "1", "-tags", "desktop", "./cmd/artex",
            "-run", "^TestDesktop", "-count=1", "-v",
        ], cwd=ROOT, env=environment, check=True)
subprocess.run([
    sys.executable, "-B", "-m", "unittest", "discover", "-s", "scripts",
    "-p", "platform_build_test.py", "-v",
], cwd=ROOT, check=True)
