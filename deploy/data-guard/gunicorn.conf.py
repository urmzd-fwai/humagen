"""Gunicorn's worker processes and threads, which the deployment sizes.

The chart sets GUARD_WORKERS and GUARD_THREADS from dataGuard.workers and
dataGuard.threads; left out, each is 1. Every worker process loads its own
copy of the model, so a pod's memory grows with its workers, while the
threads of one worker share its model. Gunicorn runs the gthread worker
when threads is more than 1.
"""
import os

MAX_COUNT = 64


def count(name, environ=os.environ):
    """A worker or thread count from the environment: 1 to MAX_COUNT."""
    raw = environ.get(name, "").strip() or "1"
    if not raw.isdigit() or not 1 <= int(raw) <= MAX_COUNT:
        raise ValueError(f"{name} is a whole number from 1 to {MAX_COUNT}")
    return int(raw)


workers = count("GUARD_WORKERS")
threads = count("GUARD_THREADS")
