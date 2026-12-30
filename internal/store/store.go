// Package store opens the SQLite database and applies the schema.
// One file holds everything: owner credential, OAuth state, and (later)
// the WhatsApp message mirror with its FTS5 index.
package store

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite" // pure-Go driver, driver name "sqlite", FTS5 built in
)

type DB struct{ *sql.DB }

// Open opens (creating if needed) the database at path and migrates it.
func Open(path string) (*DB, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// One connection avoids SQLITE_BUSY on a single-writer embedded DB.
	sdb.SetMaxOpenConns(1)
	if err := migrate(sdb); err != nil {
		sdb.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &DB{sdb}, nil
}

func migrate(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS owner (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  password_hash TEXT NOT NULL,
  created_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_clients (
  client_id          TEXT PRIMARY KEY,
  client_secret_hash TEXT,
  redirect_uris      TEXT NOT NULL,   -- JSON array
  name               TEXT,
  created_at         INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_codes (
  code           TEXT PRIMARY KEY,    -- sha256 hex of the issued code
  client_id      TEXT NOT NULL,
  redirect_uri   TEXT NOT NULL,
  code_challenge TEXT NOT NULL,       -- PKCE S256 challenge
  scope          TEXT NOT NULL,
  expires_at     INTEGER NOT NULL,
  used           INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS oauth_tokens (
  token_hash  TEXT PRIMARY KEY,       -- sha256 hex of the opaque token
  kind        TEXT NOT NULL,          -- access | refresh
  client_id   TEXT NOT NULL,
  scope       TEXT NOT NULL,
  expires_at  INTEGER NOT NULL,
  revoked     INTEGER NOT NULL DEFAULT 0,
  family      TEXT NOT NULL DEFAULT '' -- same for every token descending from one approval
);

CREATE TABLE IF NOT EXISTS config (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- Mirror of WhatsApp messages, for search & reading. Media is a label in text.
CREATE TABLE IF NOT EXISTS messages (
  rowid      INTEGER PRIMARY KEY AUTOINCREMENT,
  chat_jid   TEXT NOT NULL,
  msg_id     TEXT NOT NULL,
  sender_jid TEXT,
  push_name  TEXT,
  from_me    INTEGER NOT NULL,
  ts         INTEGER NOT NULL,
  text       TEXT,
  UNIQUE(chat_jid, msg_id)
);
CREATE INDEX IF NOT EXISTS idx_messages_chat_ts ON messages(chat_jid, ts);
CREATE INDEX IF NOT EXISTS idx_messages_ts ON messages(ts);

-- What is needed to download the file of a media message.
CREATE TABLE IF NOT EXISTS media (
  chat_jid TEXT NOT NULL,
  msg_id   TEXT NOT NULL,
  kind     TEXT NOT NULL,
  proto    BLOB NOT NULL,             -- waE2E.Message with the media part only
  PRIMARY KEY (chat_jid, msg_id)
) WITHOUT ROWID;

-- Names of groups and chats, as WhatsApp reports them.
CREATE TABLE IF NOT EXISTS chat_names (
  jid  TEXT PRIMARY KEY,
  name TEXT NOT NULL
);

-- Chats the owner hid from the AI.
CREATE TABLE IF NOT EXISTS blocked_chats (
  chat_jid TEXT PRIMARY KEY
);

-- Text messages to send later. msg_id is set beforehand, so that trying again
-- cannot deliver twice.
CREATE TABLE IF NOT EXISTS scheduled (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  account  TEXT NOT NULL,             -- number it was scheduled from
  chat_jid TEXT NOT NULL,
  text     TEXT NOT NULL,
  send_at  INTEGER NOT NULL,
  msg_id   TEXT NOT NULL,
  state    TEXT NOT NULL DEFAULT 'pending', -- pending | sent | failed | canceled
  error    TEXT NOT NULL DEFAULT '',
  attempts INTEGER NOT NULL DEFAULT 0
);

-- FTS5 index over message text (external-content table backed by messages).
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts
  USING fts5(text, content='messages', content_rowid='rowid');

-- Keep the index in step. Only the text of a message changes, when it is edited
-- or an audio is transcribed; messages are never deleted.
CREATE TRIGGER IF NOT EXISTS messages_ai AFTER INSERT ON messages BEGIN
  INSERT INTO messages_fts(rowid, text) VALUES (new.rowid, new.text);
END;
CREATE TRIGGER IF NOT EXISTS messages_au AFTER UPDATE OF text ON messages BEGIN
  INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.rowid, old.text);
  INSERT INTO messages_fts(rowid, text) VALUES (new.rowid, new.text);
END;
`
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// Columns added after the table was first released.
	for _, col := range []struct{ table, name, add string }{
		{"media", "state", `ALTER TABLE media ADD COLUMN state TEXT NOT NULL DEFAULT ''`},                 // see SetMediaState
		{"media", "transcript_by", `ALTER TABLE media ADD COLUMN transcript_by TEXT NOT NULL DEFAULT ''`}, // see SetTranscript
		{"media", "attempts", `ALTER TABLE media ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0`},         // failed transcriptions
		{"messages", "reply_to", `ALTER TABLE messages ADD COLUMN reply_to TEXT NOT NULL DEFAULT ''`},     // id of the quoted message
		{"messages", "reply_from", `ALTER TABLE messages ADD COLUMN reply_from TEXT NOT NULL DEFAULT ''`}, // who wrote it
		{"messages", "reply_text", `ALTER TABLE messages ADD COLUMN reply_text TEXT NOT NULL DEFAULT ''`},
		{"messages", "deleted", `ALTER TABLE messages ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0`}, // see MarkDeleted
		{"oauth_tokens", "family", `ALTER TABLE oauth_tokens ADD COLUMN family TEXT NOT NULL DEFAULT ''`},
	} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, col.table, col.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(col.add); err != nil {
				return err
			}
		}
	}
	return nil
}
