package store

import (
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"strings"
)

// Message is one stored WhatsApp text message.
type Message struct {
	ChatJID   string
	MsgID     string
	SenderJID string
	PushName  string
	FromMe    bool
	Timestamp int64
	Text      string
	// The message this one answers, as quoted in it; empty when it is not a reply.
	ReplyTo, ReplyFrom, ReplyText string
	// Filled only when reading.
	Deleted      bool   // by its sender or a group administrator
	Media        string // kind of file that can be downloaded, "" if none
	TranscriptBy string // service that turned the audio into text, "" if none
}

const messageCols = `m.chat_jid, m.msg_id, m.sender_jid, m.push_name, m.from_me, m.ts, m.text, m.reply_to, m.reply_from, m.reply_text, m.deleted,
	COALESCE((SELECT kind FROM media d WHERE d.chat_jid = m.chat_jid AND d.msg_id = m.msg_id), ''),
	COALESCE((SELECT transcript_by FROM media d WHERE d.chat_jid = m.chat_jid AND d.msg_id = m.msg_id), '')`

// SaveMessage stores a message, ignoring duplicates (same chat + id).
func (db *DB) SaveMessage(m Message) error {
	_, err := db.Exec(
		`INSERT OR IGNORE INTO messages(chat_jid, msg_id, sender_jid, push_name, from_me, ts, text, reply_to, reply_from, reply_text)
		 VALUES(?,?,?,?,?,?,?,?,?,?)`,
		m.ChatJID, m.MsgID, m.SenderJID, m.PushName, boolInt(m.FromMe), m.Timestamp, m.Text, m.ReplyTo, m.ReplyFrom, m.ReplyText)
	return err
}

// EditMessage replaces the text of a stored message.
func (db *DB) EditMessage(chatJID, msgID, text string) error {
	_, err := db.Exec(`UPDATE messages SET text = ? WHERE chat_jid = ? AND msg_id = ?`, text, chatJID, msgID)
	return err
}

// MarkDeleted flags a message its sender deleted. The text is kept.
func (db *DB) MarkDeleted(chatJID, msgID string) error {
	_, err := db.Exec(`UPDATE messages SET deleted = 1 WHERE chat_jid = ? AND msg_id = ?`, chatJID, msgID)
	return err
}

// GetMessage returns one stored message, or sql.ErrNoRows.
func (db *DB) GetMessage(chatJID, msgID string) (Message, error) {
	rows, err := db.Query(`SELECT `+messageCols+` FROM messages m WHERE chat_jid = ? AND msg_id = ?`, chatJID, msgID)
	if err != nil {
		return Message{}, err
	}
	msgs, err := scanMessages(rows)
	if err == nil && len(msgs) == 0 {
		err = sql.ErrNoRows
	}
	if err != nil {
		return Message{}, err
	}
	return msgs[0], nil
}

// Filter narrows a search; zero fields do not filter.
type Filter struct {
	ChatJID       string
	After, Before int64    // After is inclusive, Before is exclusive
	Exclude       []string // chats left out
}

// excluded lists Exclude as JSON, for json_each.
func (f Filter) excluded() (string, error) {
	b, err := json.Marshal(append([]string{}, f.Exclude...)) // never null, which would match nothing
	return string(b), err
}

// SearchMessages runs an FTS5 query over message text, newest first. Text that
// is not valid FTS5 syntax ("tudo bem?") is searched as plain words. Like
// GetMessages, it may go past limit to finish the last second. An empty query
// matches every message. Without a chat in f, status updates and channels are
// left out.
func (db *DB) SearchMessages(query string, f Filter, limit int) ([]Message, error) {
	if query == "" {
		return db.listMessages(f, limit)
	}
	msgs, err := db.searchFTS(query, f, limit)
	if err != nil {
		return db.searchFTS(quoteFTS(query), f, limit)
	}
	return msgs, nil
}

// notUpdates leaves out status updates and channels, which are not chats.
const notUpdates = `chat_jid <> 'status@broadcast' AND chat_jid NOT LIKE '%@newsletter'`

// listMessages lists every message, or the ones of the chat in f.
func (db *DB) listMessages(f Filter, limit int) ([]Message, error) {
	skip, err := f.excluded()
	if err != nil {
		return nil, err
	}
	const where = `(?1 = '' AND ` + notUpdates + ` OR chat_jid = ?1) AND ts >= ?2 AND ts < ?3 AND chat_jid NOT IN (SELECT value FROM json_each(?5))`
	rows, err := db.Query(
		`SELECT `+messageCols+`
		 FROM messages m WHERE `+where+` AND ts >= COALESCE(
			(SELECT ts FROM messages WHERE `+where+` ORDER BY ts DESC LIMIT 1 OFFSET ?4), ts)
		 ORDER BY ts DESC, rowid DESC`,
		f.ChatJID, f.After, orMax(f.Before), limit-1, skip)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

func quoteFTS(q string) string {
	words := strings.Fields(q)
	for i, w := range words {
		words[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}

func (db *DB) searchFTS(query string, f Filter, limit int) ([]Message, error) {
	skip, err := f.excluded()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(
		`SELECT `+messageCols+`
		 FROM (SELECT m.rowid AS id, RANK() OVER (ORDER BY m.ts DESC) AS pos
		       FROM messages_fts f JOIN messages m ON m.rowid = f.rowid
		       WHERE messages_fts MATCH ? AND (? = '' AND `+notUpdates+` OR m.chat_jid = ?) AND m.ts >= ? AND m.ts < ?
		         AND m.chat_jid NOT IN (SELECT value FROM json_each(?))) h
		 JOIN messages m ON m.rowid = h.id
		 WHERE h.pos <= ? ORDER BY m.ts DESC, m.rowid DESC`,
		query, f.ChatJID, f.ChatJID, f.After, orMax(f.Before), skip, limit)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

func orMax(ts int64) int64 {
	if ts == 0 {
		return math.MaxInt64
	}
	return ts
}

// GetMessages returns the most recent messages of a chat, newest first. A
// non-zero before keeps only the ones sent before that time. It may go past
// limit to finish the last second: the next page starts before it, so messages
// left out would never be seen.
func (db *DB) GetMessages(chatJID string, before int64, limit int) ([]Message, error) {
	rows, err := db.Query(
		`SELECT `+messageCols+`
		 FROM messages m WHERE chat_jid = ?1 AND ts < ?2 AND ts >= COALESCE(
			(SELECT ts FROM messages WHERE chat_jid = ?1 AND ts < ?2 ORDER BY ts DESC LIMIT 1 OFFSET ?3), ts)
		 ORDER BY ts DESC, rowid DESC`,
		chatJID, orMax(before), limit-1)
	if err != nil {
		return nil, err
	}
	return scanMessages(rows)
}

// MessagesAround returns up to limit messages of a chat at or before ts plus up
// to limit after it, oldest first. ts 0 means the latest ones.
func (db *DB) MessagesAround(chatJID string, ts int64, limit int) (msgs []Message, hasOlder, hasNewer bool, err error) {
	ts = orMax(ts)
	const cols = `SELECT ` + messageCols + ` FROM messages m WHERE chat_jid = ? AND `
	page := func(where string) ([]Message, bool, error) {
		rows, err := db.Query(cols+where, chatJID, ts, limit+1)
		if err != nil {
			return nil, false, err
		}
		out, err := scanMessages(rows)
		if len(out) > limit {
			return out[:limit], true, err
		}
		return out, false, err
	}
	older, hasOlder, err := page(`ts <= ? ORDER BY ts DESC, rowid DESC LIMIT ?`)
	if err != nil {
		return nil, false, false, err
	}
	newer, hasNewer, err := page(`ts > ? ORDER BY ts, rowid LIMIT ?`)
	if err != nil {
		return nil, false, false, err
	}
	slices.Reverse(older)
	return append(older, newer...), hasOlder, hasNewer, nil
}

// SetChatName stores the display name of a group or chat.
func (db *DB) SetChatName(jid, name string) error {
	_, err := db.Exec(
		`INSERT INTO chat_names(jid, name) VALUES(?, ?)
		 ON CONFLICT(jid) DO UPDATE SET name = excluded.name`, jid, name)
	return err
}

// NamedChats lists the chats with a stored name, alphabetically.
func (db *DB) NamedChats() ([]string, error) {
	rows, err := db.Query(`SELECT jid FROM chat_names ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var jid string
		if err := rows.Scan(&jid); err != nil {
			return nil, err
		}
		out = append(out, jid)
	}
	return out, rows.Err()
}

// ChatName returns the stored name of a chat, or "" when unknown.
func (db *DB) ChatName(jid string) (string, error) {
	var name string
	err := db.QueryRow(`SELECT name FROM chat_names WHERE jid = ?`, jid).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}

// Chat is a summary row for the chat list.
type Chat struct {
	ChatJID  string
	LastTS   int64
	LastText string
	Count    int
	Waiting  bool // the last message came from someone else
}

// ListChats lists chats with activity, most recent first.
func (db *DB) ListChats(limit int) ([]Chat, error) {
	rows, err := db.Query(
		`SELECT chat_jid, MAX(ts) last_ts, COUNT(*) n,
		        (SELECT text FROM messages m2 WHERE m2.chat_jid = m.chat_jid ORDER BY ts DESC, rowid DESC LIMIT 1),
		        (SELECT NOT from_me FROM messages m2 WHERE m2.chat_jid = m.chat_jid ORDER BY ts DESC, rowid DESC LIMIT 1)
		 FROM messages m GROUP BY chat_jid ORDER BY last_ts DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		var c Chat
		var last sql.NullString
		if err := rows.Scan(&c.ChatJID, &c.LastTS, &c.Count, &last, &c.Waiting); err != nil {
			return nil, err
		}
		c.LastText = last.String
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanMessages(rows *sql.Rows) ([]Message, error) {
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var fromMe int
		var sender, push, text sql.NullString
		if err := rows.Scan(&m.ChatJID, &m.MsgID, &sender, &push, &fromMe, &m.Timestamp, &text, &m.ReplyTo, &m.ReplyFrom, &m.ReplyText, &m.Deleted, &m.Media, &m.TranscriptBy); err != nil {
			return nil, err
		}
		m.SenderJID, m.PushName, m.Text = sender.String, push.String, text.String
		m.FromMe = fromMe == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

// HasChat reports whether any message of a chat is stored.
func (db *DB) HasChat(jid string) (bool, error) {
	var ok bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE chat_jid = ?)`, jid).Scan(&ok)
	return ok, err
}

// CountMessages returns how many messages are stored.
func (db *DB) CountMessages() (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM messages`).Scan(&n)
	return n, err
}

// CountChats returns how many distinct chats have messages.
func (db *DB) CountChats() (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(DISTINCT chat_jid) FROM messages`).Scan(&n)
	return n, err
}

// LastMessageTS returns the time of the newest message, 0 when there is none.
func (db *DB) LastMessageTS() (int64, error) {
	var ts int64
	err := db.QueryRow(`SELECT COALESCE(MAX(ts), 0) FROM messages`).Scan(&ts)
	return ts, err
}

// GetConfig returns a stored config value.
func (db *DB) GetConfig(key string) (string, bool, error) {
	var v string
	err := db.QueryRow(`SELECT value FROM config WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetConfig stores (upserts) a config value.
func (db *DB) SetConfig(key, value string) error {
	_, err := db.Exec(
		`INSERT INTO config(key, value) VALUES(?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
