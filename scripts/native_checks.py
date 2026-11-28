"""Run regressions against isolated native PostgreSQL instances in remote CI."""

import argparse
import contextlib
import json
import os
import pathlib
import secrets
import socket
import subprocess
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent


def run(*args, **kwargs):
    subprocess.run([str(arg) for arg in args], check=True, **kwargs)


@contextlib.contextmanager
def database():
    binary = pathlib.Path(os.environ["ARTEX_TEST_PG_BIN"])
    suffix = ".exe" if os.name == "nt" else ""
    with tempfile.TemporaryDirectory(prefix="artex-native-pg-") as directory:
        root = pathlib.Path(directory)
        password = secrets.token_hex(24)
        password_file = root / "password"
        password_file.write_text(password, encoding="utf-8")
        password_file.chmod(0o600)
        data = root / "data"
        run(binary / ("initdb" + suffix), "-D", data, "-U", "artex_test", "--auth=scram-sha-256", "--pwfile=" + str(password_file), "-E", "UTF8", "--locale=C")
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        options = f"-p {port} -c listen_addresses=127.0.0.1"
        if os.name != "nt":
            options += " -c unix_socket_directories=''"
        control = binary / ("pg_ctl" + suffix)
        run(control, "-D", data, "-l", root / "postgres.log", "-o", options, "-w", "start")
        try:
            yield dict(os.environ, ARTEX_PG_DSN=f"postgres://artex_test:{password}@127.0.0.1:{port}/postgres?sslmode=disable")
        finally:
            run(control, "-D", data, "-m", "fast", "-w", "stop")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--diagnostics", action="store_true", help="Run focused Windows path, startup and test-profile cleanup regressions")
    arguments = parser.parse_args(argv)
    with database() as env:
        if arguments.diagnostics:
            run("go", "test", "-p", "1", "./agent", "-run", "TestCaptureTaskImportRejectsInvalidSourceBeforeWritingTraffic", "-count=1", "-v", cwd=ROOT, env=env)
            run("go", "test", "-p", "1", "./internal/portablepg", "-run", "TestPortableDatabaseUnicodeInstallation|TestPortableStartFailureReconcilesLaunchedServer", "-count=1", "-v", cwd=ROOT, env=env)
            run("go", "test", "-p", "1", "./server", "-run", "TestChatUnavailableReasonDistinguishesStates|TestResolveChatAgentHonoursConversationProfile|TestCoreTaskLifecyclePG", "-count=1", "-v", cwd=ROOT, env=env)
            return
        run("go", "test", "-p", "1", "./...", "-count=1", "-v", cwd=ROOT, env=env)
        run("go", "test", "-p", "1", "-tags", "desktop", "./cmd/artex", "./internal/backend", "./internal/desktop", "-count=1", "-v", cwd=ROOT, env=env)
        run("go", "vet", "./...", cwd=ROOT, env=env)
        run("go", "vet", "-tags", "desktop", "./cmd/artex", "./internal/portablepg", "./internal/desktop", cwd=ROOT, env=env)
    run("python3" if os.name != "nt" else "python", "-B", "scripts/platform_build_test.py", cwd=ROOT)


if __name__ == "__main__":
    main()
