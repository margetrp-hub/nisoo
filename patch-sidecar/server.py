#!/usr/bin/env python3
"""轻量纯 CPU ONNX Sidecar：提供 erdai-router-v6（多轮+4头多任务）、erdai-reranker-v3、erdai-human-guard-v4（双段上下文感知 4 分类）推理服务，优先加载最新 INT8 量化版并自动向下兼容旧版。"""

from __future__ import annotations

import gc
import hashlib
import hmac
import json
import os
import sys
import threading
import time
from collections import OrderedDict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any


def _softmax(logits: np.ndarray) -> np.ndarray:
    shifted = logits - np.max(logits, axis=-1, keepdims=True)
    exp_v = np.exp(shifted)
    return exp_v / np.sum(exp_v, axis=-1, keepdims=True)


def _sigmoid(x: np.ndarray) -> np.ndarray:
    return 1.0 / (1.0 + np.exp(-np.clip(x, -30.0, 30.0)))


class OnnxModelRunner:
    """封装单个 ONNX 模型与 fast tokenizer 的 CPU 批量推理."""

    def __init__(self, model_dir: Path, onnx_name: str, max_length: int) -> None:
        self.model_dir = model_dir
        self.onnx_name = onnx_name
        self.max_length = max_length
        self._cache_lock = threading.Lock()
        self._rerank_cache: OrderedDict[str, tuple[float, list[dict[str, Any]]]] = OrderedDict()
        self._classify_cache: OrderedDict[str, tuple[float, dict[str, Any]]] = OrderedDict()
        self._max_rerank_docs = int(os.environ.get("ERDAI_RERANK_MAX_DOCS", "12") or "12")
        self._cache_ttl_sec = float(os.environ.get("ERDAI_RERANK_CACHE_TTL_SEC", "60") or "60")
        cfg_path = model_dir / "config.json"
        self.config: dict[str, Any] = json.loads(cfg_path.read_text(encoding="utf-8")) if cfg_path.exists() else {}

        tok_cfg_path = model_dir / "tokenizer_config.json"
        tok_cfg = json.loads(tok_cfg_path.read_text(encoding="utf-8")) if tok_cfg_path.exists() else {}

        self.tokenizer = Tokenizer.from_file(str(model_dir / "tokenizer.json"))
        pad_token = tok_cfg.get("pad_token") or "[PAD]"
        if isinstance(pad_token, dict):
            pad_token = pad_token.get("content") or "[PAD]"
        pad_id = self.tokenizer.token_to_id(pad_token)
        if pad_id is None:
            pad_id = int(self.config.get("pad_token_id", 0))
        self.tokenizer.enable_truncation(max_length=max_length)
        self.tokenizer.enable_padding(pad_id=int(pad_id), pad_token=str(pad_token))

        opts = ort.SessionOptions()
        threads = int(os.environ.get("ERDAI_PATCH_ORT_THREADS", "2") or "2")
        opts.intra_op_num_threads = threads
        opts.inter_op_num_threads = 1
        # Always keep ORT_ENABLE_ALL graph optimizations (attention/LayerNorm/GELU/INT8 fusion);
        # low-mem mode only disables arena preallocation and memory pattern pinning.
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        low_mem = os.environ.get("ERDAI_PATCH_MEM_ARENA", "0").strip() != "1"
        if low_mem:
            opts.enable_cpu_mem_arena = False
            opts.enable_mem_pattern = False
            opts.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
        self.session = ort.InferenceSession(
            str(model_dir / onnx_name),
            sess_options=opts,
            providers=["CPUExecutionProvider"],
        )
        self.input_names = {inp.name for inp in self.session.get_inputs()}
        self.output_names = [out.name for out in self.session.get_outputs()]
        self.output_name = self.output_names[0]

        raw_id2label = self.config.get("id2label") or {}
        self.id2label = {int(k): str(v) for k, v in raw_id2label.items()}
        self.supports_context_pair = bool(self.config.get("supports_context_pair"))
        self.multi_task_heads: dict[str, dict[int, str]] = {}
        raw_mt = self.config.get("multi_task_heads") or {}
        if isinstance(raw_mt, dict):
            for head_name, mapping in raw_mt.items():
                if isinstance(mapping, dict):
                    self.multi_task_heads[str(head_name)] = {int(k): str(v) for k, v in mapping.items()}

    def _run_encodings_multi(self, encs: list[Any]) -> list[np.ndarray]:
        feed = {
            "input_ids": np.array([e.ids for e in encs], dtype=np.int64),
            "attention_mask": np.array([e.attention_mask for e in encs], dtype=np.int64),
        }
        if "token_type_ids" in self.input_names:
            feed["token_type_ids"] = np.array([e.type_ids for e in encs], dtype=np.int64)
        with INFER_SEM:
            return self.session.run(self.output_names, feed)

    def _run_encodings(self, encs: list[Any]) -> np.ndarray:
        return self._run_encodings_multi(encs)[0]

    @staticmethod
    def _decode_probs(logits: np.ndarray, id2label: dict[int, str]) -> tuple[str, float, dict[str, float]]:
        probs = _softmax(logits)[0]
        best_idx = int(np.argmax(probs))
        scores = {}
        for idx, p in enumerate(probs):
            label = id2label.get(idx, f"LABEL_{idx}")
            scores[label] = round(float(p), 6)
        best_label = id2label.get(best_idx, f"LABEL_{best_idx}")
        return best_label, round(float(probs[best_idx]), 6), scores

    def classify(self, text: str, context: str = "") -> dict[str, Any]:
        ctx_clean = str(context or "").strip()
        ttl_sec = self._cache_ttl_sec
        cache_key = ""
        if ttl_sec > 0 and len(text) <= 512 and len(ctx_clean) <= 512:
            h = hashlib.sha256()
            h.update(ctx_clean.encode("utf-8"))
            h.update(b"\x00")
            h.update(text.encode("utf-8"))
            cache_key = h.hexdigest()
            now = time.monotonic()
            with self._cache_lock:
                entry = self._classify_cache.get(cache_key)
                if entry is not None:
                    expires_at, cached = entry
                    if expires_at > now:
                        self._classify_cache.move_to_end(cache_key)
                        return dict(cached)
                    self._classify_cache.pop(cache_key, None)

        if ctx_clean and (self.multi_task_heads or self.supports_context_pair):
            encs = self.tokenizer.encode_batch([(ctx_clean, text)])
        else:
            encs = self.tokenizer.encode_batch([text])
        outputs = self._run_encodings_multi(encs)
        best_label, best_conf, scores = self._decode_probs(outputs[0], self.id2label)
        result: dict[str, Any] = {
            "label": best_label,
            "confidence": best_conf,
            "scores": scores,
        }
        if len(outputs) >= 2 and "emotion" in self.multi_task_heads:
            em_lbl, em_conf, em_scores = self._decode_probs(outputs[1], self.multi_task_heads["emotion"])
            result["emotion"] = em_lbl
            result["emotion_confidence"] = em_conf
            result["emotion_scores"] = em_scores
        if len(outputs) >= 3 and "social" in self.multi_task_heads:
            soc_lbl, soc_conf, soc_scores = self._decode_probs(outputs[2], self.multi_task_heads["social"])
            result["social"] = soc_lbl
            result["social_confidence"] = soc_conf
            result["social_scores"] = soc_scores
        if len(outputs) >= 4 and "memory_worth" in self.multi_task_heads:
            mw_lbl, mw_conf, mw_scores = self._decode_probs(outputs[3], self.multi_task_heads["memory_worth"])
            result["memory_worth"] = mw_lbl
            result["memory_worth_confidence"] = mw_conf
            result["memory_worth_scores"] = mw_scores
        if ttl_sec > 0 and cache_key:
            expires_at = time.monotonic() + ttl_sec
            with self._cache_lock:
                self._classify_cache[cache_key] = (expires_at, dict(result))
                self._classify_cache.move_to_end(cache_key)
                while len(self._classify_cache) > 256:
                    self._classify_cache.popitem(last=False)
        return result

    def rerank(self, query: str, documents: list[str], top_n: int) -> list[dict[str, Any]]:
        if not documents:
            return []
        max_docs = self._max_rerank_docs
        if max_docs > 0 and len(documents) > max_docs:
            documents = documents[:max_docs]
        ttl_sec = self._cache_ttl_sec
        cache_key = ""
        if ttl_sec > 0:
            h = hashlib.sha256()
            h.update(query.encode("utf-8"))
            for doc in documents:
                h.update(b"\x00")
                h.update(doc.encode("utf-8"))
            cache_key = h.hexdigest()
            now = time.monotonic()
            with self._cache_lock:
                entry = self._rerank_cache.get(cache_key)
                if entry is not None:
                    expires_at, cached_results = entry
                    if expires_at > now:
                        self._rerank_cache.move_to_end(cache_key)
                        sliced = cached_results[:top_n] if (top_n > 0 and top_n < len(cached_results)) else cached_results
                        return [{**item} for item in sliced]
                    self._rerank_cache.pop(cache_key, None)

        # Length-sorted batching reduces O(L^2) self-attention padding waste across mixed-length snippets.
        order = sorted(range(len(documents)), key=lambda i: len(documents[i]))
        batch_size = 4
        logits = np.empty(len(documents), dtype=np.float32)
        for start in range(0, len(order), batch_size):
            batch_indices = order[start : start + batch_size]
            pairs = [(query, documents[i]) for i in batch_indices]
            encs = self.tokenizer.encode_batch(pairs)
            batch_logits = self._run_encodings(encs).reshape(-1)
            for pos, orig_idx in enumerate(batch_indices):
                logits[orig_idx] = batch_logits[pos]
        probs = _sigmoid(logits)
        full_results = [
            {"index": idx, "relevance_score": round(float(probs[idx]), 6)}
            for idx in range(len(documents))
        ]
        full_results.sort(key=lambda item: item["relevance_score"], reverse=True)
        if ttl_sec > 0 and cache_key:
            expires_at = time.monotonic() + ttl_sec
            with self._cache_lock:
                self._rerank_cache[cache_key] = (expires_at, [{**item} for item in full_results])
                self._rerank_cache.move_to_end(cache_key)
                while len(self._rerank_cache) > 128:
                    self._rerank_cache.popitem(last=False)
        if top_n > 0 and top_n < len(full_results):
            return full_results[:top_n]
        return full_results


def _resolve_router_model(models_dir: Path) -> tuple[Path, str]:
    env_dir = os.environ.get("ERDAI_ROUTER_MODEL_DIR", "").strip()
    env_file = os.environ.get("ERDAI_ROUTER_ONNX_FILE", "").strip()
    if env_dir:
        candidate_dir = Path(env_dir)
        if not candidate_dir.is_absolute():
            candidate_dir = models_dir / candidate_dir
        if env_file and (candidate_dir / env_file).exists():
            return candidate_dir, env_file
        for onnx_candidate in sorted(candidate_dir.glob("*.onnx")):
            return candidate_dir, onnx_candidate.name
    for dir_name, onnx_name in (
        ("erdai-router-v6", "erdai-router-v6-int8.onnx"),
        ("erdai-router-v6", "erdai-router-v6.onnx"),
        ("erdai-router-v5", "erdai-router-v5-int8.onnx"),
        ("erdai-router-v5", "erdai-router-v5.onnx"),
        ("erdai-router-v4", "erdai-router-v4-int8.onnx"),
        ("erdai-router-v4", "erdai-router-v4.onnx"),
        ("erdai-router-v3", "erdai-router-v3.onnx"),
        ("erdai-router-v2", "erdai-router-v2.onnx"),
    ):
        candidate_dir = models_dir / dir_name
        if (candidate_dir / onnx_name).exists():
            return candidate_dir, onnx_name
    return models_dir / "erdai-router-v2", "erdai-router-v2.onnx"


def _resolve_guard_model(models_dir: Path) -> tuple[Path, str]:
    env_dir = os.environ.get("ERDAI_GUARD_MODEL_DIR", "").strip()
    env_file = os.environ.get("ERDAI_GUARD_ONNX_FILE", "").strip()
    if env_dir:
        candidate_dir = Path(env_dir)
        if not candidate_dir.is_absolute():
            candidate_dir = models_dir / candidate_dir
        if env_file and (candidate_dir / env_file).exists():
            return candidate_dir, env_file
        for onnx_candidate in sorted(candidate_dir.glob("*.onnx")):
            return candidate_dir, onnx_candidate.name
    for dir_name, onnx_name in (
        ("erdai-human-guard-v4", "erdai-human-guard-v4-int8.onnx"),
        ("erdai-human-guard-v4", "erdai-human-guard-v4.onnx"),
        ("erdai-human-guard-v3", "erdai-human-guard-v3-int8.onnx"),
        ("erdai-human-guard-v3", "erdai-human-guard-v3.onnx"),
        ("erdai-human-guard-v2", "erdai-human-guard-v2-int8.onnx"),
        ("erdai-human-guard-v2", "erdai-human-guard-v2.onnx"),
        ("erdai-human-guard-v1", "erdai-human-guard-v1.onnx"),
    ):
        candidate_dir = models_dir / dir_name
        if (candidate_dir / onnx_name).exists():
            return candidate_dir, onnx_name
    return models_dir / "erdai-human-guard-v1", "erdai-human-guard-v1.onnx"


def _resolve_reranker_model(models_dir: Path) -> tuple[Path, str]:
    env_dir = os.environ.get("ERDAI_RERANKER_MODEL_DIR", "").strip()
    env_name = os.environ.get("ERDAI_RERANKER_ONNX_FILE", "").strip()
    if env_dir:
        candidate_dir = Path(env_dir)
        if not candidate_dir.is_absolute():
            candidate_dir = models_dir / candidate_dir
        if env_name and (candidate_dir / env_name).exists():
            return candidate_dir, env_name
        for onnx_candidate in sorted(candidate_dir.glob("*.onnx")):
            return candidate_dir, onnx_candidate.name
    for dir_name, onnx_name in (
        ("erdai-reranker-v3", "erdai-reranker-v3-int8.onnx"),
        ("erdai-reranker-v3", "erdai-reranker-v3.onnx"),
        ("erdai-reranker-v2", "erdai-reranker-v2-int8.onnx"),
        ("erdai-reranker-v2", "erdai-reranker-v2.onnx"),
        ("erdai-reranker-v1", "erdai-reranker-v1-int8.onnx"),
        ("erdai-reranker-v1", "erdai-reranker-v1.onnx"),
    ):
        candidate_dir = models_dir / dir_name
        if env_name and (candidate_dir / env_name).exists():
            return candidate_dir, env_name
        if (candidate_dir / onnx_name).exists():
            return candidate_dir, onnx_name
    return models_dir / "erdai-reranker-v1", "erdai-reranker-v1-int8.onnx"


MODELS_DIR = Path(os.environ.get("ERDAI_PATCH_MODELS_DIR", "/models"))
AUTH_KEY = ""
ROUTER: OnnxModelRunner
RERANKER: OnnxModelRunner
HUMAN_GUARD: OnnxModelRunner
LOW_MEM_MODE = os.environ.get("ERDAI_PATCH_MEM_ARENA", "0").strip() != "1"
INFER_SEM = threading.Semaphore(max(1, int(os.environ.get("ERDAI_PATCH_MAX_CONCURRENCY", "2") or "2")))


class PatchHTTPServer(ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True

    def handle_error(self, request: Any, client_address: Any) -> None:
        _, exc_val, _ = sys.exc_info()
        if isinstance(exc_val, (ConnectionResetError, BrokenPipeError, TimeoutError)):
            return
        super().handle_error(request, client_address)


class PatchHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    timeout = 30

    def log_message(self, format: str, *args: Any) -> None:
        return

    def _send_json(self, code: int, payload: dict[str, Any], force_close: bool = False) -> None:
        raw = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        client_conn = (self.headers.get("Connection") or "").lower()
        should_close = force_close or code >= 500 or "close" in client_conn or self.request_version == "HTTP/1.0"
        self.close_connection = should_close
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        if should_close:
            self.send_header("Connection", "close")
        else:
            self.send_header("Connection", "keep-alive")
        self.end_headers()
        self.wfile.write(raw)
        self.wfile.flush()

    def _drain_small_body(self, max_bytes: int = 65536) -> None:
        if self.headers.get("Transfer-Encoding"):
            return
        try:
            length = int(self.headers.get("Content-Length") or "0")
        except ValueError:
            return
        if 0 < length <= max_bytes:
            try:
                self.rfile.read(length)
            except OSError:
                pass

    def _authorized(self) -> bool:
        values = self.headers.get_all("Authorization", [])
        if not AUTH_KEY.strip() or len(values) != 1:
            return False
        return hmac.compare_digest(values[0].strip().encode("latin-1"), f"Bearer {AUTH_KEY}".encode())

    def _read_json(self) -> dict[str, Any]:
        if self.headers.get("Transfer-Encoding"):
            raise ValueError("chunked transfer encoding not supported")
        length = int(self.headers.get("Content-Length") or "0")
        if length <= 0 or length > 4 * 1024 * 1024:
            raise ValueError("invalid content length")
        body = self.rfile.read(length)
        if len(body) != length:
            raise ValueError("incomplete request body")
        data = json.loads(body.decode("utf-8"))
        if not isinstance(data, dict):
            raise ValueError("json body must be object")
        return data

    def do_GET(self) -> None:
        if self.path == "/healthz":
            if not self.headers.get_all("Authorization"):
                self._send_json(200, {"ok": True})
                return
            if not self._authorized():
                self._send_json(401, {"error": "unauthorized"})
                return
            self._send_json(
                200,
                {
                    "ok": True,
                    "models": ["router", "reranker", "human_guard"],
                    "router_model": ROUTER.model_dir.name,
                    "router_file": ROUTER.onnx_name,
                    "router_labels": sorted(ROUTER.id2label.values()),
                    "router_multi_task": bool(ROUTER.multi_task_heads),
                    "router_heads": sorted(ROUTER.multi_task_heads.keys()),
                    "guard_model": HUMAN_GUARD.model_dir.name,
                    "guard_file": HUMAN_GUARD.onnx_name,
                    "guard_labels": sorted(HUMAN_GUARD.id2label.values()),
                    "guard_context_aware": bool(HUMAN_GUARD.supports_context_pair),
                    "reranker_model": RERANKER.model_dir.name,
                    "reranker_file": RERANKER.onnx_name,
                    "reranker_max_length": RERANKER.max_length,
                    "low_mem": LOW_MEM_MODE,
                },
            )
            return
        self._send_json(404, {"error": "not found"})

    def do_POST(self) -> None:
        if not self._authorized():
            # Drain small unread POST bodies before closing so Winsock/TCP does not emit RST (WinError 10053)
            # before the client reads the 401 response; never parses JSON or invokes models.
            self._drain_small_body()
            self._send_json(401, {"error": "unauthorized"}, force_close=True)
            return
        try:
            body = self._read_json()
        except (ValueError, OSError):
            self._send_json(400, {"error": "invalid request body"}, force_close=True)
            return

        try:
            if self.path == "/v1/route":
                text = str(body.get("text") or "").strip()
                context_text = str(body.get("context") or "").strip()
                if not text:
                    self._send_json(400, {"error": "text is required"})
                    return
                self._send_json(200, ROUTER.classify(text, context=context_text))
                return

            if self.path == "/v1/guard":
                text = str(body.get("text") or "").strip()
                context_text = str(body.get("context") or "").strip()
                if not text:
                    self._send_json(400, {"error": "text is required"})
                    return
                self._send_json(200, HUMAN_GUARD.classify(text, context=context_text))
                return

            if self.path == "/v1/rerank":
                query = str(body.get("query") or "")
                docs = body.get("documents")
                if not isinstance(docs, list):
                    self._send_json(400, {"error": "documents must be a list"})
                    return
                doc_strs = [str(d) for d in docs]
                raw_top_n = body.get("top_n")
                try:
                    top_n = int(raw_top_n) if raw_top_n is not None else len(doc_strs)
                except (TypeError, ValueError):
                    self._send_json(400, {"error": "top_n must be an integer"})
                    return
                if top_n < 0:
                    self._send_json(400, {"error": "top_n must be non-negative"})
                    return
                self._send_json(200, {"results": RERANKER.rerank(query, doc_strs, top_n)})
                return
        except Exception as exc:
            print(f"[patch-sidecar] inference error: {type(exc).__name__}", file=sys.stderr, flush=True)
            self._send_json(500, {"error": "inference error"})
            return

        self._send_json(404, {"error": "not found"})


def main() -> None:
    global AUTH_KEY, ROUTER, RERANKER, HUMAN_GUARD, np, ort, Tokenizer
    AUTH_KEY = os.environ.get("ERDAI_LOCAL_SEMANTIC_KEY", "").strip()
    if not AUTH_KEY:
        raise SystemExit("[patch-sidecar] ERDAI_LOCAL_SEMANTIC_KEY is required")

    # Validate configuration before loading optional native dependencies and weights.
    import numpy as np
    import onnxruntime as ort
    from tokenizers import Tokenizer

    ROUTER_DIR, ROUTER_ONNX = _resolve_router_model(MODELS_DIR)
    ROUTER = OnnxModelRunner(ROUTER_DIR, ROUTER_ONNX, max_length=160)
    RERANKER_DIR, RERANKER_ONNX = _resolve_reranker_model(MODELS_DIR)
    RERANKER = OnnxModelRunner(
        RERANKER_DIR,
        RERANKER_ONNX,
        max_length=int(os.environ.get("ERDAI_RERANK_MAX_LENGTH", "192") or "192"),
    )
    GUARD_DIR, GUARD_ONNX = _resolve_guard_model(MODELS_DIR)
    HUMAN_GUARD = OnnxModelRunner(GUARD_DIR, GUARD_ONNX, max_length=256)
    gc.collect()

    port = int(os.environ.get("ERDAI_PATCH_LISTEN_PORT", "8092") or "8092")
    srv = PatchHTTPServer(("0.0.0.0", port), PatchHandler)
    print(
        f"[patch-sidecar] listening on 0.0.0.0:{port} (router={ROUTER.model_dir.name}/{ROUTER.onnx_name}, guard={HUMAN_GUARD.model_dir.name}/{HUMAN_GUARD.onnx_name}, reranker={RERANKER.model_dir.name}/{RERANKER.onnx_name})",
        flush=True,
    )
    srv.serve_forever()


if __name__ == "__main__":
    main()
