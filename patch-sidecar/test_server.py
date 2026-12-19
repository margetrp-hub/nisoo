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
