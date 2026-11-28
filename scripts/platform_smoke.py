"""Exercise unmodified packaged binaries on native remote desktops."""

import argparse
import json
import os
import pathlib
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request

from native_checks import ROOT, database, run


def wait_until(check, seconds=90):
    deadline = time.monotonic() + seconds
    last = None
    while time.monotonic() < deadline:
        try:
            result = check()
            if result:
                return result
        except (OSError, ValueError) as error:
            last = error
        time.sleep(0.25)
    raise TimeoutError(f"Native smoke condition did not become true: {last}")


def status(url):
    try:
        with urllib.request.urlopen(url, timeout=2) as response:
            return response.status
    except urllib.error.HTTPError as error:
        return error.code


def backend_ready(url):
    return status(url) == 200


def port_free(port):
    with socket.socket() as connection:
        return connection.connect_ex(("127.0.0.1", port)) != 0


def occupy_origin(port):
    blocker = socket.socket()
    try:
        if sys.platform != "win32":
            # Reuse closed TCP state, not a live listener or Windows socket.
            blocker.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        blocker.bind(("127.0.0.1", port))
        blocker.listen()
    except OSError:
        blocker.close()
        raise
    return blocker


def capture(destination, process_id=None):
    if sys.platform == "win32":
        if not isinstance(process_id, int) or process_id <= 0:
            raise ValueError("Window capture requires a target process")
        progress = destination.with_suffix(".capture.log")
        progress.write_text("capture: launching PowerShell 7\n", encoding="utf-8")
        script = f"""$ErrorActionPreference='Stop';
function Trace-Capture([string]$stage) {{
    [System.IO.File]::AppendAllText('{str(progress).replace(chr(39), chr(39)*2)}', $stage + [Environment]::NewLine);
    [Console]::WriteLine($stage);
}}
Trace-Capture 'capture: load drawing assembly'; Add-Type -AssemblyName System.Drawing;
Trace-Capture 'capture: compile native bindings'; Add-Type @'
using System; using System.Runtime.InteropServices;
public class CaptureWindow {{
[StructLayout(LayoutKind.Sequential)] public struct Rect {{ public int Left, Top, Right, Bottom; }}
[DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out Rect r);
[DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr h, IntPtr dc, uint flags);
}}
'@
Trace-Capture 'capture: locate target window';
$h=(Get-Process -Id {process_id}).MainWindowHandle;
if ($h -eq [IntPtr]::Zero) {{ throw 'Target process has no visible window' }}
$r=New-Object CaptureWindow+Rect;
if (![CaptureWindow]::GetWindowRect($h,[ref]$r)) {{ throw 'Cannot read target window bounds' }}
$b=New-Object System.Drawing.Bitmap ($r.Right-$r.Left),($r.Bottom-$r.Top);
$g=[System.Drawing.Graphics]::FromImage($b); $dc=$g.GetHdc();
Trace-Capture 'capture: render target window';
try {{ if (![CaptureWindow]::PrintWindow($h,$dc,2)) {{ throw 'Target window capture failed' }} }}
finally {{ $g.ReleaseHdc($dc); $g.Dispose() }}
Trace-Capture 'capture: save target image';
try {{ $b.Save('{str(destination).replace(chr(39), chr(39)*2)}') }} finally {{ $b.Dispose() }}"""
        try:
            run("pwsh", "-NoProfile", "-Command", script, timeout=15)
        except subprocess.TimeoutExpired:
            print(progress.read_text(encoding="utf-8-sig"), flush=True)
            raise
    elif sys.platform == "darwin":
        run("screencapture", "-x", destination)
    else:
        checker = os.environ["ARTEX_CAPTURE_CHECK"]
        deadline = time.monotonic() + 15
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("Linux client area remained blank within capture budget")
            destination.unlink(missing_ok=True)
            run("scrot", destination, timeout=remaining)
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("Linux client area remained blank within capture budget")
            checked = subprocess.run([checker, str(destination)], timeout=remaining)
            if checked.returncode == 0:
                return
            if checked.returncode != 2:
                checked.check_returncode()
            time.sleep(min(0.25, max(0, deadline - time.monotonic())))


def close_window(process):
    if sys.platform == "win32":
        run("powershell", "-NoProfile", "-Command", f"$p=Get-Process -Id {process.pid}; if (!$p.CloseMainWindow()) {{ throw 'No desktop window to close' }}")
    elif sys.platform == "darwin":
        run("osascript", "-e", 'tell application id "io.artex.trace" to quit')
    else:
        window = subprocess.check_output(["xdotool", "search", "--onlyvisible", "--name", "^ARTEX Trace$"], text=True).splitlines()[-1]
        run("xdotool", "windowactivate", "--sync", window)
        run("xdotool", "key", "alt+F4")
    process.wait(timeout=30)
    if process.returncode != 0:
        raise ValueError(f"Packaged desktop did not exit cleanly: {process.returncode}")


def desktop(receipt, evidence):
    env = dict(os.environ)
    env.pop("ARTEX_PG_DSN", None)
    env.pop("ARTEX_CONFIG", None)
    binary = pathlib.Path(receipt["desktop_path"])
    if sys.platform == "win32":
        base = binary.parent
    elif sys.platform == "darwin":
        base = pathlib.Path.home() / "Library/Application Support/ARTEXTrace"
    else:
        base = pathlib.Path(env.get("XDG_CONFIG_HOME", pathlib.Path.home() / ".config")) / "ARTEXTrace"
    data = evidence / "desktop-data"
    data.mkdir()
    result = {"starts": []}
    origin = None
    blocker = None
    for attempt in range(3):
        if attempt == 2:
            blocker = occupy_origin(origin)
        command = [str(binary)]
        if sys.platform == "linux":
            command.append("--appimage-extract-and-run")
            env["APPIMAGE_EXTRACT_AND_RUN"] = "1"
        command += ["-data", str(data)]
        started = time.monotonic()
        with (evidence / f"desktop-{attempt}.log").open("wb") as log:
            process = subprocess.Popen(command, env=env, stdout=log, stderr=log)
            try:
                def ready():
                    if process.poll() is not None:
                        raise RuntimeError(f"Desktop exited during startup: {process.returncode}")
                    port = json.loads((data / "desktop.json").read_text(encoding="utf-8"))["port"]
                    if attempt == 2 and port == origin:
                        return False
                    return port if backend_ready(f"http://127.0.0.1:{port}/api/health") else False
                port = wait_until(ready)
                if attempt == 1 and port != origin:
                    raise ValueError("Restart unexpectedly changed origin")
                if attempt == 2 and port == origin:
                    raise ValueError("Occupied origin was not replaced")
                if status(f"http://127.0.0.1:{port}/api/tasks") != 401:
                    raise ValueError("Desktop API exposed without private session")
                result["starts"].append({"attempt": attempt, "port": port, "backend_ready_seconds": round(time.monotonic() - started, 3)})
                time.sleep(3)
                capture(evidence / f"desktop-{attempt}.png", process_id=process.pid)
                result["starts"][-1]["screenshot_seconds"] = round(time.monotonic() - started, 3)
                close_window(process)
                wait_until(lambda: port_free(port), seconds=10)
                pg = data / "portable-postgres/pgdata/postmaster.pid"
                wait_until(lambda: not pg.exists(), seconds=10)
                if attempt == 0:
                    origin = port
                    (base / "skills/ci-user-sentinel.txt").write_text("retained user resource", encoding="utf-8")
                elif not (base / "skills/ci-user-sentinel.txt").is_file():
                    raise ValueError("Restart lost writable user resources")
            finally:
                if process.poll() is None:
                    process.terminate()
                    try:
                        process.wait(timeout=15)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        process.wait()
                if blocker is not None:
                    blocker.close()
                    blocker = None
    result["native_window_close"] = True
    result["port_release"] = True
    result["database_shutdown"] = True
    result["restart_origin_preserved"] = True
    result["port_conflict_fallback"] = True
    return result


def web(receipt, evidence):
    stage = pathlib.Path(receipt["package_staging_path"])
    binary = stage / ("artex.exe" if sys.platform == "win32" else "artex")
    with database() as env, socket.socket() as reservation:
        reservation.bind(("127.0.0.1", 0))
        port = reservation.getsockname()[1]
        reservation.close()
        with (evidence / "web.log").open("wb") as log:
            process = subprocess.Popen([str(binary), "-addr", f"127.0.0.1:{port}", "-proxy", "", "-data", str(evidence / "web-data")], env=env, stdout=log, stderr=log)
            try:
                wait_until(lambda: backend_ready(f"http://127.0.0.1:{port}/api/health"))
                if status(f"http://127.0.0.1:{port}/api/auth/status") != 200:
                    raise ValueError("Web server login setup unavailable")
            finally:
                process.terminate()
                process.wait(timeout=30)
        wait_until(lambda: port_free(port), seconds=10)
    return {"health": True, "web_auth_status": True, "port_release": True}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--version", required=True)
    parser.add_argument("--arch", required=True)
    args = parser.parse_args()
    system = {"win32": "windows", "darwin": "darwin", "linux": "linux"}[sys.platform]
    evidence = ROOT / "dist/evidence"
    evidence.mkdir(exist_ok=True)
    result = {}
    try:
        for kind, check in (("web", web), ("desktop", desktop)):
            receipt = json.loads((ROOT / f"dist/artex-{args.version}-{kind}-{system}-{args.arch}.build.json").read_text(encoding="utf-8"))
            result[kind] = check(receipt, evidence)
    finally:
        (evidence / "result.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
