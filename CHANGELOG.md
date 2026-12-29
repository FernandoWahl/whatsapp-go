# Changelog

Versions follow [semver](https://semver.org). While below 1.0, a new minor
version may change behavior or configuration.

## 0.4.2 - 2026-12-29

- The service no longer runs as root. When upgrading, give it the existing data
  once: `docker compose run --rm --user root --entrypoint chown whatsapp-go -R app:app /data`
- The Antigravity CLI is pinned and verified, and can no longer update itself
- Signing out clears the cookie with the same protections it was created with

## 0.4.1 - 2026-12-29

- MIT-0 license: use, copy, change and sell it freely
- Documentation in Portuguese and English, and a Compose file
- CI with tests and SonarQube Cloud analysis

## 0.4.0 - 2026-12-29

First numbered release.

- MCP server with embedded OAuth: list, read, search and send messages, open
  media, create groups and manage their participants
- Web panel: setup, QR pairing, conversations, connector access and settings
- Full-text search over the whole history, including voice note transcripts
- Archive of files before WhatsApp drops them
- Voice note transcription: local Whisper and, if turned on, Google through the
  Antigravity CLI
