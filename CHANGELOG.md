# Changelog

Versions follow [semver](https://semver.org). While below 1.0, a new minor
version may change behavior or configuration.

## 0.6.0 - 2026-12-29

- New Backup page: download messages and files as one password-protected file, and
  restore it here or on another computer. Restoring only adds what is missing.
  The file carries neither the WhatsApp session nor passwords or accesses
- Daily copies of the messages, on by default, keeping the last 7. They stay in the
  `data` volume, so they do not replace a downloaded backup
- New tool `send_file`: sends a photo or document from a public address, from its
  content or from a file received in another message
- Scheduled messages: new tools `schedule_message`, `list_scheduled` and
  `cancel_scheduled`, and a page to follow and cancel them
- Chats can be hidden from the AI in the panel: it neither lists, finds, reads nor
  answers them

## 0.5.2 - 2026-12-29

- Ready-made Docker images for Intel/AMD and ARM; `compose.yaml` now downloads the
  image instead of building it

## 0.5.1 - 2026-12-29

- Status updates, channels, communities and their announcement groups no longer
  show in the chat list. Status updates and channels also stay out of the search.
  Nothing is deleted

## 0.5.0 - 2026-12-29

- New tool `get_profile`: photo, about, phone and business details of a person,
  or photo, description, owner and participants of a group
- `search_messages` lists everything since a date when there is no query, and
  `list_chats` can show only the chats whose last message is not yours
- Replies now keep the message they quote, and messages deleted by the sender are
  marked instead of looking current; both show in the panel. Only messages
  received from this version on have this
- `send_message` can quote a message, and the new tool `react_to_message` reacts to one
- Dark theme in the panel: it follows the system, and a button in the menu switches it

## 0.4.4 - 2026-12-29

- Reading or searching page by page no longer skips messages sent in the same
  second; a page may go slightly past its limit
- Edited messages now show their new text. Edits received before this version
  are not recovered

## 0.4.3 - 2026-12-29

Security release; upgrading is recommended.

- Media downloads stop at the size limit whatever size the sender declares
- The consent screen warns when a site has no access yet, and redirect
  addresses with look-alike letters or embedded user names are refused
- `set-password` now also cuts authorized applications and the fixed token, and
  needs no restart. **Applications must be connected again after it**
- Signing out ends every open session
- Strangers guessing passwords no longer lock out a browser that has signed in before
- OAuth: client secrets are checked (`client_secret_post` or `client_secret_basic`),
  and reusing a code or refresh token revokes the tokens that came from it
- Only the 100 latest applications that were never approved are kept
- The Antigravity CLI may no longer run commands, write files or open addresses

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
