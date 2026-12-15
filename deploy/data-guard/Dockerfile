FROM python:3.12-slim@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016 AS runtime
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 HF_HUB_OFFLINE=1
WORKDIR /opt/guard
COPY requirements.txt .
RUN pip install --no-cache-dir --only-binary=:all: --require-hashes -r requirements.txt
COPY chat.py policy.py detector.py identifiers.py redaction.py secrets_only.py service.py recall.json gunicorn.conf.py ./
USER 65532:65532
# Workers and threads come from GUARD_WORKERS and GUARD_THREADS (gunicorn.conf.py), 1 each by default.
CMD ["gunicorn", "--config=/opt/guard/gunicorn.conf.py", "--bind=0.0.0.0:8443", "--timeout=100", "--worker-tmp-dir=/tmp", "--log-level=critical", "--certfile=/tls/tls.crt", "--keyfile=/tls/tls.key", "--ca-certs=/tls/ca.crt", "--cert-reqs=2", "service:create_app()"]

FROM runtime AS bundled
COPY --from=detector-files /model_q4.onnx /model_q4.onnx_data /tokenizer.json /model/
COPY --from=detector-files /LICENSE /README.md /usr/share/doc/openai-privacy-filter/

# Default build for deployments supplying an external read-only model volume.
FROM runtime AS external
