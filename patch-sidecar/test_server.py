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
