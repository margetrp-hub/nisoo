import contextlib
import http.client
import io
import os
import subprocess
import sys
import threading
import unittest
from unittest.mock import Mock, patch

import server


class SidecarAuthTest(unittest.TestCase):
    def test_refuses_start_before_loading_models(self):
        for key in (None, "", " \t "):
            with self.subTest(key=key):
                env = os.environ.copy()
                env.pop("ERDAI_LOCAL_SEMANTIC_KEY", None)
                if key is not None:
                    env["ERDAI_LOCAL_SEMANTIC_KEY"] = key
                result = subprocess.run([sys.executable, "-S", server.__file__], env=env,
                                        capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 1)
                self.assertIn(b"ERDAI_LOCAL_SEMANTIC_KEY is required", result.stderr)
                self.assertNotIn(b"listening", result.stdout)

    def test_http_auth_before_body_and_inference(self):
        router = Mock()
        router.classify.return_value = {"label": "normal"}
        logs = io.StringIO()
        with server.PatchHTTPServer(("127.0.0.1", 0), server.PatchHandler) as httpd, \
                patch.object(server, "ROUTER", router, create=True), \
                patch.object(server, "AUTH_KEY", "test-key"), contextlib.redirect_stderr(logs):
            worker = threading.Thread(target=httpd.serve_forever, kwargs={"poll_interval": 0.05})
            worker.start()
            try:
                def request(path, header, body=b"invalid"):
                    with contextlib.closing(http.client.HTTPConnection(*httpd.server_address, timeout=3)) as conn:
                        conn.request("POST", path, body, {"Authorization": header} if header else {})
                        res = conn.getresponse()
                        self.assertNotIn(b"test-key", res.read())
                        return res.status

                for path in ("/v1/route", "/v1/guard", "/v1/rerank"):
                    for header in (None, "Bearer wrong", "Basic test-key"):
                        self.assertEqual(request(path, header), 401)
                with patch.object(server, "AUTH_KEY", " "):
                    self.assertEqual(request("/v1/route", "Bearer test-key"), 401)
                self.assertEqual(request("/v1/route", "Bearer test-key", b"test-key"), 400)
                router.classify.assert_not_called()
                self.assertEqual(request("/v1/route", "Bearer test-key", b'{"text":"hello"}'), 200)
                router.classify.assert_called_once_with("hello", context="")
                router.classify.side_effect = ValueError("test-key")
                self.assertEqual(request("/v1/route", "Bearer test-key", b'{"text":"hello"}'), 500)
            finally:
                httpd.shutdown()
                worker.join()
        self.assertNotIn("test-key", logs.getvalue())

    def test_patch_sidecar_keep_alive_and_ort_enable_all(self):
        import tempfile
        from pathlib import Path

        router = Mock()
        router.classify.return_value = {"label": "normal", "confidence": 0.99, "scores": {"normal": 0.99}}
        reranker = Mock()
        reranker.rerank.return_value = [{"index": 0, "relevance_score": 0.9}]

        with server.PatchHTTPServer(("127.0.0.1", 0), server.PatchHandler) as httpd, \
                patch.object(server, "ROUTER", router, create=True), \
                patch.object(server, "RERANKER", reranker, create=True), \
                patch.object(server, "AUTH_KEY", "test-key"):
            worker = threading.Thread(target=httpd.serve_forever, kwargs={"poll_interval": 0.05})
            worker.start()
            try:
                with contextlib.closing(http.client.HTTPConnection(*httpd.server_address, timeout=3)) as conn:
                    conn.request("POST", "/v1/route", b'{"text":"hello"}', {"Authorization": "Bearer test-key"})
                    r1 = conn.getresponse()
                    body1 = r1.read()
                    self.assertEqual(r1.status, 200)
                    self.assertEqual(r1.version, 11)
                    self.assertEqual(r1.getheader("Connection"), "keep-alive")
                    sock1 = conn.sock
                    self.assertIsNotNone(sock1)

                    # Second request reuses the exact same underlying TCP socket.
                    conn.request("POST", "/v1/route", b'{"text":"again"}', {"Authorization": "Bearer test-key"})
                    r2 = conn.getresponse()
                    _ = r2.read()
                    self.assertEqual(r2.status, 200)
                    self.assertIs(conn.sock, sock1)
                    self.assertIn(b"normal", body1)

                    # Invalid top_n returns 400 rather than 500.
                    conn.request("POST", "/v1/rerank", b'{"query":"q","documents":["a"],"top_n":"bad"}',
                                 {"Authorization": "Bearer test-key"})
                    r3 = conn.getresponse()
                    _ = r3.read()
                    self.assertEqual(r3.status, 400)
            finally:
                httpd.shutdown()
                worker.join()

        # Verify OnnxModelRunner keeps ORT_ENABLE_ALL even when ERDAI_PATCH_MEM_ARENA=0 (low-mem default).
        recorded_opts = []

        class FakeGraphOpt:
            ORT_ENABLE_BASIC = 1
            ORT_ENABLE_ALL = 99

        class FakeExecMode:
            ORT_SEQUENTIAL = 0

        class FakeSessionOptions:
            def __init__(self):
                self.intra_op_num_threads = 0
                self.inter_op_num_threads = 0
                self.enable_cpu_mem_arena = True
                self.enable_mem_pattern = True
                self.execution_mode = None
                self.graph_optimization_level = None

        class FakeSession:
            def __init__(self, _path, sess_options=None, providers=None):
                recorded_opts.append(sess_options)

            def get_inputs(self):
                return [type("In", (), {"name": "input_ids"})(), type("In", (), {"name": "attention_mask"})()]

            def get_outputs(self):
                return [type("Out", (), {"name": "logits"})()]

        class FakeTok:
            @classmethod
            def from_file(cls, _path):
                return cls()

            def token_to_id(self, _tok):
                return 0

            def enable_truncation(self, max_length=128):
                pass

            def enable_padding(self, pad_id=0, pad_token="[PAD]"):
                pass

        fake_ort = type("FakeORT", (), {
            "SessionOptions": FakeSessionOptions,
            "GraphOptimizationLevel": FakeGraphOpt,
            "ExecutionMode": FakeExecMode,
            "InferenceSession": FakeSession,
        })()

        with tempfile.TemporaryDirectory() as td, \
                patch.dict(os.environ, {"ERDAI_PATCH_MEM_ARENA": "0"}), \
                patch.object(server, "ort", fake_ort, create=True), \
                patch.object(server, "Tokenizer", FakeTok, create=True):
            model_dir = Path(td)
            (model_dir / "config.json").write_text('{"id2label":{"0":"ok"}}', encoding="utf-8")
            (model_dir / "tokenizer.json").write_text("{}", encoding="utf-8")
            runner = server.OnnxModelRunner(model_dir, "model.onnx", max_length=128)
            self.assertEqual(len(recorded_opts), 1)
            self.assertEqual(recorded_opts[0].graph_optimization_level, FakeGraphOpt.ORT_ENABLE_ALL)
            self.assertFalse(recorded_opts[0].enable_cpu_mem_arena)
            self.assertEqual(runner.id2label, {0: "ok"})

    def test_nisoo_sense_embeddings_models_and_lite_profile(self):
        import json
        import tempfile
        from pathlib import Path

        router = Mock()
        router.model_dir = Path("/models/nisoo-router-v1")
        router.onnx_name = "nisoo-router-v1-int8.onnx"
        router.id2label = {0: "chitchat_noise"}
        router.multi_task_heads = {"emotion": {0: "neutral"}}
        guard = Mock()
        guard.model_dir = Path("/models/nisoo-guard-v1")
        guard.onnx_name = "nisoo-guard-v1-int8.onnx"
        guard.id2label = {0: "human_natural"}
        guard.supports_context_pair = True
        embedder = Mock()
        embedder.model_dir = Path("/models/nisoo-embed-v1")
        embedder.onnx_name = "nisoo-embed-v1-int8.onnx"
        embedder.config = {"embedding_dimension": 768}
        embedder.embed.return_value = [[0.5, 0.5], [0.25, 0.75]]

        with server.PatchHTTPServer(("127.0.0.1", 0), server.PatchHandler) as httpd, \
                patch.object(server, "ROUTER", router, create=True), \
                patch.object(server, "HUMAN_GUARD", guard, create=True), \
                patch.object(server, "EMBEDDER", embedder, create=True), \
                patch.object(server, "RERANKER", None, create=True), \
                patch.object(server, "SENSE_PROFILE", "lite", create=True), \
                patch.object(server, "AUTH_KEY", "nisoo-key"):
            worker = threading.Thread(target=httpd.serve_forever, kwargs={"poll_interval": 0.05})
            worker.start()
            try:
                hdr = {"Authorization": "Bearer nisoo-key"}
                with contextlib.closing(http.client.HTTPConnection(*httpd.server_address, timeout=3)) as conn:
                    conn.request("GET", "/healthz", headers=hdr)
                    hz = json.loads(conn.getresponse().read().decode("utf-8"))
                    self.assertEqual(hz["service"], "nisoo-sense")
                    self.assertEqual(hz["profile"], "lite")
                    self.assertEqual(hz["embed_model"], "nisoo-embed-v1")
                    self.assertIn("embed", hz["models"])
                    self.assertNotIn("reranker", hz["models"])

                    conn.request("GET", "/v1/models", headers=hdr)
                    ml = json.loads(conn.getresponse().read().decode("utf-8"))
                    ids = [m["id"] for m in ml["data"]]
                    self.assertIn("nisoo-embed-v1", ids)

                    conn.request("POST", "/v1/embeddings", b'{"input":["hello","world"]}', hdr)
                    r_emb = conn.getresponse()
                    self.assertEqual(r_emb.status, 200)
                    emb_body = json.loads(r_emb.read().decode("utf-8"))
                    self.assertEqual(len(emb_body["data"]), 2)
                    self.assertEqual(emb_body["data"][0]["embedding"], [0.5, 0.5])

                    conn.request("POST", "/v1/rerank", b'{"query":"q","documents":["a"]}', hdr)
                    r_rr = conn.getresponse()
                    _ = r_rr.read()
                    self.assertEqual(r_rr.status, 503)
            finally:
                httpd.shutdown()
                worker.join()

        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            for d, fn in (
                ("erdai-router-v6", "erdai-router-v6-int8.onnx"),
                ("nisoo-router-v1", "nisoo-router-v1-int8.onnx"),
                ("nisoo-embed-v1", "nisoo-embed-v1-int8.onnx"),
            ):
                (root / d).mkdir(parents=True, exist_ok=True)
                (root / d / fn).write_bytes(b"stub")
            r_dir, r_file = server._resolve_router_model(root)
            self.assertEqual((r_dir.name, r_file), ("nisoo-router-v1", "nisoo-router-v1-int8.onnx"))
            e_res = server._resolve_embed_model(root)
            self.assertIsNotNone(e_res)
            self.assertEqual((e_res[0].name, e_res[1]), ("nisoo-embed-v1", "nisoo-embed-v1-int8.onnx"))
            # Single-file unified nisoo-sense-v1 discovery
            (root / "nisoo-sense-v1").mkdir(parents=True, exist_ok=True)
            (root / "nisoo-sense-v1" / "nisoo-sense-v1-int8.onnx").write_bytes(b"stub")
            u_res = server._resolve_unified_sense_model(root)
            self.assertIsNotNone(u_res)
            self.assertEqual((u_res[0].name, u_res[1]), ("nisoo-sense-v1", "nisoo-sense-v1-int8.onnx"))
