#!/usr/bin/env python3
"""Idempotent sync script for MUSE chibi avatar animations & state assets.

Pulls curated 9-persona Q-version assets from Google Drive (via rclone) or a local
source directory into the local asset cache, then maps and syncs each persona's
state slots into ErDai's avatar data directory (`media/avatars/<persona>/states/`)
with strict animation-over-static priority.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Dict, List, Optional, Sequence, Tuple

DRIVE_REMOTE = os.environ.get("MUSE_CHIBI_DRIVE_REMOTE", "").strip()
DRIVE_ROOT_FOLDER_ID = os.environ.get("MUSE_CHIBI_DRIVE_FOLDER_ID", "").strip()
DEFAULT_CACHE_DIR = os.environ.get(
    "MUSE_CHIBI_CACHE_DIR",
    str(Path(__file__).resolve().parent.parent / "assets" / "muse-chibi-refined"),
)

CANONICAL_PERSONAS: Tuple[str, ...] = (
    "xiaoman",
    "doubao",
    "dafeiyu",
    "hajimi",
    "cmei",
    "gmei",
    "luna-lab",
    "kmei",
    "aqi",
)

CHARACTER_SLOTS: Tuple[str, ...] = (
    "idle",
    "talking",
    "listening",
    "thinking",
    "working",
    "approval",
    "happy",
    "sleeping",
)
ALL_VALID_SLOTS: Tuple[str, ...] = CHARACTER_SLOTS + ("startup", "wallpaper")

STATIC_EXT_PRIORITY: Dict[str, int] = {
    ".webp": 40,
    ".png": 30,
    ".jpg": 20,
    ".jpeg": 20,
}

ANIM_EXT_PRIORITY: Dict[str, int] = {
    ".webm": 90,
    ".mp4": 80,
    ".mov": 70,
    ".apng": 60,
    ".gif": 50,
}

SUPPORTED_MEDIA_EXTS = set(STATIC_EXT_PRIORITY.keys()) | set(ANIM_EXT_PRIORITY.keys())

SLOT_KEYWORD_RULES: Tuple[Tuple[str, Tuple[str, ...]], ...] = (
    ("startup", ("startup", "splash", "intro", "boot", "waking", "wake", "开机", "启动", "开场")),
    ("wallpaper", ("wallpaper", "backdrop", "bg", "wall", "壁纸", "背景")),
    ("idle", ("idle", "breath", "stand", "home", "cat", "tail", "tea", "待机", "休闲", "呼吸", "默认")),
    ("talking", ("talk", "speak", "voice", "say", "wave", "singing", "making", "挥手", "说话", "开口", "讲话")),
    ("listening", ("listen", "hear", "mic", "phone", "lookback", "waiting", "倾听", "聆听")),
    ("thinking", ("think", "reason", "ponder", "patrol", "sorry", "mistake", "library", "datastream", "connecting", "思考", "推理")),
    ("working", ("work", "tool", "code", "busy", "desk", "pounce", "notes", "guide", "monitors", "办公", "工作", "干活", "工具", "执行")),
    ("approval", ("approv", "confirm", "ask", "alert", "smug", "glasses", "shield", "确认", "批准")),
    ("happy", ("happy", "smile", "cheer", "joy", "coffee", "morning", "snacks", "eating", "fish", "smirk", "levelup", "开心", "点赞", "微笑", "愉快")),
    ("sleeping", ("sleep", "nap", "night", "tired", "late-night", "睡觉", "晚安", "休眠", "困")),
)


def default_data_dir() -> str:
    local_app_data = os.environ.get("LOCALAPPDATA")
    if local_app_data:
        return str(Path(local_app_data) / "ErDai")
    return str(Path.home() / ".local" / "share" / "erdai")


def is_animated_webp(path: Path) -> bool:
    if path.suffix.lower() != ".webp":
        return False
    try:
        with path.open("rb") as fh:
            head = fh.read(512)
        return head.startswith(b"RIFF") and b"WEBP" in head[:16] and (b"ANIM" in head or b"ANMF" in head)
    except OSError:
        return False


def media_kind_and_priority(path: Path) -> Tuple[bool, int]:
    ext = path.suffix.lower()
    if ext in ANIM_EXT_PRIORITY:
        return True, ANIM_EXT_PRIORITY[ext]
    if ext == ".webp" and is_animated_webp(path):
        return True, 45
    return False, STATIC_EXT_PRIORITY.get(ext, 0)


def tokenize_filename(base: str) -> List[str]:
    raw_tokens = re.split(r"[-_.\s/\\]+", base)
    tokens: List[str] = []
    for tok in raw_tokens:
        if not tok:
            continue
        tokens.append(tok)
        stripped = tok.rstrip("0123456789")
        if stripped and stripped != tok:
            tokens.append(stripped)
    return tokens


def matches_keywords(base: str, tokens: Sequence[str], keywords: Sequence[str]) -> bool:
    for kw in keywords:
        is_ascii = all(ord(ch) < 128 for ch in kw)
        if not is_ascii or "-" in kw:
            if kw in base:
                return True
            continue
        for tok in tokens:
            if tok == kw:
                return True
            if len(kw) >= 4 and tok.startswith(kw):
                return True
        if len(kw) >= 5 and kw in base:
            return True
    return False


def infer_slot_from_filename(filename: str) -> Tuple[str, int]:
    """Return (slot, match_tier): 3=exact, 2=scene/keyword, 1=q-version fallback, 0=unmatched."""
    stem = Path(filename).stem.strip().lower()
    if not stem:
        return "", 0
    if stem in ALL_VALID_SLOTS:
        return stem, 3
    tokens = tokenize_filename(stem)
    for slot, keywords in SLOT_KEYWORD_RULES:
        if matches_keywords(stem, tokens, keywords):
            return slot, 2
    if matches_keywords(stem, tokens, ("q-version", "qversion", "anime")):
        return "idle", 1
    return "", 0


def should_skip_relative_path(rel_path: Path) -> bool:
    parts = [p.lower() for p in rel_path.parts[:-1]]
    if any(p in ("真人版", "real", "real-version") for p in parts):
        return True
    name = rel_path.name.lower()
    stem = rel_path.stem.lower()
    ext = rel_path.suffix.lower()
    if ext not in SUPPORTED_MEDIA_EXTS:
        return True
    if "-reference" in stem or stem.endswith("-ref") or "-real-" in stem or stem.endswith("-avatar-512"):
        return True
    if name.endswith(".md") or name.endswith(".json"):
        return True
    return False


@dataclass
class AssetCandidate:
    path: Path
    slot: str
    match_tier: int
    is_animated: bool
    media_priority: int

    def sort_key(self) -> Tuple[int, int, int, int]:
        return (
            1 if self.is_animated else 0,
            1 if self.match_tier >= 2 else 0,
            self.media_priority,
            self.match_tier,
        )


@dataclass
class PersonaSyncReport:
    persona_id: str
    scanned_files: int = 0
    skipped_files: int = 0
    copied_slots: List[str] = field(default_factory=list)
    unchanged_slots: List[str] = field(default_factory=list)
    preserved_anim_slots: List[str] = field(default_factory=list)
    slot_kinds: Dict[str, str] = field(default_factory=dict)  # slot -> "anim" | "static"
    manifest_updated: bool = False

    @property
    def anim_count(self) -> int:
        return sum(1 for s, k in self.slot_kinds.items() if s in CHARACTER_SLOTS and k == "anim")

    @property
    def static_count(self) -> int:
        return sum(1 for s, k in self.slot_kinds.items() if s in CHARACTER_SLOTS and k == "static")


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def pull_from_gdrive(cache_dir: Path, dry_run: bool = False) -> None:
    if not DRIVE_REMOTE or not DRIVE_ROOT_FOLDER_ID:
        raise RuntimeError(
            "MUSE_CHIBI_DRIVE_REMOTE and MUSE_CHIBI_DRIVE_FOLDER_ID must be set when pulling from cloud drive; use --source-dir for offline sync"
        )
    rclone_bin = shutil.which("rclone")
    if not rclone_bin:
        raise RuntimeError("rclone is not installed or not in PATH; use --source-dir for offline sync")
    cache_dir.mkdir(parents=True, exist_ok=True)
    cmd = [
        rclone_bin,
        "copy",
        DRIVE_REMOTE,
        str(cache_dir),
        "--drive-root-folder-id",
        DRIVE_ROOT_FOLDER_ID,
        "--filter",
        "- */真人版/**",
        "--filter",
        "- **/真人版/**",
        "--filter",
        "- *-reference.*",
        "--filter",
        "- *-real-*",
        "--filter",
        "- *-buwan-dangan.md",
        "--filter",
        "- *.md",
        "--filter",
        "- *.json",
    ]
    for pid in CANONICAL_PERSONAS:
        cmd.extend(["--filter", f"+ /{pid}/**"])
    cmd.extend([
        "--filter",
        "- *",
        "--transfers",
        "4",
        "--checkers",
        "8",
    ])
    if dry_run:
        cmd.append("--dry-run")
    proc = subprocess.run(cmd, check=False)
    if proc.returncode != 0:
        raise RuntimeError(f"rclone copy failed with exit code {proc.returncode}")


def collect_best_candidates(persona_source_dir: Path) -> Tuple[Dict[str, AssetCandidate], int, int]:
    best: Dict[str, AssetCandidate] = {}
    scanned = 0
    skipped = 0
    if not persona_source_dir.is_dir():
        return best, scanned, skipped

    for path in sorted(persona_source_dir.rglob("*")):
        if not path.is_file():
            continue
        rel = path.relative_to(persona_source_dir)
        if should_skip_relative_path(rel):
            skipped += 1
            continue
        slot, match_tier = infer_slot_from_filename(path.name)
        if not slot or match_tier == 0:
            skipped += 1
            continue
        scanned += 1
        is_anim, prio = media_kind_and_priority(path)
        if prio <= 0:
            skipped += 1
            continue
        cand = AssetCandidate(
            path=path,
            slot=slot,
            match_tier=match_tier,
            is_animated=is_anim,
            media_priority=prio,
        )
        prev = best.get(slot)
        if prev is None or cand.sort_key() > prev.sort_key():
            best[slot] = cand
    return best, scanned, skipped


def find_existing_slot_files(states_dir: Path, slot: str) -> List[Path]:
    if not states_dir.is_dir():
        return []
    matches: List[Path] = []
    for entry in sorted(states_dir.iterdir()):
        if entry.is_file() and entry.stem.lower() == slot and entry.suffix.lower() in SUPPORTED_MEDIA_EXTS:
            matches.append(entry)
    return matches


def update_manifest_preserving_custom(persona_dir: Path, dry_run: bool) -> bool:
    manifest_path = persona_dir / "manifest.json"
    existing: Dict[str, object] = {}
    if manifest_path.is_file():
        try:
            loaded = json.loads(manifest_path.read_text(encoding="utf-8"))
            if isinstance(loaded, dict):
                existing = loaded
        except (OSError, json.JSONDecodeError):
            existing = {}

    if existing.get("mode") == "states":
        return False

    next_manifest = dict(existing)
    next_manifest["mode"] = "states"
    next_manifest["updatedAtUnix"] = int(time.time())

    if dry_run:
        return True

    persona_dir.mkdir(parents=True, exist_ok=True)
    raw = json.dumps(next_manifest, ensure_ascii=False, indent=2) + "\n"
    fd, tmp_name = tempfile.mkstemp(prefix="manifest-", suffix=".tmp", dir=str(persona_dir))
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(raw)
        os.replace(tmp_name, manifest_path)
    except Exception:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise
    return True


def sync_persona(
    persona_id: str,
    source_root: Path,
    avatars_root: Path,
    dry_run: bool = False,
) -> PersonaSyncReport:
    report = PersonaSyncReport(persona_id=persona_id)
    persona_src = source_root / persona_id
    best_by_slot, scanned, skipped = collect_best_candidates(persona_src)
    report.scanned_files = scanned
    report.skipped_files = skipped

    persona_dir = avatars_root / persona_id
    states_dir = persona_dir / "states"
    if not dry_run and best_by_slot:
        states_dir.mkdir(parents=True, exist_ok=True)

    # Record existing states in target even if source missed some slots.
    if states_dir.is_dir():
        for entry in states_dir.iterdir():
            if entry.is_file() and entry.stem.lower() in CHARACTER_SLOTS and entry.suffix.lower() in SUPPORTED_MEDIA_EXTS:
                is_anim, _ = media_kind_and_priority(entry)
                report.slot_kinds[entry.stem.lower()] = "anim" if is_anim else "static"

    for slot, cand in best_by_slot.items():
        existing_files = find_existing_slot_files(states_dir, slot)
        existing_best_anim = False
        existing_best_prio = -1
        for ef in existing_files:
            e_anim, e_prio = media_kind_and_priority(ef)
            if (1 if e_anim else 0, e_prio) > (1 if existing_best_anim else 0, existing_best_prio):
                existing_best_anim = e_anim
                existing_best_prio = e_prio

        # Rule: Static image NEVER overwrites an existing animation.
        if existing_best_anim and not cand.is_animated:
            report.preserved_anim_slots.append(slot)
            if slot in CHARACTER_SLOTS:
                report.slot_kinds[slot] = "anim"
            continue

        dest_path = states_dir / f"{slot}{cand.path.suffix.lower()}"
        should_copy = False
        if not dest_path.is_file():
            should_copy = True
        elif cand.is_animated and not existing_best_anim:
            should_copy = True
        elif cand.media_priority > existing_best_prio:
            should_copy = True
        elif sha256_file(cand.path) != sha256_file(dest_path):
            should_copy = True

        if should_copy:
            if not dry_run:
                states_dir.mkdir(parents=True, exist_ok=True)
                for old in existing_files:
                    if old != dest_path:
                        old.unlink(missing_ok=True)
                fd, tmp_file = tempfile.mkstemp(prefix=f"{slot}-", suffix=".tmp", dir=str(states_dir))
                os.close(fd)
                try:
                    shutil.copyfile(cand.path, tmp_file)
                    os.replace(tmp_file, dest_path)
                except Exception:
                    try:
                        os.unlink(tmp_file)
                    except OSError:
                        pass
                    raise
            report.copied_slots.append(slot)
        else:
            report.unchanged_slots.append(slot)

        if slot in CHARACTER_SLOTS:
            report.slot_kinds[slot] = "anim" if cand.is_animated else "static"

    has_any_char_state = any(s in CHARACTER_SLOTS for s in report.slot_kinds)
    if has_any_char_state:
        report.manifest_updated = update_manifest_preserving_custom(persona_dir, dry_run=dry_run)

    return report


def sync_all_personas(
    source_root: Path,
    data_dir: Path,
    personas: Sequence[str] = CANONICAL_PERSONAS,
    dry_run: bool = False,
) -> List[PersonaSyncReport]:
    avatars_root = data_dir / "media" / "avatars"
    reports: List[PersonaSyncReport] = []
    for pid in personas:
        reports.append(sync_persona(pid, source_root, avatars_root, dry_run=dry_run))
    return reports


def format_reports(reports: Sequence[PersonaSyncReport], data_dir: Path, source_root: Path, dry_run: bool) -> str:
    lines = [
        f"MUSE Chibi Sync ({'DRY-RUN' if dry_run else 'APPLIED'})",
        f"  source: {source_root}",
        f"  target: {data_dir / 'media' / 'avatars'}",
        "",
    ]
    total_anim = 0
    total_static = 0
    for r in reports:
        total_anim += r.anim_count
        total_static += r.static_count
        slot_desc = ", ".join(
            f"{slot}:{'ANIM' if r.slot_kinds[slot] == 'anim' else 'STATIC'}"
            for slot in CHARACTER_SLOTS
            if slot in r.slot_kinds
        )
        lines.append(
            f"- {r.persona_id:<9} | covered={len(r.slot_kinds)}/8 "
            f"(anim={r.anim_count}, static={r.static_count}) "
            f"| copied={len(r.copied_slots)} unchanged={len(r.unchanged_slots)} preserved_anim={len(r.preserved_anim_slots)} "
            f"| manifest={'updated' if r.manifest_updated else 'kept'}"
        )
        if slot_desc:
            lines.append(f"    slots: {slot_desc}")
    lines.append("")
    lines.append(f"TOTAL across {len(reports)} personas: anim_slots={total_anim}, static_slots={total_static}")
    return "\n".join(lines)


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Sync MUSE 9-persona Q-version animations & static states.")
    parser.add_argument("--cache-dir", default=DEFAULT_CACHE_DIR, help="Local cache dir for rclone download")
    parser.add_argument("--source-dir", default="", help="Use local directory instead of rclone pull")
    parser.add_argument("--data-dir", default=default_data_dir(), help="ErDai data dir (contains media/avatars)")
    parser.add_argument("--personas", nargs="*", default=list(CANONICAL_PERSONAS), help="Target persona IDs")
    parser.add_argument("--dry-run", action="store_true", help="Preview changes without modifying disk")
    parser.add_argument("--json", action="store_true", help="Emit JSON summary")
    args = parser.parse_args(argv)

    source_root = Path(args.source_dir) if args.source_dir else Path(args.cache_dir)
    if not args.source_dir:
        pull_from_gdrive(source_root, dry_run=args.dry_run)

    data_dir = Path(args.data_dir)
    reports = sync_all_personas(
        source_root=source_root,
        data_dir=data_dir,
        personas=args.personas,
        dry_run=args.dry_run,
    )

    if args.json:
        payload = {
            "dryRun": args.dry_run,
            "sourceRoot": str(source_root),
            "targetAvatarsRoot": str(data_dir / "media" / "avatars"),
            "personas": [
                {
                    "personaId": r.persona_id,
                    "animCount": r.anim_count,
                    "staticCount": r.static_count,
                    "coveredSlots": len(r.slot_kinds),
                    "slotKinds": r.slot_kinds,
                    "copiedSlots": r.copied_slots,
                    "unchangedSlots": r.unchanged_slots,
                    "preservedAnimSlots": r.preserved_anim_slots,
                    "manifestUpdated": r.manifest_updated,
                }
                for r in reports
            ],
        }
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(format_reports(reports, data_dir=data_dir, source_root=source_root, dry_run=args.dry_run))
    return 0


if __name__ == "__main__":
    sys.exit(main())
