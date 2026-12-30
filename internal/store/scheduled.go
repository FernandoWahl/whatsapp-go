package store

import "database/sql"

// States of a scheduled message.
const (
	Pending  = "pending"
	Sent     = "sent"
	Failed   = "failed"
	Canceled = "canceled"
)

// Scheduled is a text message to send later.
type Scheduled struct {
	ID                     int64
	Account, ChatJID, Text string
	SendAt                 int64
	MsgID                  string // the one it is sent under
	State, Error           string
	Attempts               int
}

// AddScheduled stores a pending message and returns its id.
func (db *DB) AddScheduled(s Scheduled) (int64, error) {
	res, err := db.Exec(`INSERT INTO scheduled(account, chat_jid, text, send_at, msg_id) VALUES(?,?,?,?,?)`,
		s.Account, s.ChatJID, s.Text, s.SendAt, s.MsgID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListScheduled returns the pending messages, next first, followed by the ones
// due since a time that are done, latest first.
func (db *DB) ListScheduled(since int64) ([]Scheduled, error) {
	return db.scheduled(`WHERE state = 'pending' OR send_at >= ?
		ORDER BY state <> 'pending', CASE state WHEN 'pending' THEN send_at ELSE -send_at END, id`, since)
}

// DueScheduled returns the pending messages whose time has come.
func (db *DB) DueScheduled(now int64) ([]Scheduled, error) {
	return db.scheduled(`WHERE state = 'pending' AND send_at <= ? ORDER BY send_at, id`, now)
}

func (db *DB) scheduled(where string, arg int64) ([]Scheduled, error) {
	rows, err := db.Query(`SELECT id, account, chat_jid, text, send_at, msg_id, state, error, attempts FROM scheduled `+where, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Scheduled
	for rows.Next() {
		var s Scheduled
		if err := rows.Scan(&s.ID, &s.Account, &s.ChatJID, &s.Text, &s.SendAt, &s.MsgID, &s.State, &s.Error, &s.Attempts); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ClaimScheduled counts an attempt to send. It is false when the message is no
// longer pending.
func (db *DB) ClaimScheduled(id int64) (bool, error) {
	return changed(db.Exec(`UPDATE scheduled SET attempts = attempts + 1 WHERE id = ? AND state = 'pending'`, id))
}

// CancelScheduled is false when the message is no longer pending.
func (db *DB) CancelScheduled(id int64) (bool, error) {
	return changed(db.Exec(`UPDATE scheduled SET state = 'canceled' WHERE id = ? AND state = 'pending'`, id))
}

// FinishScheduled records the outcome.
func (db *DB) FinishScheduled(id int64, state, reason string) error {
	_, err := db.Exec(`UPDATE scheduled SET state = ?, error = ? WHERE id = ?`, state, reason, id)
	return err
}

func changed(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
