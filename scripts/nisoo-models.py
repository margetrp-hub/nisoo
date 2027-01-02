#!/usr/bin/env python3
"""Nisoo-Models v1.0 跨平台统一管理工具（纯标准库，零额外依赖）。

用法示例：
  python scripts/nisoo-models.py list
  python scripts/nisoo-models.py verify --dir ./models/weights
  python scripts/nisoo-models.py pull --tier sense-lite --base-url https://huggingface.co/<org>/nisoo-models-v1/resolve/main --dir ./models/weights
  python scripts/nisoo-models.py serve-sense --models-dir ./models/weights --profile lite --port 8092
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import secrets
import subprocess
import sys
import tarfile
import urllib.request
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[1]
MANIFEST_PATH = REPO_ROOT / "models" / "nisoo-models-v1" / "manifest.json"
SENSE_SERVER = REPO_ROOT / "patch-sidecar" / "server.py"


def load_manifest() -> dict[str, Any]:
    return json.loads(MANIFEST_PATH.read_text(encoding="utf-8"))


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while chunk := f.read(1 << 20):
            h.update(chunk)
    return h.hexdigest()


def fmt_size(num: int) -> str:
    if num <= 0:
        return "待回填"
    if num >= 1024 ** 3:
        return f"{num / (1024 ** 3):.2f} GB"
    return f"{num / (1024 ** 2):.1f} MB"


def cmd_list(_args: argparse.Namespace) -> int:
    mf = load_manifest()
    print(f"=== {mf['suite']} v{mf['version']} ({mf['license']}) ===")
    print("提示：普通用户无需下载任何本地模型，直接在 Nisoo 填入大模型 API Key 即可使用。\n")
    print("【可选档位】")
    for tid, info in mf["tiers"].items():
        print(f"  - {tid:12s} | {info['label']} -> {', '.join(info['models']) or '(免部署)'}")
    print("\n【模型清单】")
    for m in mf["models"]:
        sha = m.get("sha256", "")
        sha_short = sha[:12] + "..." if len(sha) >= 16 and not sha.startswith("PENDING") else sha
        print(f"  - {m['id']:18s} | {m['format']:11s} | {fmt_size(int(m.get('bytes') or 0)):>8s} | sha256={sha_short} | {m['relativePath']}")
    return 0


def cmd_verify(args: argparse.Namespace) -> int:
    mf = load_manifest()
    root = Path(args.dir).resolve()
    ok = 0
    missing = 0
    mismatch = 0
    for m in mf["models"]:
        rel = m["relativePath"]
        target = root / rel
        want = str(m.get("sha256") or "")
        if not target.exists():
            print(f"[MISSING ] {m['id']:18s} -> {target}")
            missing += 1
            continue
        if not want or want.startswith("PENDING"):
            print(f"[PRESENT ] {m['id']:18s} -> {target} (manifest sha256 pending)")
            ok += 1
            continue
        got = sha256_file(target)
        if got.lower() == want.lower():
            print(f"[OK      ] {m['id']:18s} -> {got[:16]}...")
            ok += 1
        else:
            print(f"[MISMATCH] {m['id']:18s} -> got={got[:16]}... want={want[:16]}...")
            mismatch += 1
    print(f"\n汇总：ok={ok} missing={missing} mismatch={mismatch}")
    return 1 if mismatch > 0 else 0


def cmd_pull(args: argparse.Namespace) -> int:
    mf = load_manifest()
    tier = mf["tiers"].get(args.tier)
    if not tier:
        raise SystemExit(f"未知档位：{args.tier}，可选：{', '.join(mf['tiers'].keys())}")
    wanted_ids = set(tier["models"])
    if not wanted_ids:
        print("api-key-only 档位无需下载任何模型文件，直接在 Nisoo 填写 API Key 即可开聊。")
        return 0
    base_url = args.base_url.rstrip("/")
    out_root = Path(args.dir).resolve()
    out_root.mkdir(parents=True, exist_ok=True)
    for m in mf["models"]:
        if m["id"] not in wanted_ids:
            continue
        rel = m["relativePath"]
        dst = out_root / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        url = f"{base_url}/{rel}"
        print(f"[pull] {m['id']} <- {url}")
        urllib.request.urlretrieve(url, dst)
        want = str(m.get("sha256") or "")
        if want and not want.startswith("PENDING"):
            got = sha256_file(dst)
            if got.lower() != want.lower():
                dst.unlink(missing_ok=True)
                raise SystemExit(f"校验失败：{m['id']} got={got} want={want}")
            print(f"[verified] {m['id']} sha256={got[:16]}...")
    return 0


def cmd_pack_sense(args: argparse.Namespace) -> int:
    """将 4 个高精小模型统一打包为单一对外分发包 nisoo-sense-v1-pack.tar.gz。"""
    src_root = Path(args.dir).resolve()
    out_tar = Path(args.out).resolve()
    out_tar.parent.mkdir(parents=True, exist_ok=True)
    subdirs = ["nisoo-embed-v1", "nisoo-router-v1", "nisoo-guard-v1"]
    if args.profile == "full":
        subdirs.append("nisoo-rerank-v1")
    added = 0
    with tarfile.open(out_tar, "w:gz", compresslevel=1) as tf:
        for sd in subdirs:
            d = src_root / sd
            if not d.exists():
                raise SystemExit(f"缺少子目录：{d}")
            for f in sorted(d.rglob("*")):
                if f.is_file():
                    tf.add(f, arcname=f"{sd}/{f.relative_to(d).as_posix()}")
                    added += 1
        if MANIFEST_PATH.exists():
            tf.add(MANIFEST_PATH, arcname="manifest.json")
            added += 1
    dig = sha256_file(out_tar)
    print(f"[pack-sense] {out_tar} ({fmt_size(out_tar.stat().st_size)}, {added} files) sha256={dig}")
    return 0


def cmd_install_sense(args: argparse.Namespace) -> int:
    """安全解包单一 nisoo-sense-v1-pack.tar.gz 并自动按 manifest.json 校验 SHA-256。"""
    archive = Path(args.archive).resolve()
    dst_root = Path(args.dir).resolve()
    dst_root.mkdir(parents=True, exist_ok=True)
    with tarfile.open(archive, "r:gz") as tf:
        for m in tf.getmembers():
            rel = Path(m.name)
            if rel.is_absolute() or ".." in rel.parts:
                raise SystemExit(f"拒绝不安全压缩路径：{m.name}")
        tf.extractall(dst_root)
    print(f"[install-sense] 已解包至 {dst_root}，开始校验完整性...")
    return cmd_verify(argparse.Namespace(dir=str(dst_root)))


def cmd_serve_sense(args: argparse.Namespace) -> int:
    models_dir = Path(args.models_dir).resolve()
    if not models_dir.exists():
        raise SystemExit(f"模型目录不存在：{models_dir}")
    key = (args.key or os.environ.get("NISOO_SENSE_KEY") or os.environ.get("ERDAI_LOCAL_SEMANTIC_KEY") or "").strip()
    generated = False
    if not key:
        key = "nisoo-local-" + secrets.token_hex(16)
        generated = True
    env = os.environ.copy()
    env["NISOO_SENSE_MODELS_DIR"] = str(models_dir)
    env["NISOO_SENSE_PROFILE"] = args.profile
    env["NISOO_SENSE_HOST"] = args.host
    env["NISOO_SENSE_PORT"] = str(args.port)
    env["NISOO_SENSE_KEY"] = key
    print(f"[nisoo-models] 启动四合一 Nisoo-Sense (profile={args.profile}, http://{args.host}:{args.port})")
    if generated:
        print("[nisoo-models] 已生成本次运行随机访问密钥（请勿外传），可通过环境变量 NISOO_SENSE_KEY 固定。")
    return subprocess.call([sys.executable, str(SENSE_SERVER)], env=env)


def main() -> int:
    p = argparse.ArgumentParser(description="Nisoo-Models v1.0 统一管理工具")
    sub = p.add_subparsers(dest="cmd", required=True)

    sub.add_parser("list", help="列出全部档位与模型清单").set_defaults(func=cmd_list)

    p_ver = sub.add_parser("verify", help="按 manifest.json 校验本地模型 SHA-256")
    p_ver.add_argument("--dir", required=True, help="本地模型根目录")
    p_ver.set_defaults(func=cmd_verify)

    p_pull = sub.add_parser("pull", help="按档位从镜像/Hub 拉取并校验模型")
    p_pull.add_argument("--tier", required=True, help="档位名（sense-lite / sense-full / chat-4b / chat-14b）")
    p_pull.add_argument("--base-url", required=True, help="模型源基础 URL（HuggingFace / ModelScope / 内网源）")
    p_pull.add_argument("--dir", default="./models/weights", help="保存目录")
    p_pull.set_defaults(func=cmd_pull)

    p_pack = sub.add_parser("pack-sense", help="将 4 个专职小模型统一打包成 1 个 nisoo-sense-v1-pack.tar.gz")
    p_pack.add_argument("--dir", required=True, help="源模型根目录")
    p_pack.add_argument("--out", required=True, help="输出单包路径")
    p_pack.add_argument("--profile", choices=["lite", "full"], default="full")
    p_pack.set_defaults(func=cmd_pack_sense)

    p_inst = sub.add_parser("install-sense", help="一键解包单一 Nisoo-Sense 包并自动校验 SHA-256")
    p_inst.add_argument("--archive", required=True, help="nisoo-sense-v1-pack.tar.gz 路径")
    p_inst.add_argument("--dir", default="./models/weights", help="目标安装目录")
    p_inst.set_defaults(func=cmd_install_sense)

    p_srv = sub.add_parser("serve-sense", help="本机一键启动四合一 Nisoo-Sense 引擎")
    p_srv.add_argument("--models-dir", required=True, help="模型根目录")
    p_srv.add_argument("--profile", choices=["auto", "lite", "full"], default="auto")
    p_srv.add_argument("--host", default="127.0.0.1")
    p_srv.add_argument("--port", type=int, default=8092)
    p_srv.add_argument("--key", default="", help="访问密钥（可选，默认读环境变量或随机生成）")
    p_srv.set_defaults(func=cmd_serve_sense)

    args = p.parse_args()
    return int(args.func(args))


if __name__ == "__main__":
    raise SystemExit(main())
