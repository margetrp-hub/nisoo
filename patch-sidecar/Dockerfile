FROM python:3.12-slim

RUN pip install --no-cache-dir onnxruntime tokenizers numpy \
    && groupadd -g 1000 sidecar \
    && useradd -u 1000 -g 1000 -M -s /sbin/nologin sidecar

WORKDIR /app
COPY server.py /app/server.py

USER 1000:1000
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    OMP_NUM_THREADS=2 \
    NISOO_SENSE_MODELS_DIR=/models \
    NISOO_SENSE_PORT=8092 \
    NISOO_SENSE_PROFILE=auto \
    ERDAI_PATCH_MODELS_DIR=/models \
    ERDAI_PATCH_LISTEN_PORT=8092

EXPOSE 8092
CMD ["python", "/app/server.py"]
