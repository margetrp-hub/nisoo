#!/usr/bin/env python3
"""Offline unit tests for scripts/sync-muse-chibi.py."""

import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT_PATH = Path(__file__).resolve().parent / "sync-muse-chibi.py"
spec = importlib.util.spec_from_file_location("sync_muse_chibi", SCRIPT_PATH)
assert spec is not None and spec.loader is not None
mod = importlib.util.module_from_spec(spec)
sys.modules["sync_muse_chibi"] = mod
spec.loader.exec_module(mod)

STATIC_WEBP = b"RIFF\x18\x00\x00\x00WEBPVP8 \x0c\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
ANIM_WEBP = b"RIFF\x24\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x02\x00\x00\x00\x00\x00\x00\x00ANIM\x00\x00\x00\x00"
MP4_BYTES = b"\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"
WEBM_BYTES = b"\x1a\x45\xdf\xa3FAKE-WEBM"
JPG_BYTES = b"\xff\xd8\xff\xe0FAKE-JPG"


def write_bytes(path: Path, data: bytes) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)


class SyncMuseChibiTests(unittest.TestCase):
    def test_7_persona_mapping_skip_real_and_animation_priority(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            src = root / "cache"
            data_dir = root / "erdai-data"

            # Seed existing custom skin in xiaoman manifest to verify preservation.
            xiaoman_manifest = data_dir / "media" / "avatars" / "xiaoman" / "manifest.json"
            xiaoman_manifest.parent.mkdir(parents=True, exist_ok=True)
            xiaoman_manifest.write_text(
                json.dumps({"mode": "builtin", "skin": {"presetId": "muse-pure", "accentColor": "#18181b"}}),
                encoding="utf-8",
            )

            # 1. Populate all 7 personas with representative Q-version files + real-version decoys.
            files = {
                "xiaoman/Q版/xiaoman-scene-home.webp": STATIC_WEBP,
                "xiaoman/Q版/xiaoman-scene-wave.webp": STATIC_WEBP,
                "xiaoman/Q版/xiaoman-scene-patrol.webp": STATIC_WEBP,
                "xiaoman/Q版/xiaoman-scene-desk.webp": STATIC_WEBP,
                "xiaoman/Q版/xiaoman-scene-coffee.webp": STATIC_WEBP,
                "xiaoman/Q版/xiaoman-scene-late-night.webp": STATIC_WEBP,
                "xiaoman/真人版/xiaoman-real-home.webp": STATIC_WEBP,
                "xiaoman/xiaoman-reference.webp": STATIC_WEBP,
                "xiaoman/xiaoman-buwan-dangan.md": b"# doc",
                "doubao/doubao-q-version.jpg": JPG_BYTES,
                "doubao/Q版/doubao-scene-wave.webp": STATIC_WEBP,
                "doubao/Q版/doubao-scene-phone.webp": STATIC_WEBP,
                "doubao/Q版/doubao-scene-sorry.webp": STATIC_WEBP,
                "doubao/Q版/doubao-scene-snacks.webp": STATIC_WEBP,
                "dafeiyu/Q版/dafeiyu-scene-tail.webp": STATIC_WEBP,
                "dafeiyu/Q版/dafeiyu-scene-singing.webp": STATIC_WEBP,
                "dafeiyu/Q版/dafeiyu-scene-mistake.webp": STATIC_WEBP,
                "dafeiyu/Q版/dafeiyu-scene-eating.webp": STATIC_WEBP,
                "hajimi/Q版/hajimi-scene-smug.webp": STATIC_WEBP,
                "hajimi/Q版/hajimi-scene-pounce.webp": STATIC_WEBP,
                "hajimi/Q版/hajimi-scene-nap.webp": STATIC_WEBP,
                "hajimi/Q版/hajimi-scene-fish.webp": STATIC_WEBP,
                "cmei/Q版/cmei-scene-tea.webp": STATIC_WEBP,
                "cmei/Q版/cmei-scene-notes.webp": STATIC_WEBP,
                "cmei/Q版/cmei-scene-library.webp": STATIC_WEBP,
                "cmei/Q版/cmei-scene-glasses.webp": STATIC_WEBP,
                "gmei/Q版/gmei-scene-tea.webp": STATIC_WEBP,
                "gmei/Q版/gmei-scene-smile.webp": STATIC_WEBP,
                "gmei/Q版/gmei-scene-lookback.webp": STATIC_WEBP,
                "gmei/Q版/gmei-scene-guide.webp": STATIC_WEBP,
                "luna-lab/Q版/luna-lab-scene-smirk.webp": STATIC_WEBP,
                "luna-lab/Q版/luna-lab-scene-shield.webp": STATIC_WEBP,
                "luna-lab/Q版/luna-lab-scene-monitors.webp": STATIC_WEBP,
                "luna-lab/Q版/luna-lab-scene-datastream.webp": STATIC_WEBP,
                "kmei/kmei-idle-avatar.mp4": MP4_BYTES,
                "kmei/kmei-waking-avatar.mp4": MP4_BYTES,
                "kmei/kmei-waiting-avatar.mp4": MP4_BYTES,
                "kmei/kmei-connecting-avatar.mp4": MP4_BYTES,
                "kmei/kmei-making-avatar.mp4": MP4_BYTES,
                "kmei/kmei-working-avatar.mp4": MP4_BYTES,
                "kmei/kmei-levelup-avatar.mp4": MP4_BYTES,
                "kmei/kmei-anime.webp": STATIC_WEBP,
                "aqi/aqi-anime.png": b"\x89PNG\r\n\x1a\nSTATIC",
            }
            for rel, payload in files.items():
                write_bytes(src / rel, payload)

            # Dry-run must leave disk untouched except pre-seeded manifest.
            dry_reports = mod.sync_all_personas(src, data_dir, dry_run=True)
            self.assertEqual(len(dry_reports), 9)
            self.assertFalse((data_dir / "media" / "avatars" / "doubao" / "states").exists())

            # First real sync: static images populate states.
            r1 = {r.persona_id: r for r in mod.sync_all_personas(src, data_dir)}
            self.assertEqual(r1["xiaoman"].static_count, 6)
            self.assertEqual(r1["doubao"].slot_kinds["idle"], "static")
            self.assertTrue((data_dir / "media" / "avatars" / "doubao" / "states" / "idle.jpg").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "cmei" / "states" / "approval.webp").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "luna-lab" / "states" / "thinking.webp").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "gmei" / "states" / "listening.webp").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "hajimi" / "states" / "sleeping.webp").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "dafeiyu" / "states" / "talking.webp").is_file())
            self.assertEqual(r1["kmei"].anim_count, 6)
            self.assertEqual(r1["kmei"].slot_kinds["idle"], "anim")
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "idle.mp4").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "startup.mp4").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "listening.mp4").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "thinking.mp4").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "talking.mp4").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "working.mp4").is_file())
            self.assertTrue((data_dir / "media" / "avatars" / "kmei" / "states" / "happy.mp4").is_file())
            self.assertEqual(r1["aqi"].slot_kinds["idle"], "static")
            self.assertTrue((data_dir / "media" / "avatars" / "aqi" / "states" / "idle.png").is_file())

            # Verify custom skin preserved in manifest.
            saved_manifest = json.loads(xiaoman_manifest.read_text(encoding="utf-8"))
            self.assertEqual(saved_manifest["mode"], "states")
            self.assertEqual(saved_manifest["skin"]["presetId"], "muse-pure")

            # Idempotent re-run: zero copies, zero manifest rewrites.
            r2 = {r.persona_id: r for r in mod.sync_all_personas(src, data_dir)}
            for pid, rep in r2.items():
                self.assertEqual(rep.copied_slots, [], f"{pid} should be idempotent")
                self.assertFalse(rep.manifest_updated)

            # 2. Animation uploaded later overrides existing static image and removes old static file.
            write_bytes(src / "doubao/Q版/doubao-scene-wave.mp4", MP4_BYTES)
            write_bytes(src / "xiaoman/Q版/xiaoman-scene-home.webm", WEBM_BYTES)
            write_bytes(src / "gmei/Q版/gmei-scene-tea.webp", ANIM_WEBP)

            r3 = {r.persona_id: r for r in mod.sync_all_personas(src, data_dir)}
            self.assertIn("talking", r3["doubao"].copied_slots)
            self.assertEqual(r3["doubao"].slot_kinds["talking"], "anim")
            self.assertTrue((data_dir / "media" / "avatars" / "doubao" / "states" / "talking.mp4").is_file())
            self.assertFalse((data_dir / "media" / "avatars" / "doubao" / "states" / "talking.webp").exists())

            self.assertEqual(r3["xiaoman"].slot_kinds["idle"], "anim")
            self.assertTrue((data_dir / "media" / "avatars" / "xiaoman" / "states" / "idle.webm").is_file())
            self.assertFalse((data_dir / "media" / "avatars" / "xiaoman" / "states" / "idle.webp").exists())

            self.assertEqual(r3["gmei"].slot_kinds["idle"], "anim")

            # 3. Static image MUST NEVER overwrite an existing animation in states/.
            (src / "doubao/Q版/doubao-scene-wave.mp4").unlink()
            write_bytes(src / "doubao/Q版/doubao-scene-wave.png", b"\x89PNG\r\n\x1a\nSTATIC")
            r4 = {r.persona_id: r for r in mod.sync_all_personas(src, data_dir)}
            self.assertIn("talking", r4["doubao"].preserved_anim_slots)
            self.assertTrue((data_dir / "media" / "avatars" / "doubao" / "states" / "talking.mp4").is_file())
            self.assertFalse((data_dir / "media" / "avatars" / "doubao" / "states" / "talking.png").exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
