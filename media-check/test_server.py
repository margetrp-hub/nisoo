import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import time
import unittest
from unittest.mock import patch
import urllib.error
import urllib.request

import server


class MediaCheckTest(unittest.TestCase):
    def setUp(self):
        self.folder = tempfile.TemporaryDirectory(prefix="media-check-test-")
        self.addCleanup(self.folder.cleanup)
        self.root = Path(self.folder.name)
        self.original_root = server.MEDIA_ROOT
        server.MEDIA_ROOT = self.root
        self.addCleanup(setattr, server, "MEDIA_ROOT", self.original_root)

    @unittest.skipIf(os.name == "nt", "POSIX fd/symlink test runs in Linux container")
    def test_real_video_eight_uniform_frames_and_integrity(self):
        subprocess.run([
            "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=12",
            "-t", "6", "-c:v", "libx264", "-preset", "ultrafast", "-threads", "1",
            "-pix_fmt", "yuv420p", str(self.root / "sample.mp4"),
        ], check=True, timeout=30)
        started = time.monotonic()
        result = server.inspect_video("sample.mp4")
        self.assertTrue(result["valid"])
        self.assertEqual((result["width"], result["height"]), (1280, 720))
        self.assertAlmostEqual(result["duration"], 6, places=1)
        self.assertEqual(len(result["frames"]), 8)
        self.assertEqual(len(set(result["frames"])), 8)
        self.assertLess(time.monotonic() - started, server.DEADLINE_SECONDS)

    @unittest.skipIf(os.name == "nt", "POSIX fd/symlink test runs in Linux container")
    def test_corruption_rejected(self):
        (self.root / "bad.mp4").write_bytes(b"\0\0\0\x18ftypisom" + b"broken" * 10)
        self.assertEqual(server.inspect_video("bad.mp4"), {"valid": False})

    @unittest.skipIf(os.name == "nt", "POSIX fd/symlink test runs in Linux container")
    def test_paths_and_symlinks_rejected(self):
        for name in ("../secret.mp4", "/etc/secret.mp4", "a/b.mp4", "https://example.com/a.mp4", "bad\\path.mp4"):
            with self.assertRaises(ValueError):
                server.inspect_video(name)
        (self.root / "link.mp4").symlink_to("/etc/passwd")
        with self.assertRaises(OSError):
            server.inspect_video("link.mp4")

    def test_deadline_does_not_report_corruption(self):
        (self.root / "timeout.mp4").write_bytes(b"\0" * 20)
        with patch.object(server, "run_process", side_effect=TimeoutError()):
            with self.assertRaises(TimeoutError):
                server.inspect_video("timeout.mp4")

    def test_subprocess_protocols_and_file_descriptor(self):
        (self.root / "sample.mp4").write_bytes(b"\0" * 20)
        calls = []

        def fake_process(command, fd, deadline, limit):
            calls.append(command)
            self.assertTrue(os.fstat(fd))
            self.assertIn("-protocol_whitelist", command)
            self.assertEqual(command[command.index("-protocol_whitelist") + 1], "file,pipe")
            if command[0] == "ffprobe":
                return json.dumps({"streams": [{"width": 10, "height": 10}], "format": {"duration": 6}}).encode()
            if "image2pipe" in command:
                return b"\xff\xd8frame\xff\xd9"
            return b""

        with patch.object(server, "run_process", side_effect=fake_process):
            self.assertTrue(server.inspect_video("sample.mp4")["valid"])
        timestamps = [float(c[c.index("-ss") + 1]) for c in calls if "-ss" in c]
        self.assertEqual(timestamps, [6 * (i + 0.5) / 8 for i in range(8)])

    def test_http_authentication_and_request_validation(self):
        with patch.object(server, "TOKEN", "test-only-token"):
            httpd = server.MediaHTTPServer(("127.0.0.1", 0), server.Handler)
            thread = threading.Thread(target=httpd.serve_forever, daemon=True)
            thread.start()
            try:
                origin = f"http://127.0.0.1:{httpd.server_port}"
                with urllib.request.urlopen(origin + "/healthz", timeout=2) as response:
                    self.assertEqual(response.status, 200)
                for token, body, status in (("wrong", {"name": "test.mp4"}, 401),
                                            ("test-only-token", {"name": "../private.mp4"}, 400),
                                            ("test-only-token", {"name": "test.mp4", "url": "https://example.com"}, 400)):
                    request = urllib.request.Request(origin + "/inspect", data=json.dumps(body).encode(),
                                                     headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"})
                    with self.assertRaises(urllib.error.HTTPError) as result:
                        urllib.request.urlopen(request, timeout=2)
                    self.assertEqual(result.exception.code, status)
            finally:
                httpd.shutdown()
                httpd.server_close()
                thread.join(timeout=2)

    def test_encode_silk_accepts_wav_and_rejects_bad_ext(self):
        for ok_name in ("voice_abc-123.wav", "voice_abc-123.mp3", "voice_abc-123.ogg", "voice_abc-123.m4a"):
            self.assertIsNotNone(server.NAME.fullmatch(ok_name))
        for bad_name in ("voice_abc-123.txt", "voice_abc-123.exe"):
            self.assertIsNone(server.NAME.fullmatch(bad_name))
        with self.assertRaises(ValueError):
            server.encode_silk("bad.txt")
        (self.root / "bad.wav").write_bytes(b"RIFF\x00\x00\x00\x00WAVE")
        with self.assertRaises(ValueError):
            server.encode_silk("../bad.wav")

    def test_encode_silk_filters_and_uses_24kbps(self):
        wav_path = self.root / "voice_ok-1.wav"
        wav_path.write_bytes(b"RIFF\x00\x00\x00\x00WAVE")
        recorded_cmd = []
        recorded_pilk = []

        def fake_run(cmd, **_kwargs):
            recorded_cmd.append(cmd)
            Path(cmd[-1]).write_bytes(b"\x00\x00" * 1200)

        def fake_pilk_encode(pcm_path, silk_path, rate, bitrate, tencent):
            recorded_pilk.append((pcm_path, silk_path, rate, bitrate, tencent))
            Path(silk_path).write_bytes(b"\x02#!SILK_V3" + b"\x00" * 32)

        with patch.object(server.subprocess, "run", side_effect=fake_run), patch.dict(
            "sys.modules", {"pilk": type("PilkStub", (), {"encode": staticmethod(fake_pilk_encode)})()}
        ):
            out = server.encode_silk("voice_ok-1.wav")
        self.assertTrue(out.startswith(b"\x02#!SILK_V3"))
        self.assertIn("-af", recorded_cmd[0])
        af_expr = recorded_cmd[0][recorded_cmd[0].index("-af") + 1]
        self.assertIn("adelay=60|60", af_expr)
        self.assertIn("apad=pad_dur=0.24", af_expr)
        self.assertIn("aresample=24000", af_expr)
        self.assertIn("alimiter=", af_expr)
        self.assertNotIn("loudnorm", af_expr)
        self.assertEqual(recorded_pilk[0][2:], (24000, 30000, True))

    def test_media_check_trim_audio_protocol_whitelist_and_concurrent_healthz(self):
        audio_path = self.root / "clip_01.mp3"
        audio_path.write_bytes(b"ID3" + b"\x00" * 64)
        calls = []

        def fake_run_process(command, fd, deadline, limit):
            calls.append(command)
            self.assertIn("-protocol_whitelist", command)
            self.assertEqual(command[command.index("-protocol_whitelist") + 1], "file,pipe")
            if command[0] == "ffprobe":
                return b"15.5\n"
            self.assertIn("-xerror", command)
            self.assertEqual(command[-1], "pipe:1")
            return b"\xff\xfb" + b"\x00" * 512

        with patch.object(server, "run_process", side_effect=fake_run_process):
            trimmed, dur = server.trim_audio("clip_01.mp3", start_sec=1.0, duration_sec=8.0)
        self.assertEqual(len(calls), 2)
        self.assertEqual(dur, 8.0)
        self.assertGreaterEqual(len(trimmed), 256)

        # Verify /healthz responds immediately while a slow /inspect POST is in flight.
        started = threading.Event()
        release = threading.Event()

        def slow_inspect(_name):
            started.set()
            release.wait(timeout=3)
            return {"valid": True}

        with patch.object(server, "TOKEN", "test-only-token"), patch.object(server, "inspect_video", side_effect=slow_inspect):
            httpd = server.MediaHTTPServer(("127.0.0.1", 0), server.Handler)
            srv_thread = threading.Thread(target=httpd.serve_forever, daemon=True)
            srv_thread.start()
            try:
                origin = f"http://127.0.0.1:{httpd.server_port}"
                post_done = []

                def do_slow_post():
                    req = urllib.request.Request(
                        origin + "/inspect",
                        data=json.dumps({"name": "sample.mp4"}).encode(),
                        headers={"Authorization": "Bearer test-only-token", "Content-Type": "application/json"},
                    )
                    with urllib.request.urlopen(req, timeout=5) as resp:
                        post_done.append(resp.status)

                worker = threading.Thread(target=do_slow_post, daemon=True)
                worker.start()
                self.assertTrue(started.wait(timeout=2), "slow inspect never entered")
                t0 = time.monotonic()
                with urllib.request.urlopen(origin + "/healthz", timeout=1.5) as hresp:
                    self.assertEqual(hresp.status, 200)
                self.assertLess(time.monotonic() - t0, 1.0, "/healthz was blocked by in-flight media job")
                release.set()
                worker.join(timeout=3)
                self.assertEqual(post_done, [200])
            finally:
                release.set()
                httpd.shutdown()
                httpd.server_close()
                srv_thread.join(timeout=2)


if __name__ == "__main__":
    unittest.main()
