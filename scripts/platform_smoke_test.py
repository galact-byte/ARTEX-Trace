"""Privacy boundary for screenshots on persistent Windows build hosts."""

import http.server
import json
import pathlib
import socket
import struct
import subprocess
import sys
import tempfile
import time
import threading
import unittest
from unittest import mock

import platform_smoke as smoke


class BackendHealthTests(unittest.TestCase):
    def test_readiness_uses_actual_health_route_status_not_middleware_fixture(self):
        class Health(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(int(self.path[1:]))
                self.end_headers()

            def log_message(self, *args):
                pass

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Health)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            base = f"http://127.0.0.1:{server.server_port}/"
            self.assertTrue(smoke.backend_ready(base + "200"))
            for code in (204, 401, 500):
                self.assertFalse(smoke.backend_ready(base + str(code)))
        finally:
            server.shutdown()
            server.server_close()
            thread.join(timeout=5)


class OriginConflictTests(unittest.TestCase):
    @unittest.skipIf(sys.platform == "win32", "POSIX TCP TIME_WAIT reuse")
    def test_released_origin_remains_reservable_after_server_active_close(self):
        with socket.create_server(("127.0.0.1", 0)) as original:
            port = original.getsockname()[1]
            with socket.create_connection(("127.0.0.1", port), timeout=2) as client:
                accepted, _ = original.accept()
                accepted.close()
                self.assertEqual(client.recv(1), b"")
        # An absent listener may still have server-side TCP TIME_WAIT entries.
        with smoke.occupy_origin(port) as blocker:
            self.assertEqual(blocker.getsockname(), ("127.0.0.1", port))
            with socket.create_connection(("127.0.0.1", port), timeout=2):
                pass

    def test_conflict_reservation_does_not_steal_a_live_listener(self):
        with socket.create_server(("127.0.0.1", 0)) as original:
            with self.assertRaises(OSError):
                smoke.occupy_origin(original.getsockname()[1])


class SmokeEvidenceTests(unittest.TestCase):
    def test_runtime_fetch_evidence_survives_native_smoke(self):
        for preexisting in (False, True):
            with self.subTest(preexisting=preexisting), tempfile.TemporaryDirectory() as temp:
                root = pathlib.Path(temp)
                dist = root / "dist"
                dist.mkdir()
                evidence = dist / "evidence"
                if preexisting:
                    evidence.mkdir()
                    (evidence / "runtime-fetch.log").write_bytes(b"verified runtime receipt\n")
                system = {"win32": "windows", "darwin": "darwin", "linux": "linux"}[sys.platform]
                for kind in ("web", "desktop"):
                    (dist / f"artex-fixture-{kind}-{system}-amd64.build.json").write_text("{}", encoding="utf-8")
                # Only external packaged processes are replaced; evidence handling stays real.
                with mock.patch.object(smoke, "ROOT", root), mock.patch.object(
                    sys, "argv", ["platform_smoke.py", "--version", "fixture", "--arch", "amd64"]
                ), mock.patch.object(smoke, "web", return_value={"health": True}), mock.patch.object(
                    smoke, "desktop", return_value={"native_window_close": True}
                ):
                    smoke.main()
                self.assertEqual(json.loads((evidence / "result.json").read_text(encoding="utf-8")), {
                    "web": {"health": True}, "desktop": {"native_window_close": True}
                })
                if preexisting:
                    self.assertEqual((evidence / "runtime-fetch.log").read_bytes(), b"verified runtime receipt\n")

    def test_existing_evidence_file_is_not_overwritten(self):
        with tempfile.TemporaryDirectory() as temp:
            root = pathlib.Path(temp)
            (root / "dist").mkdir()
            evidence = root / "dist/evidence"
            evidence.write_bytes(b"preserve file")
            with mock.patch.object(smoke, "ROOT", root), mock.patch.object(
                sys, "argv", ["platform_smoke.py", "--version", "fixture", "--arch", "amd64"]
            ), self.assertRaises(FileExistsError):
                smoke.main()
            self.assertEqual(evidence.read_bytes(), b"preserve file")


@unittest.skipUnless(sys.platform == "linux", "Linux visual capture")
class LinuxCaptureReadinessTests(unittest.TestCase):
    def test_blank_window_does_not_pass_when_capture_budget_expires(self):
        with tempfile.TemporaryDirectory() as temp, mock.patch.object(
            smoke, "run"
        ), mock.patch.object(
            subprocess, "run", return_value=subprocess.CompletedProcess([], 2)
        ), mock.patch.object(
            smoke.time, "monotonic", side_effect=[0, 0, 0, 0, 16]
        ), mock.patch.object(smoke.time, "sleep"), mock.patch.dict(
            smoke.os.environ, {"ARTEX_CAPTURE_CHECK": "/fixture/capture-check"}
        ):
            with self.assertRaisesRegex(TimeoutError, "blank"):
                smoke.capture(pathlib.Path(temp) / "blank.png")

    def test_blank_frame_can_be_followed_by_rendered_content_inside_same_budget(self):
        with tempfile.TemporaryDirectory() as temp, mock.patch.object(
            smoke, "run"
        ), mock.patch.object(
            subprocess, "run", side_effect=[subprocess.CompletedProcess([], 2), subprocess.CompletedProcess([], 0)]
        ), mock.patch.object(smoke.time, "monotonic", return_value=0), mock.patch.object(
            smoke.time, "sleep"
        ), mock.patch.dict(smoke.os.environ, {"ARTEX_CAPTURE_CHECK": "/fixture/capture-check"}):
            smoke.capture(pathlib.Path(temp) / "ready.png")

    def test_capture_decoder_failure_is_not_retried_as_a_blank_frame(self):
        with tempfile.TemporaryDirectory() as temp, mock.patch.object(
            smoke, "run"
        ), mock.patch.object(
            subprocess, "run", return_value=subprocess.CompletedProcess([], 1)
        ), mock.patch.dict(smoke.os.environ, {"ARTEX_CAPTURE_CHECK": "/fixture/capture-check"}):
            with self.assertRaises(subprocess.CalledProcessError):
                smoke.capture(pathlib.Path(temp) / "corrupt.png")


@unittest.skipUnless(sys.platform == "win32", "Windows window capture")
class WindowCaptureTests(unittest.TestCase):
    def test_capture_requires_target_process_instead_of_capturing_desktop(self):
        with tempfile.TemporaryDirectory() as temp, mock.patch.object(smoke, "run"):
            with self.assertRaisesRegex(ValueError, "process"):
                smoke.capture(pathlib.Path(temp) / "capture.png")

    def test_capture_contains_only_the_target_window(self):
        with tempfile.TemporaryDirectory() as temp:
            ready = pathlib.Path(temp) / "ready"
            code = (
                "import pathlib,sys,tkinter; window=tkinter.Tk(); "
                "window.title('ARTEX capture boundary fixture'); "
                "window.geometry('180x100+40+40'); window.configure(background='#ff0000'); window.update(); "
                "pathlib.Path(sys.argv[1]).touch(); window.mainloop()"
            )
            process = subprocess.Popen([sys.executable, "-c", code, str(ready)])
            try:
                deadline = time.monotonic() + 10
                while not ready.exists() and time.monotonic() < deadline:
                    time.sleep(0.05)
                self.assertTrue(ready.exists(), "Capture fixture did not start")
                destination = pathlib.Path(temp) / "capture.png"
                # Runtime compilation must not consume the bounded capture budget.
                with mock.patch.dict(smoke.os.environ, {"PATH": str(pathlib.Path(temp))}):
                    try:
                        smoke.capture(destination, process_id=process.pid)
                    except (FileNotFoundError, subprocess.TimeoutExpired) as error:
                        self.fail(f"Target-window capture still needs an external compiler/runtime: {error}")
                data = destination.read_bytes()
                self.assertEqual(data[:8], b"\x89PNG\r\n\x1a\n")
                width, height = struct.unpack(">II", data[16:24])
                self.assertGreaterEqual(width, 180)
                self.assertLess(width, 300)
                self.assertGreaterEqual(height, 100)
                self.assertLess(height, 200)
                import tkinter
                decoder = tkinter.Tk()
                decoder.withdraw()
                try:
                    image = tkinter.PhotoImage(master=decoder, file=str(destination))
                    self.assertEqual(image.get(width // 2, height // 2), (255, 0, 0))
                finally:
                    decoder.destroy()
            finally:
                process.terminate()
                process.wait(timeout=10)


if __name__ == "__main__":
    unittest.main(verbosity=2)
