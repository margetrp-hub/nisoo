#!/usr/bin/env python3
"""ErDai Agent secret-free Local <-> Server PRO config inspector, validator, and sync CLI.

Strictly enforces Zero-Secret Guardrails:
- Reads only credential key names (never secret values) from local env files.
- Never reads encrypted cipher columns (agent_memories, agent_runs, platform_connector_state, etc.).
- Scans all exported/validated payloads for plaintext secrets or credential prefixes before writing or transmitting.
"""

from __future__ import annotations

import argparse
import datetime
import json
import os
import re
import sqlite3
import sys
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

PRO_SYNC_CONTRACT_VERSION = "erdai-pro-sync-v1"
EXPECTED_SCHEMA_VERSION = 89

SAFE_INTEGRATION_IDS = (
    "channel_runtime",
    "group_chat_policy",
    "companion_policy",
    "message_policy",
    "content_boundary_policy",
    "memory_policy",
    "grok_policy",
    "image_policy",
    "voice_policy",
    "media_policy",
    "document_policy",
    "search_policy",
    "retrieval_policy",
    "notify_policy",
    "system_env_policy",
    "provider_policy",
)

SECRET_KEY_PATTERN = re.compile(
    r"(secret|token|password|passwd|apikey|api_key|privatekey|private_key|cipher|authorization|cookie|credentialvalue)",
    re.IGNORECASE,
)
SAFE_KEY_SUFFIX_PATTERN = re.compile(
    r"(ref|refs|configured|count|enabled|mode|style|seconds|hours|minutes|length|limit|size|url|base|id|ids|name|names)$",
    re.IGNORECASE,
)
ENV_REF_PATTERN = re.compile(r"^[A-Z][A-Z0-9_]{2,95}$")
SECRET_VALUE_PREFIXES = (
    "sk-",
    "sk-proj-",
    "aiza",
    "ghp_",
    "gho_",
    "github_pat_",
    "xoxb-",
    "xoxp-",
    "bearer ",
    "basic ",
)


def default_local_data_dir() -> Path:
    for env_key in ("NISOO_DATA_DIR", "ERDAI_DATA_DIR"):
        env_dir = os.environ.get(env_key, "").strip()
        if env_dir:
            return Path(env_dir)

    def prefer_nisoo_or_legacy(nisoo_dir: Path, legacy_dir: Path) -> Path:
        if nisoo_dir.exists():
            return nisoo_dir
        if legacy_dir.exists():
            return legacy_dir
        return nisoo_dir

    if sys.platform == "win32":
        local = os.environ.get("LOCALAPPDATA", "").strip()
        if local:
            return prefer_nisoo_or_legacy(Path(local) / "Nisoo", Path(local) / "ErDai")
    if sys.platform == "darwin":
        app_support = Path.home() / "Library" / "Application Support"
        return prefer_nisoo_or_legacy(app_support / "Nisoo", app_support / "ErDai")
    xdg = os.environ.get("XDG_DATA_HOME", "").strip()
    if xdg:
        return prefer_nisoo_or_legacy(Path(xdg) / "nisoo", Path(xdg) / "erdai")
    share = Path.home() / ".local" / "share"
    return prefer_nisoo_or_legacy(share / "nisoo", share / "erdai")


def read_env_key_names(path: Path) -> list[str]:
    """Read ONLY environment variable key names from a .env file; never parse or return values."""
    if not path.is_file():
        return []
    keys: list[str] = []
    seen: set[str] = set()
    for raw_line in path.read_text(encoding="utf-8", errors="ignore").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[7:].strip()
        if "=" not in line:
            continue
        key = line.split("=", 1)[0].strip()
        if key and key not in seen:
            seen.add(key)
            keys.append(key)
    return sorted(keys)


def looks_like_plaintext_secret_value(value: str) -> bool:
    trimmed = value.strip()
    if not trimmed:
        return False
    lower = trimmed.lower()
    return any(lower.startswith(prefix) for prefix in SECRET_VALUE_PREFIXES)


def sanitize_json_tree(value: Any, parent_key: str = "") -> Any:
    """Recursively remove any field that could hold an inline secret while preserving *Ref key names."""
    if isinstance(value, dict):
        out: dict[str, Any] = {}
        for k, v in value.items():
            key_str = str(k)
            if key_str in ("headers", "env", "environment", "environmentOverrides", "extraHeaders") and isinstance(v, dict):
                # Strip inline header/env values; keep only key names mapped to empty/placeholder or *Ref.
                out[key_str] = {}
                continue
            if SECRET_KEY_PATTERN.search(key_str) and not SAFE_KEY_SUFFIX_PATTERN.search(key_str):
                continue
            if isinstance(v, str) and looks_like_plaintext_secret_value(v):
                continue
            out[key_str] = sanitize_json_tree(v, key_str)
        return out
    if isinstance(value, list):
        return [sanitize_json_tree(item, parent_key) for item in value]
    return value


def scan_secrets(value: Any, path: str = "$") -> list[str]:
    """Return paths of suspected plaintext secrets without ever echoing the secret values."""
    findings: list[str] = []
    if isinstance(value, dict):
        for k, v in value.items():
            key_str = str(k)
            child_path = f"{path}.{key_str}"
            if key_str in ("credentialRef", "ttsCredentialRef", "secretRef") and isinstance(v, str):
                trimmed = v.strip()
                if trimmed and not ENV_REF_PATTERN.match(trimmed):
                    findings.append(f"{child_path} (non-env-ref credentialRef)")
            elif key_str == "envHeaderRefs" and isinstance(v, dict):
                for hk, hv in v.items():
                    if isinstance(hv, str):
                        trimmed = hv.strip()
                        if trimmed and not ENV_REF_PATTERN.match(trimmed):
                            findings.append(f"{child_path}.{hk} (non-env-ref envHeaderRef)")
                continue
            elif SECRET_KEY_PATTERN.search(key_str) and not SAFE_KEY_SUFFIX_PATTERN.search(key_str):
                if isinstance(v, str) and v.strip():
                    findings.append(f"{child_path} (secret-like key)")
                elif isinstance(v, dict) and v:
                    findings.append(f"{child_path} (non-empty secret-like map)")
            findings.extend(scan_secrets(v, child_path))
    elif isinstance(value, list):
        for idx, item in enumerate(value):
            findings.extend(scan_secrets(item, f"{path}[{idx}]"))
    elif isinstance(value, str):
        if looks_like_plaintext_secret_value(value):
            findings.append(f"{path} (secret-like token prefix)")
    return findings


def read_desktop_mode_summary(data_dir: Path) -> dict[str, Any]:
    mode_file = data_dir / "desktop-mode.json"
    if not mode_file.is_file():
        return {"present": False, "deploymentMode": "desktop_standalone", "mode": "local"}
    try:
        raw = json.loads(mode_file.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return {"present": True, "parseError": True}
    mode = str(raw.get("mode") or "local").strip().lower()
    remote_url = str(raw.get("remoteUrl") or "").strip()
    deployment_mode = str(raw.get("deploymentMode") or "").strip()
    if not deployment_mode:
        deployment_mode = "server_desktop_pro" if mode == "remote" and remote_url else "desktop_standalone"
    return {
        "present": True,
        "mode": mode,
        "deploymentMode": deployment_mode,
        "remoteUrl": remote_url,
        "quietHoursEnabled": bool(raw.get("quietHoursEnabled", False)),
        "foregroundSenseEnabled": bool(raw.get("foregroundSenseEnabled", False)),
        "startInPetMode": bool(raw.get("startInPetMode", False)),
    }


def open_sqlite_ro(db_path: Path) -> sqlite3.Connection:
    uri = f"file:{db_path.as_posix()}?mode=ro"
    return sqlite3.connect(uri, uri=True, timeout=10)


def inspect_local_dir(data_dir: Path) -> dict[str, Any]:
    db_path = data_dir / "erdai-agent-core.sqlite3"
    report: dict[str, Any] = {
        "dataDir": str(data_dir),
        "exists": data_dir.is_dir(),
        "desktopMode": read_desktop_mode_summary(data_dir),
        "envFiles": {
            "liteSecretsKeys": read_env_key_names(data_dir / "lite-secrets.env"),
            "managedCredentialsKeys": read_env_key_names(data_dir / "managed-credentials.env"),
        },
        "sqlite": {
            "exists": db_path.is_file(),
            "sizeBytes": db_path.stat().st_size if db_path.is_file() else 0,
        },
    }
    if not db_path.is_file():
        return report

    conn = open_sqlite_ro(db_path)
    try:
        cur = conn.cursor()
        schema_version = cur.execute("PRAGMA user_version").fetchone()[0]
        tables = {
            r[0]
            for r in cur.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
        }
        counts: dict[str, int] = {}
        for tbl in (
            "personas",
            "worldbook_entries",
            "provider_connections",
            "model_endpoints",
            "mcp_servers",
            "skills",
            "companion_sessions",
            "companion_messages",
            "relationship_memories",
            "custom_reply_styles",
            "companion_persona_voices",
        ):
            if tbl in tables:
                counts[tbl] = int(cur.execute(f"SELECT COUNT(*) FROM {tbl}").fetchone()[0])

        providers = []
        if "provider_connections" in tables:
            for row in cur.execute(
                "SELECT id, provider, protocol, api_base, credential_ref, enabled FROM provider_connections ORDER BY id"
            ).fetchall():
                providers.append(
                    {
                        "id": row[0],
                        "provider": row[1],
                        "protocol": row[2],
                        "apiBase": row[3],
                        "credentialRef": row[4],
                        "enabled": bool(row[5]),
                    }
                )
        endpoints = []
        if "model_endpoints" in tables:
            for row in cur.execute(
                "SELECT id, provider, model, enabled FROM model_endpoints ORDER BY id"
            ).fetchall():
                endpoints.append(
                    {"id": row[0], "provider": row[1], "model": row[2], "enabled": bool(row[3])}
                )
        personas = []
        if "personas" in tables:
            for row in cur.execute("SELECT id, namespace, name FROM personas ORDER BY id").fetchall():
                personas.append({"id": row[0], "namespace": row[1], "name": row[2]})
        integration_keys = []
        if "integration_settings" in tables:
            integration_keys = [
                r[0] for r in cur.execute("SELECT id FROM integration_settings ORDER BY id").fetchall()
            ]
        report["sqlite"].update(
            {
                "schemaVersion": schema_version,
                "counts": counts,
                "personas": personas,
                "providers": providers,
                "modelEndpoints": endpoints,
                "integrationKeys": integration_keys,
            }
        )
    finally:
        conn.close()
    return report


def export_from_local_sqlite(data_dir: Path) -> dict[str, Any]:
    db_path = data_dir / "erdai-agent-core.sqlite3"
    if not db_path.is_file():
        raise FileNotFoundError(f"SQLite database not found: {db_path}")

    desktop_summary = read_desktop_mode_summary(data_dir)
    conn = open_sqlite_ro(db_path)
    try:
        cur = conn.cursor()
        schema_version = int(cur.execute("PRAGMA user_version").fetchone()[0])
        tables = {
            r[0]
            for r in cur.execute("SELECT name FROM sqlite_master WHERE type='table'").fetchall()
        }

        required_refs: set[str] = set()
        providers = []
        if "provider_connections" in tables:
            for row in cur.execute(
                "SELECT id, provider, protocol, api_base, credential_ref, pricing_url, timeout_seconds, enabled FROM provider_connections ORDER BY id"
            ).fetchall():
                cred_ref = str(row[4] or "").strip()
                if cred_ref and ENV_REF_PATTERN.match(cred_ref):
                    required_refs.add(cred_ref)
                else:
                    cred_ref = ""
                providers.append(
                    {
                        "id": row[0],
                        "provider": row[1],
                        "protocol": row[2],
                        "apiBase": row[3],
                        "credentialRef": cred_ref,
                        "pricingUrl": row[5] or "",
                        "timeoutSeconds": int(row[6] or 120),
                        "enabled": bool(row[7]),
                    }
                )

        endpoints = []
        if "model_endpoints" in tables:
            conn_map: dict[str, str] = {}
            if "model_endpoint_connections" in tables:
                for ep_id, conn_id in cur.execute(
                    "SELECT endpoint_id, connection_id FROM model_endpoint_connections"
                ).fetchall():
                    conn_map[ep_id] = conn_id
            for row in cur.execute(
                "SELECT id, provider, model, enabled, capabilities_json, input_cost_per_million, output_cost_per_million, quality_score, priority, max_context_tokens, execution_kind, adapter_ref FROM model_endpoints ORDER BY id"
            ).fetchall():
                caps = json.loads(row[4] or "[]")
                endpoints.append(
                    {
                        "id": row[0],
                        "provider": row[1],
                        "model": row[2],
                        "connectionId": conn_map.get(row[0], ""),
                        "enabled": bool(row[3]),
                        "capabilities": caps if isinstance(caps, list) else [],
                        "inputCostPerMillion": float(row[5] or 0),
                        "outputCostPerMillion": float(row[6] or 0),
                        "qualityScore": float(row[7] or 0.5),
                        "priority": float(row[8] or 0),
                        "maxContextTokens": int(row[9] or 0),
                        "executionKind": row[10] or "llm",
                        "adapterRef": row[11] or "",
                    }
                )

        runtime_cfg: dict[str, Any] = {}
        if "runtime_config" in tables:
            row = cur.execute(
                "SELECT active_persona_id, persona_injection_enabled, knowledge_injection_enabled, worldbook_injection_enabled, protected_rules, reply_style, max_reply_sentences, max_reply_chars, avoid_repetitive_openers, knowledge_namespace FROM runtime_config WHERE id = 1"
            ).fetchone()
            if row:
                runtime_cfg = {
                    "activePersonaId": row[0],
                    "personaInjectionEnabled": bool(row[1]),
                    "knowledgeInjectionEnabled": bool(row[2]),
                    "worldbookInjectionEnabled": bool(row[3]),
                    "protectedRules": row[4] or "",
                    "replyStyle": row[5] or "",
                    "maxReplySentences": int(row[6] or 2),
                    "maxReplyChars": int(row[7] or 40),
                    "avoidRepetitiveOpeners": bool(row[8]),
                    "knowledgeNamespace": row[9] or "default",
                }

        integrations: dict[str, Any] = {}
        if "integration_settings" in tables:
            placeholders = ",".join("?" for _ in SAFE_INTEGRATION_IDS)
            for row in cur.execute(
                f"SELECT id, config_json FROM integration_settings WHERE id IN ({placeholders}) ORDER BY id",
                SAFE_INTEGRATION_IDS,
            ).fetchall():
                try:
                    parsed = json.loads(row[1] or "{}")
                except ValueError:
                    parsed = {}
                if isinstance(parsed, dict):
                    sanitized = sanitize_json_tree(parsed, row[0])
                    for ref_key in ("credentialRef", "ttsCredentialRef"):
                        ref_val = str(sanitized.get(ref_key) or "").strip()
                        if ref_val and ENV_REF_PATTERN.match(ref_val):
                            required_refs.add(ref_val)
                    integrations[row[0]] = sanitized

        mcp_servers = []
        if "mcp_servers" in tables:
            for row in cur.execute(
                "SELECT id, name, transport, endpoint, command, args_json, tool_prefix, enabled, config_json FROM mcp_servers ORDER BY id"
            ).fetchall():
                try:
                    args = json.loads(row[5] or "[]")
                except ValueError:
                    args = []
                try:
                    cfg = json.loads(row[8] or "{}")
                except ValueError:
                    cfg = {}
                secret_ref = str(cfg.get("secretRef") or "").strip()
                if secret_ref and ENV_REF_PATTERN.match(secret_ref):
                    required_refs.add(secret_ref)
                else:
                    secret_ref = ""
                env_header_refs = {}
                raw_refs = cfg.get("envHeaderRefs")
                if isinstance(raw_refs, dict):
                    for hk, hv in raw_refs.items():
                        hv_str = str(hv or "").strip()
                        if hv_str and ENV_REF_PATTERN.match(hv_str):
                            env_header_refs[str(hk)] = hv_str
                            required_refs.add(hv_str)
                mcp_servers.append(
                    {
                        "id": row[0],
                        "name": row[1],
                        "transport": row[2],
                        "endpoint": row[3],
                        "command": row[4],
                        "args": args if isinstance(args, list) else [],
                        "toolPrefix": row[6],
                        "enabled": bool(row[7]),
                        "secretRef": secret_ref,
                        "envHeaderRefs": env_header_refs,
                    }
                )

        bundle: dict[str, Any] = {
            "contractVersion": PRO_SYNC_CONTRACT_VERSION,
            "exportedAt": datetime.datetime.now(datetime.timezone.utc).isoformat().replace("+00:00", "Z"),
            "source": {
                "edition": "lite",
                "deploymentMode": desktop_summary.get("deploymentMode", "desktop_standalone"),
                "schemaVersion": schema_version,
            },
            "runtimeConfig": runtime_cfg,
            "integrations": integrations,
            "providers": providers,
            "modelEndpoints": endpoints,
            "mcpServers": mcp_servers,
            "requiredCredentialRefs": sorted(required_refs),
        }
    finally:
        conn.close()

    findings = scan_secrets(bundle)
    if findings:
        raise RuntimeError(f"Export aborted by Zero-Secret Guardrail: {findings}")
    return bundle


def http_json(url: str, method: str = "GET", token: str = "", payload: Any = None) -> dict[str, Any]:
    headers = {"Accept": "application/json"}
    if token:
        headers["X-Erdai-Admin-Token"] = token
    data_bytes = None
    if payload is not None:
        headers["Content-Type"] = "application/json"
        data_bytes = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(url, data=data_bytes, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            raw = resp.read().decode("utf-8")
            return json.loads(raw)
    except urllib.error.HTTPError as err:
        body = err.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"HTTP {err.code} from {url}: {body[:400]}") from err


def resolve_token_from_env(env_name: str) -> str:
    name = env_name.strip()
    if not name:
        return ""
    return os.environ.get(name, "").strip()


def write_bundle_secure(out_path: Path, bundle: dict[str, Any]) -> None:
    findings = scan_secrets(bundle)
    if findings:
        raise RuntimeError(f"Refused to write bundle due to Zero-Secret Guardrail: {findings}")
    out_path.parent.mkdir(parents=True, exist_ok=True)
    text = json.dumps(bundle, ensure_ascii=False, indent=2) + "\n"
    out_path.write_text(text, encoding="utf-8")
    try:
        os.chmod(out_path, 0o600)
    except OSError:
        pass


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="ErDai Agent secret-free Local <-> Server PRO config sync CLI")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_inspect = sub.add_parser("inspect-local", help="Read-only metadata inspection of local ErDai directory")
    p_inspect.add_argument("--data-dir", default="", help="Local ErDai data directory (default: %LOCALAPPDATA%\\ErDai)")

    p_export = sub.add_parser("export", help="Export secret-free erdai-pro-sync-v1 bundle")
    p_export.add_argument("--data-dir", default="", help="Export offline from local SQLite directory")
    p_export.add_argument("--base-url", default="", help="Export from running ErDai server/desktop URL")
    p_export.add_argument("--token-env", default="ERDAI_ADMIN_TOKEN", help="Env var holding admin token")
    p_export.add_argument("--out", required=True, help="Output JSON bundle path")

    p_val = sub.add_parser("validate", help="Validate bundle against Zero-Secret Guardrail and optional remote PRO server")
    p_val.add_argument("--file", required=True, help="Input JSON bundle path")
    p_val.add_argument("--base-url", default="", help="Optional ErDai PRO server URL")
    p_val.add_argument("--token-env", default="ERDAI_ADMIN_TOKEN", help="Env var holding admin token")

    p_push = sub.add_parser("push", help="Validate and import secret-free bundle into target PRO server")
    p_push.add_argument("--file", required=True, help="Input JSON bundle path")
    p_push.add_argument("--base-url", required=True, help="Target ErDai server URL")
    p_push.add_argument("--token-env", default="ERDAI_ADMIN_TOKEN", help="Env var holding admin token")
    p_push.add_argument("--dry-run", action="store_true", help="Preview changes without modifying target database")

    p_pull = sub.add_parser("pull", help="Pull secret-free bundle from remote PRO server")
    p_pull.add_argument("--base-url", required=True, help="Source ErDai server URL")
    p_pull.add_argument("--token-env", default="ERDAI_ADMIN_TOKEN", help="Env var holding admin token")
    p_pull.add_argument("--out", required=True, help="Output JSON bundle path")

    args = parser.parse_args(argv)

    if args.cmd == "inspect-local":
        data_dir = Path(args.data_dir) if args.data_dir else default_local_data_dir()
        print(json.dumps(inspect_local_dir(data_dir), ensure_ascii=False, indent=2))
        return 0

    if args.cmd == "export":
        if args.base_url:
            base = args.base_url.rstrip("/")
            token = resolve_token_from_env(args.token_env)
            if not token:
                raise SystemExit(f"Admin token env var {args.token_env!r} is empty")
            resp = http_json(f"{base}/api/v1/pro-sync/export", token=token)
            bundle = resp.get("data", resp)
        else:
            data_dir = Path(args.data_dir) if args.data_dir else default_local_data_dir()
            bundle = export_from_local_sqlite(data_dir)
        write_bundle_secure(Path(args.out), bundle)
        print(json.dumps({"ok": True, "out": args.out, "contractVersion": bundle.get("contractVersion")}, ensure_ascii=False))
        return 0

    if args.cmd == "pull":
        base = args.base_url.rstrip("/")
        token = resolve_token_from_env(args.token_env)
        if not token:
            raise SystemExit(f"Admin token env var {args.token_env!r} is empty")
        health = http_json(f"{base}/healthz")
        resp = http_json(f"{base}/api/v1/pro-sync/export", token=token)
        bundle = resp.get("data", resp)
        write_bundle_secure(Path(args.out), bundle)
        print(json.dumps({"ok": True, "out": args.out, "health": health}, ensure_ascii=False))
        return 0

    if args.cmd == "validate":
        raw = json.loads(Path(args.file).read_text(encoding="utf-8"))
        bundle = raw.get("data", raw) if isinstance(raw, dict) and "contractVersion" not in raw and "data" in raw else raw
        findings = scan_secrets(bundle)
        if findings:
            print(json.dumps({"ok": False, "valid": False, "secretFindings": findings}, ensure_ascii=False, indent=2))
            return 2
        if not args.base_url:
            print(json.dumps({"ok": True, "valid": True, "contractVersion": bundle.get("contractVersion"), "requiredCredentialRefs": bundle.get("requiredCredentialRefs", [])}, ensure_ascii=False, indent=2))
            return 0
        base = args.base_url.rstrip("/")
        token = resolve_token_from_env(args.token_env)
        if not token:
            raise SystemExit(f"Admin token env var {args.token_env!r} is empty")
        health = http_json(f"{base}/healthz")
        val = http_json(f"{base}/api/v1/pro-sync/validate", method="POST", token=token, payload=bundle)
        print(json.dumps({"health": health, "validation": val.get("data", val)}, ensure_ascii=False, indent=2))
        return 0 if val.get("data", val).get("valid", False) else 2

    if args.cmd == "push":
        raw = json.loads(Path(args.file).read_text(encoding="utf-8"))
        bundle = raw.get("data", raw) if isinstance(raw, dict) and "contractVersion" not in raw and "data" in raw else raw
        findings = scan_secrets(bundle)
        if findings:
            raise SystemExit(f"Push aborted by Zero-Secret Guardrail: {findings}")
        base = args.base_url.rstrip("/")
        token = resolve_token_from_env(args.token_env)
        if not token:
            raise SystemExit(f"Admin token env var {args.token_env!r} is empty")
        health = http_json(f"{base}/healthz")
        if not health.get("ok"):
            raise SystemExit("Target /healthz returned not ok")
        payload = {"bundle": bundle, "dryRun": bool(args.dry_run)}
        res = http_json(f"{base}/api/v1/pro-sync/import", method="POST", token=token, payload=payload)
        print(json.dumps({"health": health, "result": res.get("data", res)}, ensure_ascii=False, indent=2))
        return 0

    return 1


if __name__ == "__main__":
    raise SystemExit(main())
