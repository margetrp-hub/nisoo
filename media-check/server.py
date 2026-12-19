import base64
import hmac
import json
import math
import os
import re
import shutil
import stat
import subprocess
import tempfile
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

MEDIA_ROOT = Path(os.environ.get("MEDIA_ROOT", "/media"))
TOKEN = os.environ.get("ERDAI_MEDIA_CHECK_TOKEN", "")
MAX_BYTES = 256 * 1024 * 1024
MAX_AUDIO_BYTES = 24 * 1024 * 1024
MAX_SILK_BYTES = 8 * 1024 * 1024
DEADLINE_SECONDS = 35
NAME = re.compile(r"[A-Za-z0-9_.-]{1,160}\.(?:mp3|wav|ogg|m4a|flac)\Z")
VIDEO_NAME = re.compile(r"[A-Za-z0-9_-]{1,160}\.mp4\Z")


def run_process(command, fd, deadline, limit):
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise TimeoutError("inspection deadline exceeded")
    result = subprocess.run(command, pass_fds=(fd,), stdin=subprocess.DEVNULL,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                            timeout=remaining, check=True)
    if len(result.stdout) > limit:
        raise ValueError("inspection output exceeds limit")
    return result.stdout


def inspect_video(name):
    if not isinstance(name, str) or not VIDEO_NAME.fullmatch(name):
        raise ValueError("invalid media name")
    # Open once without following links and pass that file descriptor to FFmpeg.
    # Neither submitted paths nor media playlists may reach other files or URLs.
    fd = os.open(MEDIA_ROOT / name, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size < 12 or info.st_size > MAX_BYTES:
            raise ValueError("invalid media size or type")
        deadline = time.monotonic() + DEADLINE_SECONDS
        source = f"/proc/self/fd/{fd}"
        probe = json.loads(run_process([
            "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0",
            "-select_streams", "v:0", "-show_entries", "stream=width,height:format=duration",
            "-of", "json", source,
        ], fd, deadline, 16384))
        streams = probe.get("streams", [])
        if len(streams) != 1:
            return {"valid": False}
        width, height = int(streams[0]["width"]), int(streams[0]["height"])
        duration = float(probe["format"]["duration"])
        if not math.isfinite(duration) or not 0 < duration <= 120 or not 0 < width <= 4096 or not 0 < height <= 4096:
            return {"valid": False}
        run_process([
            "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-threads", "1",
            "-protocol_whitelist", "file,pipe", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0", "-i", source,
            "-map", "0:v:0", "-an", "-sn", "-dn", "-f", "null", "-",
        ], fd, deadline, 4096)
        frames = []
        for index in range(8):
            timestamp = duration * (index + 0.5) / 8
            frame = run_process([
                "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-threads", "1",
                "-protocol_whitelist", "file,pipe", "-ss", f"{timestamp:.6f}",
                "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0", "-i", source, "-map", "0:v:0", "-frames:v", "1",
                "-an", "-sn", "-dn", "-vf", "scale=768:768:force_original_aspect_ratio=decrease",
                "-threads", "1", "-q:v", "5", "-f", "image2pipe", "-vcodec", "mjpeg", "-",
            ], fd, deadline, 700000)
            if not frame.startswith(b"\xff\xd8") or not frame.endswith(b"\xff\xd9"):
                return {"valid": False}
            frames.append("data:image/jpeg;base64," + base64.b64encode(frame).decode("ascii"))
        return {"valid": True, "duration": duration, "width": width, "height": height, "frames": frames}
    except (subprocess.CalledProcessError, KeyError, json.JSONDecodeError, ValueError):
        return {"valid": False}
    finally:
        os.close(fd)


def encode_silk(name):
    if not isinstance(name, str) or not NAME.fullmatch(name):
        raise ValueError("invalid audio name")
    import pilk

    fd = os.open(MEDIA_ROOT / name, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    tmp_dir = tempfile.mkdtemp(prefix="silk-", dir="/tmp")
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size < 12 or info.st_size > MAX_AUDIO_BYTES:
            raise ValueError("invalid audio size or type")
        pcm_path = os.path.join(tmp_dir, "audio.pcm")
        silk_path = os.path.join(tmp_dir, "audio.silk")
        subprocess.run(
            [
                "ffmpeg", "-v", "error", "-nostdin", "-threads", "1",
                "-xerror", "-protocol_whitelist", "file,pipe",
                "-i", f"/proc/self/fd/{fd}",
                "-af", "highpass=f=70,adelay=60|60,apad=pad_dur=0.24,aresample=24000,alimiter=limit=0.95",
                "-vn", "-ar", "24000", "-ac", "1", "-f", "s16le",
                pcm_path,
            ],
            pass_fds=(fd,),
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            timeout=20,
            check=True,
        )
        if not os.path.exists(pcm_path) or os.path.getsize(pcm_path) < 960:
            raise ValueError("decoded pcm stream too short")
        pilk.encode(pcm_path, silk_path, 24000, 30000, True)
        with open(silk_path, "rb") as sf:
            silk_bytes = sf.read(MAX_SILK_BYTES + 1)
        if not silk_bytes.startswith(b"\x02#!SILK_V3") or len(silk_bytes) > MAX_SILK_BYTES:
            raise ValueError("invalid silk output")
        return silk_bytes
    finally:
        os.close(fd)
        shutil.rmtree(tmp_dir, ignore_errors=True)


def trim_audio(name, start_sec=0.0, duration_sec=20.0):
    if not isinstance(name, str) or not NAME.fullmatch(name) or ".." in name:
        raise ValueError("invalid audio name")
    try:
        start_val = float(start_sec)
        dur_val = float(duration_sec)
    except (TypeError, ValueError):
        raise ValueError("invalid trim timing")
    if not math.isfinite(start_val) or start_val < 0 or start_val > 600:
        raise ValueError("invalid startSec")
    if not math.isfinite(dur_val) or dur_val < 3 or dur_val > 60:
        raise ValueError("invalid durationSec")

    fd = os.open(MEDIA_ROOT / name, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    tmp_dir = tempfile.mkdtemp(prefix="trim-", dir="/tmp")
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size < 12 or info.st_size > MAX_AUDIO_BYTES:
            raise ValueError("invalid audio size or type")
        # Copy via already-opened safe fd into tmp_dir so ffprobe/ffmpeg can seek cleanly.
        ext = os.path.splitext(name)[1].lower() or ".mp3"
        src_path = os.path.join(tmp_dir, "input" + ext)
        out_path = os.path.join(tmp_dir, "trimmed.mp3")
        with os.fdopen(os.dup(fd), "rb") as rf, open(src_path, "wb") as wf:
            shutil.copyfileobj(rf, wf)

        orig_dur = 0.0
        try:
            probe_out = subprocess.check_output(
                [
                    "ffprobe", "-v", "error", "-show_entries", "format=duration",
                    "-of", "default=noprint_wrappers=1:nokey=1", src_path,
                ],
                stdin=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                timeout=10,
            ).decode("utf-8", "replace").strip()
            parsed_dur = float(probe_out)
            if math.isfinite(parsed_dur) and parsed_dur > 0:
                orig_dur = parsed_dur
        except Exception:
            orig_dur = 0.0

        if orig_dur > 0 and start_val >= orig_dur - 1.0:
            start_val = 0.0
        actual_dur = dur_val
        if orig_dur > 0:
            actual_dur = min(dur_val, max(1.0, orig_dur - start_val))

        filters = []
        if actual_dur >= 2.5:
            fade_out_start = max(0.2, actual_dur - 0.8)
            filters.append(f"afade=t=in:st=0:d=0.15,afade=t=out:st={fade_out_start:.3f}:d=0.8")
        cmd = [
            "ffmpeg", "-v", "error", "-nostdin", "-threads", "1", "-y",
            "-ss", f"{start_val:.3f}", "-i", src_path,
            "-t", f"{actual_dur:.3f}", "-vn",
        ]
        if filters:
            cmd.extend(["-af", ",".join(filters)])
        cmd.extend(["-ar", "44100", "-ac", "2", "-b:a", "128k", "-f", "mp3", out_path])
        subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=25, check=True)
        with open(out_path, "rb") as out_f:
            mp3_bytes = out_f.read(MAX_AUDIO_BYTES + 1)
        if len(mp3_bytes) < 256 or len(mp3_bytes) > MAX_AUDIO_BYTES:
            raise ValueError("invalid trimmed mp3 output")
        return mp3_bytes, round(actual_dur, 2)
    finally:
        os.close(fd)
        shutil.rmtree(tmp_dir, ignore_errors=True)


class Handler(BaseHTTPRequestHandler):
    server_version = "media-check"

    def setup(self):
        super().setup()
        self.connection.settimeout(25)

    def log_message(self, *_args):
        pass

    def reply(self, status, value):
        body = json.dumps(value, separators=(",", ":")).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(body)

    def reply_bytes(self, status, data, content_type="application/octet-stream", extra_headers=None):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, str(v))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        self.reply(200 if self.path == "/healthz" else 404, {"ok": self.path == "/healthz"})

    def do_POST(self):
        if self.path not in ("/inspect", "/encode-silk", "/trim-audio"):
            return self.reply(404, {"error": "not_found"})
        if not TOKEN or not hmac.compare_digest(self.headers.get("Authorization", ""), "Bearer " + TOKEN):
            return self.reply(401, {"error": "unauthorized"})
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 4096 or self.headers.get("Transfer-Encoding"):
                return self.reply(400, {"error": "invalid_request"})
            body = json.loads(self.rfile.read(length))
            if not isinstance(body, dict):
                return self.reply(400, {"error": "invalid_request"})
            if self.path == "/trim-audio":
                if not set(body).issubset({"name", "startSec", "durationSec"}) or "name" not in body:
                    return self.reply(400, {"error": "invalid_request"})
                trimmed, dur = trim_audio(
                    body["name"],
                    body.get("startSec", 0.0),
                    body.get("durationSec", 20.0),
                )
                self.reply_bytes(200, trimmed, "audio/mpeg", {"X-Audio-Duration": f"{dur:.2f}"})
                return
            if set(body) != {"name"}:
                return self.reply(400, {"error": "invalid_request"})
            if self.path == "/encode-silk":
                self.reply_bytes(200, encode_silk(body["name"]))
            else:
                self.reply(200, inspect_video(body["name"]))
        except (ValueError, json.JSONDecodeError):
            self.reply(400, {"error": "invalid_request"})
        except (TimeoutError, subprocess.TimeoutExpired):
            self.reply(503, {"error": "inspection_timeout"})
        except (OSError, subprocess.CalledProcessError):
            self.reply(503, {"error": "media_unavailable"})


if __name__ == "__main__":
    if not TOKEN:
        raise SystemExit("ERDAI_MEDIA_CHECK_TOKEN is required")
    # A single request is processed at a time; the socket backlog is bounded.
    HTTPServer.request_queue_size = 4
    HTTPServer(("0.0.0.0", 8091), Handler).serve_forever()
