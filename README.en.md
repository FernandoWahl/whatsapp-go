<h1 align="center">whatsapp-go</h1>

<p align="center">Your WhatsApp inside your AI: a small self-hosted MCP server that reads, searches and answers messages from claude.ai or any MCP client.</p>

<p align="center">
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="CONTRIBUTING.md">Contributing</a> ·
  <a href="https://github.com/sponsors/FernandoWahl">Sponsor ❤️</a> ·
  <a href="README.md">Português</a>
</p>

![Panel with a sample conversation: a voice note with its waveform and transcript](docs/painel.png)

The panel and the tool descriptions are in Brazilian Portuguese.

## What it does

- **Reads and searches** all the history WhatsApp hands over when pairing, by text or by chat name.
- **Sends messages**, photos and documents, and texts at a set time; and, with the full toolset, creates groups and manages participants.
- **Opens media**: photos, stickers, PDFs and text files.
- **Transcribes voice notes** (Portuguese) on your own server with Whisper. Search covers the text.
- **Web panel** to pair, read conversations and control who has access.
- **Backup from the panel**: daily copies and a password-protected file to download and restore.
- **Built-in sign-in** (OAuth 2.0 with PKCE), with no external service.

It is a single Go program with SQLite. It uses about 30 MB of memory; the optional transcription uses around 600 MB, only while it works.

> [!WARNING]
> This project is not affiliated with WhatsApp or Meta. It connects as a linked device through the unofficial [whatsmeow](https://github.com/tulir/whatsmeow) library. That may go against WhatsApp's terms and get your account banned. Use it at your own risk.

## Install

You need Docker with Compose.

```sh
git clone https://github.com/FernandoWahl/whatsapp-go.git
cd whatsapp-go
docker compose up -d
```

1. Open http://localhost:9200 and create the password. **Do it right away:** whoever opens it first becomes the owner.
2. Under **Pareamento**, scan the QR code with your phone, in *Linked devices*.
3. Wait for the history to download. **Visão geral** shows the progress.

The image is downloaded ready to run, for Intel/AMD and ARM. To update:

```sh
git pull
docker compose pull whatsapp-go
docker compose up -d
```

## Connect to claude.ai

claude.ai must reach the server over the internet, with HTTPS. Put it behind a proxy or tunnel (Caddy, nginx, Cloudflare Tunnel) and set the public address:

```sh
ISSUER=https://wa.example.com docker compose up -d
```

Then add a custom connector in claude.ai with the address `https://wa.example.com/mcp` and sign in with your password. Clients without OAuth can use the token generated under **Visão geral**.

## Transcribe voice notes

```sh
TRANSCRIBER_URL=http://transcriber:9300 docker compose --profile transcription up -d
```

By default audio never leaves your server. An optional mode redoes the text with Google, with better results:

```sh
docker compose exec transcriber agy login --no-browser
```

After signing in, choose **com Google** under **Visão geral**. In that mode **every stored and new voice note goes to Google**, including other people's, and counts against your Antigravity quota.

## MCP tools

| Tool | What it does | Toolset |
|---|---|---|
| `list_chats` | Lists chats, by name, favorites or waiting for a reply | minimal |
| `get_messages` | Reads a chat | minimal |
| `search_messages` | Searches every message, or lists the ones since a date | minimal |
| `get_media` | Opens a photo, PDF or text file | minimal |
| `get_profile` | Shows the photo and details of a person or group | minimal |
| `send_message` | Sends a text message, quoting another if wanted | minimal |
| `send_file` | Sends a photo or document | minimal |
| `schedule_message` | Schedules a text message | minimal |
| `list_scheduled` | Lists the scheduled messages | minimal |
| `cancel_scheduled` | Cancels a scheduled message | minimal |
| `react_to_message` | Reacts to a message with an emoji | minimal |
| `create_group` | Creates a group | full |
| `update_group_participants` | Adds, removes, promotes or demotes participants | full |

Choose the toolset under **Visão geral**.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `ISSUER` | `http://localhost:9200` | Public address of the service |
| `ADDR` | `0.0.0.0:9200` | Where it listens |
| `DB_PATH` | `/data/wa.db` | Database file |
| `TRANSCRIBER_URL` | empty | Transcriber address; empty turns transcription off |
| `WHISPER_MODEL` | `small` | Whisper model (transcriber) |
| `AGY_MODEL` | `gemini-4-neon-low` | Google model (transcriber) |

Forgot the password? Run the command, type the new one and press Enter (it shows on screen). This also ends the sessions and cuts the authorized applications and the fixed token, which must be connected again:

```sh
docker compose exec whatsapp-go /whatsapp-go set-password
```

## Your data

- Everything is in the `data` volume: messages, files and the WhatsApp session. **It is not encrypted on disk**, and whoever has that volume has access to your account. Protect it.
- **Backup:** on the panel's Backup page, download a password-protected file with messages and media, and keep it away from the server. The daily copies stay in the volume itself and hold only messages. Restoring adds what is missing and deletes nothing. The WhatsApp session is not in the file: on a new install, pair again.
- What the AI reads through the connector goes to its provider. To leave a chat out, open it under **Mensagens** and use **Bloquear para a IA**. This hides the chat, not the person: what they write in other groups stays visible.
- WhatsApp deletes files from its servers after a few weeks. So the service keeps the ones from the last 31 days and the new ones: everything from direct chats, only audio and documents from groups.

## Develop

```sh
go test ./...
DB_PATH=./data/wa.db ADDR=127.0.0.1:9200 go run .
```

Reading PDFs needs `poppler` (`brew install poppler` or `apt install poppler-utils`). The code is in `internal/`: `wa` talks to WhatsApp, `store` keeps the data, `mcp` exposes the tools, `backup` copies and restores, `oauth` and `owner` handle access, and `web` and `ui` make the panel.

## Support the project

whatsapp-go is free and made in my spare time. If it is useful to you, consider [sponsoring it on GitHub](https://github.com/sponsors/FernandoWahl). Thank you!

## License

[MIT-0](LICENSE): copy, modify, redistribute and sell it, without asking or giving credit.

That covers the code in this repository. The libraries have their own licenses, and one of them, [libsignal](https://github.com/tulir/libsignal-protocol-go), is GPL 3. Whoever **distributes the compiled program** or the Docker image must comply with the GPL, which includes offering the complete source code. Running it on your own server requires nothing.

The published image carries the licenses in `/usr/share/licenses/whatsapp-go`. The source of each version is at the tag with the same number in this repository, and `go mod vendor` downloads the libraries' source, at the exact versions in `go.sum`.
