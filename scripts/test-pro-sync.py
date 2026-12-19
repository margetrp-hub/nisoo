"""Unit tests for scripts/pro-sync.py secret-free inspection and Zero-Secret Guardrails."""

from __future__ import annotations

import importlib.util
import json
import sqlite3
import tempfile
import unittest
from pathlib import Path

SCRIPT_PATH = Path(__file__).resolve().parent / "pro-sync.py"
spec = importlib.util.spec_from_file_location("pro_sync", SCRIPT_PATH)
assert spec and spec.loader
pro_sync = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pro_sync)


class ProSyncScriptTest(unittest.TestCase):
    def test_scan_secrets_catches_plaintext_tokens_and_allows_env_refs(self):
        clean = {
            "contractVersion": "erdai-pro-sync-v1",
            "providers": [{"id": "p1", "credentialRef": "ERDAI_MODEL_API_KEY"}],
            "mcpServers": [{"id": "m1", "secretRef": "ERDAI_OHLAO_WATCH_MCP_TOKEN"}],
        }
        self.assertEqual(pro_sync.scan_secrets(clean), [])

        dirty = {
            "contractVersion": "erdai-pro-sync-v1",
            "providers": [{"id": "p1", "credentialRef": "sk-live-secret-should-never-pass"}],
            "integrations": {"grok_policy": {"apiKey": "AIzaSyFakeSecret123456"}},
            "mcpServers": [{"id": "m2", "envHeaderRefs": {"Authorization": "raw-bearer-header-secret"}}],
        }
        findings = pro_sync.scan_secrets(dirty)
        self.assertGreaterEqual(len(findings), 3)
        joined = "\n".join(findings)
        self.assertNotIn("sk-live-secret-should-never-pass", joined)
        self.assertNotIn("AIzaSyFakeSecret123456", joined)
        self.assertNotIn("raw-bearer-header-secret", joined)

    def test_inspect_and_export_local_never_reads_env_values(self):
        with tempfile.TemporaryDirectory(prefix="erdai-pro-sync-test-") as tmp:
            root = Path(tmp)
            (root / "lite-secrets.env").write_text(
                "ERDAI_ADMIN_TOKEN=top-secret-value-never-output\nERDAI_MODEL_API_KEY=sk-never-output\n",
                encoding="utf-8",
            )
            (root / "desktop-mode.json").write_text(
                json.dumps({"mode": "remote", "remoteUrl": "https://pro.example.com", "quietHoursEnabled": True}),
                encoding="utf-8",
            )
            db = sqlite3.connect(root / "erdai-agent-core.sqlite3")
            db.execute("PRAGMA user_version = 89")
            db.execute(
                "CREATE TABLE provider_connections (id TEXT PRIMARY KEY, provider TEXT, protocol TEXT, api_base TEXT, credential_ref TEXT, pricing_url TEXT, timeout_seconds INTEGER, enabled INTEGER)"
            )
            db.execute(
                "INSERT INTO provider_connections VALUES ('c1', 'openai', 'openai_chat_completion', 'https://api.example/v1', 'ERDAI_MODEL_API_KEY', '', 120, 1)"
            )
            db.execute(
                "CREATE TABLE model_endpoints (id TEXT PRIMARY KEY, provider TEXT, model TEXT, enabled INTEGER, capabilities_json TEXT, input_cost_per_million REAL, output_cost_per_million REAL, quality_score REAL, priority REAL, max_context_tokens INTEGER, execution_kind TEXT, adapter_ref TEXT)"
            )
            db.execute(
                "INSERT INTO model_endpoints VALUES ('e1', 'openai', 'gpt-4o-mini', 1, '[\"chat\"]', 0, 0, 0.5, 0, 0, 'llm', '')"
            )
            db.execute("CREATE TABLE integration_settings (id TEXT PRIMARY KEY, config_json TEXT)")
            db.execute(
                "INSERT INTO integration_settings VALUES ('grok_policy', '{\"enabled\":true,\"credentialRef\":\"ERDAI_GROK_API_KEY\",\"apiKey\":\"sk-leaked-in-dirty-row\"}')"
            )
            db.commit()
            db.close()

            info = pro_sync.inspect_local_dir(root)
            info_json = json.dumps(info, ensure_ascii=False)
            self.assertNotIn("top-secret-value-never-output", info_json)
            self.assertNotIn("sk-never-output", info_json)
            self.assertEqual(info["envFiles"]["liteSecretsKeys"], ["ERDAI_ADMIN_TOKEN", "ERDAI_MODEL_API_KEY"])
            self.assertEqual(info["desktopMode"]["deploymentMode"], "server_desktop_pro")

            bundle = pro_sync.export_from_local_sqlite(root)
            bundle_json = json.dumps(bundle, ensure_ascii=False)
            self.assertNotIn("sk-leaked-in-dirty-row", bundle_json)
            self.assertEqual(bundle["contractVersion"], "erdai-pro-sync-v1")
            self.assertEqual(bundle["requiredCredentialRefs"], ["ERDAI_GROK_API_KEY", "ERDAI_MODEL_API_KEY"])


if __name__ == "__main__":
    unittest.main()
