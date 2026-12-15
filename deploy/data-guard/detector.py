"""Classify bounded text locally. Match offsets stay inside this process."""
from collections import Counter
from pathlib import Path
from typing import NamedTuple
import hashlib
import json
import os
import re

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer

# Official OpenAI Privacy Filter Q4 artifacts from revision
# 7ffa9a043d54d1be65afb281eddf0ffbe629385b. The volume must be read-only.
ARTIFACTS = {
    "model_q4.onnx": "8f7dee8b46d096f052b359375dfba5d983cc4d18c44a783bf548615c472f8dea",
    "model_q4.onnx_data": "f30998e28c71c5374cc7e8b7de8f0f83e981592c0c2d652d2ad4928454dbb496",
    "tokenizer.json": "0614fe83cadab421296e664e1f48f4261fa8fef6e03e63bb75c20f38e37d07d3",
}
LABELS = (
    "account_number", "private_address", "private_date", "private_email",
    "private_person", "private_phone", "private_url", "secret",
)
PATTERNS = {
    "payment_card": re.compile(r"(?<!\d)(?:\d[ -]?){12,18}\d(?!\d)"),
    "bank_number": re.compile(r"\b[A-Z]{2}\d{2}(?:[ ]?[A-Z0-9]){11,30}\b", re.I | re.ASCII),
    "id_number": re.compile(r"(?<!\d)\d{3}[- ]\d{2}[- ]\d{4}(?!\d)"),
    "secret": re.compile(r"-----BEGIN (?:[A-Z ]+ )?PRIVATE KEY-----|\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[A-Za-z0-9_-]{10,}"),
}
MAX_TOKENS = 2048
MAX_CHAT_TOKENS = 12288
CHAT_OVERLAP = 256
MAX_BYTES = 65536
MAX_TEXTS = 64
INFERENCE_BATCH_TOKENS = 2048
INFERENCE_BATCH_ROWS = 32


def cpu_threads(cpu_max="/sys/fs/cgroup/cpu.max", unlimited=2, workers=None):
    """One inference thread per whole CPU of the container's cgroup v2 limit,
    shared among gunicorn's worker processes (GUARD_WORKERS).

    The chart sets the limit from dataGuard.cpuLimit, or else from
    dataGuard.cpuRequest, so a larger one gives the detector more threads.
    With no limit, or no cgroup v2 file, it keeps two threads. Each worker
    takes its share, and at least one.
    """
    if workers is None:
        workers = int(os.environ.get("GUARD_WORKERS", "").strip() or "1")
    try:
        quota, period = Path(cpu_max).read_text().split()
        cpus = int(quota) // int(period)
    except (OSError, ValueError, ZeroDivisionError):
        cpus = unlimited
    return max(1, cpus // max(1, workers))


class Match(NamedTuple):
    start: int
    end: int
    category: str


def pattern_matches(text):
    return {Match(m.start(), m.end(), category)
            for category, pattern in PATTERNS.items() for m in pattern.finditer(text)}


class Detector:
    def __init__(self, model_dir):
        ort.disable_telemetry_events()
        root = Path(model_dir)
        for name, digest in ARTIFACTS.items():
            with (root / name).open("rb") as handle:
                if hashlib.file_digest(handle, "sha256").hexdigest() != digest:
                    raise ValueError("invalid detector artifact")
        self.tokenizer = Tokenizer.from_file(str(root / "tokenizer.json"))
        self.tokenizer.no_truncation()
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = cpu_threads()
        opts.inter_op_num_threads = 1
        opts.log_severity_level = 4
        self.model = ort.InferenceSession(
            str(root / "model_q4.onnx"), sess_options=opts, providers=["CPUExecutionProvider"]
        )

    def classify(self, text):
        return Counter(match.category for match in self.inspect([text])[text])

    def inspect(self, texts, *, max_texts=MAX_TEXTS, token_limit=MAX_TOKENS, cache=None, expired=None):
        if not isinstance(texts, list) or not 1 <= len(texts) <= max_texts:
            raise ValueError("batch limit")
        if any(not isinstance(text, str) or len(text.encode("utf-8")) > MAX_BYTES for text in texts):
            raise ValueError("input limit")
        seen = {} if cache is None else cache
        windows = []
        matches = {}
        for text in dict.fromkeys(texts):
            if text in seen:
                continue
            encoding = self.tokenizer.encode(text)
            ids, offsets = encoding.ids, encoding.offsets
            if len(ids) > token_limit or len(ids) != len(offsets):
                raise ValueError("token limit")
            matches[text] = pattern_matches(text)
            stride = MAX_TOKENS - 2 * CHAT_OVERLAP if len(ids) > MAX_TOKENS else MAX_TOKENS
            for start in range(0, len(ids), stride):
                left = max(0, start - CHAT_OVERLAP)
                right = start + stride + CHAT_OVERLAP
                windows.append((text, ids[left:right], offsets[left:right]))
        windows.sort(key=lambda view: len(view[1]), reverse=True)
        index = 0
        while index < len(windows):
            if expired is not None and expired():
                raise TimeoutError("detector time budget")
            width = len(windows[index][1])
            rows = min(INFERENCE_BATCH_ROWS, INFERENCE_BATCH_TOKENS // width)
            batch = windows[index:index + rows]
            labels = self._classify_tokens([ids for _, ids, _ in batch])
            for (text, ids, offsets), row in zip(batch, labels, strict=True):
                for label, (start, end) in zip(row[:len(ids)], offsets, strict=True):
                    if label:
                        if not 0 <= start < end <= len(text):
                            raise ValueError("invalid detector offset")
                        matches[text].add(Match(start, end, LABELS[(int(label) - 1) // 4]))
            index += len(batch)
        seen.update((text, tuple(sorted(found))) for text, found in matches.items())
        return {text: seen[text] for text in texts}

    def _classify_tokens(self, rows):
        width = len(rows[0])
        inputs = np.zeros((len(rows), width), dtype=np.int64)
        mask = np.zeros_like(inputs)
        for index, ids in enumerate(rows):
            inputs[index, :len(ids)] = ids
            mask[index, :len(ids)] = 1
        logits, = self.model.run(["logits"], {"input_ids": inputs, "attention_mask": mask})
        if logits.shape != (len(rows), width, 33) or not np.isfinite(logits).all():
            raise ValueError("invalid detector output")
        return logits.argmax(axis=-1)

    def check(self, texts, *, max_texts=MAX_TEXTS, token_limit=MAX_TOKENS):
        self.validate(texts, max_texts)
        # The destination can join adjacent entries. Inspect both complete
        # forms and also each field without its surrounding context.
        combined = ["".join(texts), " ".join(texts)] if len(texts) > 1 else []
        found = Counter()
        views = combined + texts
        matches = self.inspect(views, max_texts=max_texts + 2, token_limit=token_limit)
        for text in views:
            found.update(match.category for match in matches[text])
        return found

    @staticmethod
    def validate(texts, max_texts):
        if not isinstance(texts, list) or not 1 <= len(texts) <= max_texts:
            raise ValueError("batch limit")
        if any(not isinstance(text, str) for text in texts):
            raise ValueError("invalid text")
        if sum(len(text.encode("utf-8")) for text in texts) > MAX_BYTES:
            raise ValueError("batch limit")

    def check_recall(self, path):
        cases = json.loads(Path(path).read_text())
        categories = {*LABELS, *PATTERNS, None}
        if not isinstance(cases, list):
            raise ValueError("invalid recall corpus")
        coverage = Counter()
        seen = set()
        split_sensitive = False
        for case in cases:
            if not isinstance(case, dict) or set(case) != {"texts", "category"}:
                raise ValueError("invalid recall case")
            category, texts = case["category"], case["texts"]
            if category not in categories or not isinstance(texts, list) or not texts:
                raise ValueError("invalid recall case")
            if any(not isinstance(text, str) or not text.strip() for text in texts):
                raise ValueError("invalid recall text")
            key = "".join(texts).strip().casefold()
            if key in seen:
                raise ValueError("duplicate recall input")
            seen.add(key)
            counts = self.check(texts)
            if category is None:
                if counts:
                    raise RuntimeError("public control failed")
            elif not counts[category]:
                raise RuntimeError("recall gate failed for " + category)
            elif len(texts) > 1 and all(not self.classify(text)[category] for text in texts):
                split_sensitive = True
            coverage[category] += 1
        if not split_sensitive or any(coverage[category] < 2 for category in categories):
            raise ValueError("incomplete recall coverage")
