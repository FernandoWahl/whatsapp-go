# Voice transcription: Whisper plus the Antigravity CLI, which needs glibc.
# Sign in once with: docker exec -it whatsapp-transcriber agy login --no-browser
FROM python:3.12-slim
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates && rm -rf /var/lib/apt/lists/*
RUN pip install --no-cache-dir faster-whisper==1.2.1 av==18.1.1
RUN useradd -m app && mkdir -p /models /home/app/.gemini && chown -R app:app /models /home/app/.gemini
USER app
RUN curl -fsSL https://antigravity.google/cli/install.sh | bash
ENV PATH=/home/app/.local/bin:$PATH HF_HOME=/models/hf HF_HUB_DISABLE_XET=1 PYTHONDONTWRITEBYTECODE=1
# Same text as the default model on real voice notes, in half the time.
ENV AGY_MODEL=gemini-4-neon-low
COPY server.py /server.py
EXPOSE 9300
CMD ["python", "/server.py"]
