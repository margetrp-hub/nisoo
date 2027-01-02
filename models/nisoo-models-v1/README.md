---
license: apache-2.0
language:
  - zh
  - en
tags:
  - nisoo
  - companion-ai
  - roleplay
  - gguf
  - onnx
  - qwen3
  - bge
  - macbert
library_name: gguf
---

# Nisoo-Models v1.0

**Nisoo-Models v1.0** is the official companion-AI model suite for **[Nisoo](https://github.com/ohlao/nisoo)** — engineered to preserve maximum per-task accuracy under the hood while exposing **only two clean artifacts** to users (and remaining **100% optional** for API-key users).

## Two-Artifact Design (Zero Clutter)

| Package | What You Download | Hardware | Purpose |
| :--- | :--- | :--- | :--- |
| **`Nisoo-Sense v1`** (Single All-in-One Pack) | `nisoo-sense-v1-pack.tar.gz` (798.9 MB, or single Docker image `nisoo-sense:1.0.0`) | CPU only (`lite` ~294 MB / `full` ~838 MB) | Single-port engine bundling 4 specialized INT8 ONNX experts: Chinese companion embeddings (`100%` OOD pairwise), 4-head intent/emotion router (`94.5%` / `95.6%`), context-aware naturalness/anti-OOC guard (`98.75%` OOD / `0.9892` F1), and optional cross-encoder reranker (`0.9869` OOD ROC-AUC) |
| **`Nisoo-Chat v1`** (Pick ONE by VRAM) | `nisoo-chat-4b-v1-q4_k_m.gguf` (2.33 GB) **or** `nisoo-chat-14b-v1-q4_k_m.gguf` (8.38 GB) | `4B`: 6 GB VRAM / 8 GB+ laptop · `14B`: 12 GB+ VRAM / 16 GB+ Mac | Fully offline, zero-persona-lock companion chat model (`Qwen3` + orthogonal `r=8` SFT + DPO; both `4B` and `14B` achieve **12/12** zero-shot blind pass, `0` persona leak, `0` AI-slop/think leak, `12/12` exact `[thought:...]` switching) |

> Standard Nisoo desktop/mobile users do **not** need to download any local models — paste any LLM API key in Nisoo to start chatting in 30 seconds.

## Quick Start

### 1. Run `Nisoo-Sense v1` (Single Container or Local Python CPU)

```bash
# Single Docker container (replaces separate embedding + sidecar containers)
NISOO_SENSE_KEY="change-me-strong-secret" \
NISOO_SENSE_PROFILE=full \
docker compose -f compose.sense.yml up -d
```

### 2. Run `Nisoo-Chat v1` via Ollama (Pick 4B or 14B)

```bash
# 4B Lite (6 GB VRAM / 8 GB+ unified memory)
ollama create nisoo-chat-4b -f Modelfile.nisoo-chat-4b

# 14B Flagship (12 GB+ VRAM / 16 GB+ unified memory)
ollama create nisoo-chat-14b -f Modelfile.nisoo-chat-14b
```

## Exact Checksums, Benchmarks & Licenses

All base models are Apache-2.0 / MIT (`Qwen/Qwen3-4B`, `Qwen/Qwen3-14B`, `BAAI/bge-base-zh-v1.5`, `BAAI/bge-reranker-v2-m3`, `hfl/chinese-macbert-base`). Full per-artifact SHA-256 digests and OOD benchmarks are tracked in [`manifest.json`](./manifest.json).
