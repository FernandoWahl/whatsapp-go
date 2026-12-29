# Voice transcription: Whisper plus the Antigravity CLI, which needs glibc.
# Sign in once with: docker exec -it whatsapp-transcriber agy login --no-browser
FROM python:3.12-slim
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates && rm -rf /var/lib/apt/lists/*
RUN pip install --no-cache-dir --only-binary :all: faster-whisper==1.2.1 av==18.1.1
# Owned by root, so agy cannot replace itself with another version. To update, copy
# the url and sha512 from the manifests that antigravity.google/cli/install.sh reads.
RUN set -eu; \
    case "$(dpkg --print-architecture)" in \
      amd64) f=linux-x64/cli_linux_x64; h=3b9749fb83e1b10b22aa168449467d417b216a1dac595d574453f86c7f8022c46004381f9d5bf8898b44dd5bbc6cbacc9abc3c4b338dbcafb02f4962f36bb1f8 ;; \
      arm64) f=linux-arm/cli_linux_arm64; h=e9133262ff02b247489eca683d912334033875cc86e59300fcaa237b84696d7b66de345a69abdec01fa15a7fd4876abbd4d87347f06a8128ff891e89c664984e ;; \
      *) echo "unsupported architecture" >&2; exit 1 ;; \
    esac; \
    curl --proto =https --tlsv1.2 -fsS -o /tmp/agy.tgz "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.5-6320729260687360/$f.tar.gz"; \
    echo "$h  /tmp/agy.tgz" | sha512sum -c -; \
    tar -xzf /tmp/agy.tgz -C /tmp antigravity; \
    install -m 755 /tmp/antigravity /usr/local/bin/agy; \
    rm /tmp/agy.tgz /tmp/antigravity
RUN useradd -m app && mkdir -p /models /home/app/.gemini && chown -R app:app /models /home/app/.gemini
USER app
ENV HF_HOME=/models/hf HF_HUB_DISABLE_XET=1 PYTHONDONTWRITEBYTECODE=1
# Same text as the default model on real voice notes, in half the time.
ENV AGY_MODEL=gemini-4-neon-low
COPY server.py /server.py
EXPOSE 9300
CMD ["python", "/server.py"]
