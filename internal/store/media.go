package store

import "database/sql"

// MediaRef is what is needed to download the file of a message.
type MediaRef struct {
	ChatJID, MsgID, SenderJID, Kind string
	State                           string // see SetMediaState; filled by GetMedia
	FromMe                          bool
	Proto                           []byte
}

// SaveMedia stores the download key of a message's file, replacing an old one
// and giving a file that was unavailable another chance.
func (db *DB) SaveMedia(chatJID, msgID, kind string, proto []byte) error {
	_, err := db.Exec(
		`INSERT INTO media(chat_jid, msg_id, kind, proto) VALUES(?,?,?,?)
		 ON CONFLICT(chat_jid, msg_id) DO UPDATE SET kind = excluded.kind, proto = excluded.proto,
		   state = CASE state WHEN 'gone' THEN '' ELSE state END`,
		chatJID, msgID, kind, proto)
	return err
}

// GetMedia returns sql.ErrNoRows when the message has no stored file key.
func (db *DB) GetMedia(chatJID, msgID string) (MediaRef, error) {
	r := MediaRef{ChatJID: chatJID, MsgID: msgID}
	err := db.QueryRow(
		`SELECT COALESCE(m.sender_jid, ''), m.from_me, d.kind, d.state, d.proto
		 FROM media d JOIN messages m ON m.chat_jid = d.chat_jid AND m.msg_id = d.msg_id
		 WHERE d.chat_jid = ? AND d.msg_id = ?`, chatJID, msgID).Scan(&r.SenderJID, &r.FromMe, &r.Kind, &r.State, &r.Proto)
	return r, err
}

// PendingMedia lists, oldest first, the files sent since a time that were
// neither archived nor given up on. Proto and SenderJID are left empty.
func (db *DB) PendingMedia(since int64) ([]MediaRef, error) {
	rows, err := db.Query(
		`SELECT d.chat_jid, d.msg_id, d.kind FROM media d JOIN messages m USING (chat_jid, msg_id)
		 WHERE d.state = '' AND m.ts >= ? ORDER BY m.ts`, since)
	if err != nil {
		return nil, err
	}
	return scanRefs(rows)
}

func scanRefs(rows *sql.Rows) ([]MediaRef, error) {
	defer rows.Close()
	var out []MediaRef
	for rows.Next() {
		var r MediaRef
		if err := rows.Scan(&r.ChatJID, &r.MsgID, &r.Kind); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetMediaState records the outcome of archiving: saved, gone or skipped.
func (db *DB) SetMediaState(chatJID, msgID, state string) error {
	_, err := db.Exec(`UPDATE media SET state = ? WHERE chat_jid = ? AND msg_id = ?`, state, chatJID, msgID)
	return err
}

// ByNone is the transcription service of an audio not transcribed yet.
const ByNone = ""

// PendingTranscripts lists archived audios whose text came from the service
// done, leaving out the ones that failed too often. The least tried and newest
// come first, so a bad file does not block the others.
func (db *DB) PendingTranscripts(done string, maxAttempts int) ([]MediaRef, error) {
	rows, err := db.Query(
		`SELECT d.chat_jid, d.msg_id, d.kind FROM media d JOIN messages m USING (chat_jid, msg_id)
		 WHERE d.kind = 'áudio' AND d.state = 'saved' AND d.transcript_by = ? AND d.attempts < ?
		 ORDER BY d.attempts, m.ts DESC`, done, maxAttempts)
	if err != nil {
		return nil, err
	}
	return scanRefs(rows)
}

// SetTranscript replaces the text of an audio message with its transcript.
func (db *DB) SetTranscript(chatJID, msgID, text, by string) error {
	if text == "" {
		text = "(sem fala)"
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() // no-op once committed
	if _, err := tx.Exec(`UPDATE messages SET text = ? WHERE chat_jid = ? AND msg_id = ?`, "[áudio] "+text, chatJID, msgID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE media SET transcript_by = ?, attempts = 0 WHERE chat_jid = ? AND msg_id = ?`, by, chatJID, msgID); err != nil {
		return err
	}
	return tx.Commit()
}

// CountAttempt records a failed transcription.
func (db *DB) CountAttempt(chatJID, msgID string) error {
	_, err := db.Exec(`UPDATE media SET attempts = attempts + 1 WHERE chat_jid = ? AND msg_id = ?`, chatJID, msgID)
	return err
}

// TranscriptCounts returns how many audios each service transcribed.
func (db *DB) TranscriptCounts() (map[string]int, error) {
	rows, err := db.Query(`SELECT transcript_by, COUNT(*) FROM media WHERE kind = 'áudio' AND state = 'saved' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var by string
		var n int
		if err := rows.Scan(&by, &n); err != nil {
			return nil, err
		}
		out[by] = n
	}
	return out, rows.Err()
}
