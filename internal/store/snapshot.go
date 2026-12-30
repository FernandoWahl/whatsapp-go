package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

var (
	ErrNotBackup    = errors.New("este arquivo não é um backup válido")
	ErrOtherAccount = errors.New("este backup é de outro número de WhatsApp")
)

// Tables a snapshot carries. The WhatsApp session, the owner's password and the
// accesses given to applications are left out, so a leaked copy opens no door.
var snapshotTables = []struct{ name, copy string }{
	{"messages", `CREATE TABLE messages AS SELECT * FROM live.messages`},
	{"media", `CREATE TABLE media AS SELECT * FROM live.media`},
	{"chat_names", `CREATE TABLE chat_names AS SELECT * FROM live.chat_names`},
	{"blocked_chats", `CREATE TABLE blocked_chats AS SELECT * FROM live.blocked_chats`},
	{"whatsmeow_lid_map", `CREATE TABLE whatsmeow_lid_map AS SELECT * FROM live.whatsmeow_lid_map`},
}

// Snapshot writes a copy of the messages to a new file at path. account is the
// number they belong to, "" when unknown. It reads over a connection of its
// own, so messages keep arriving meanwhile.
func (db *DB) Snapshot(ctx context.Context, path, account string) error {
	var live string
	if err := db.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&live); err != nil {
		return err
	}
	out, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer out.Close()
	out.SetMaxOpenConns(1) // ATTACH belongs to a connection
	if _, err := out.ExecContext(ctx, `ATTACH ? AS live`, live); err != nil {
		return err
	}
	tx, err := out.BeginTx(ctx, nil) // one transaction: every table from the same instant
	if err != nil {
		return err
	}
	defer tx.Rollback() // no-op once committed
	if _, err := tx.ExecContext(ctx, `CREATE TABLE info AS SELECT ? AS account`, account); err != nil {
		return err
	}
	for _, t := range snapshotTables {
		cols, err := columns(ctx, tx, "live", t.name)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, t.copy); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return quickCheck(ctx, out, "main")
}

// Merge adds what is missing from the snapshot at path and returns how many
// messages came in. Nothing stored is removed or replaced, except an audio
// without transcript, which takes the one in the snapshot. account is the
// number in use, "" when none; hasFile reports whether the file of a message is
// at hand.
func (db *DB) Merge(ctx context.Context, path, account string, hasFile func(chatJID, msgID string) bool) (added int, err error) {
	conn, err := db.Conn(ctx) // ATTACH belongs to a connection
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH ? AS bak`, path); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNotBackup, err)
	}
	defer func() {
		_, derr := conn.ExecContext(context.WithoutCancel(ctx), `DETACH bak`)
		err = errors.Join(err, derr)
	}()
	if err := quickCheck(ctx, conn, "bak"); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNotBackup, err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() // no-op once committed

	var from string
	if err := tx.QueryRowContext(ctx, `SELECT account FROM bak.info`).Scan(&from); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNotBackup, err)
	}
	if from != "" && account != "" && from != account {
		return 0, ErrOtherAccount
	}

	// Before media, whose merge marks these audios as transcribed.
	if _, err := tx.ExecContext(ctx, `
		UPDATE main.messages SET text = b.text
		FROM bak.media bm
		JOIN main.media mm ON mm.chat_jid = bm.chat_jid AND mm.msg_id = bm.msg_id
		JOIN bak.messages b ON b.chat_jid = bm.chat_jid AND b.msg_id = bm.msg_id
		WHERE bm.transcript_by <> '' AND mm.transcript_by = ''
		  AND messages.chat_jid = bm.chat_jid AND messages.msg_id = bm.msg_id`); err != nil {
		return 0, err
	}
	for _, table := range snapshotTables {
		t := table.name
		ours, err := columns(ctx, tx, "main", t)
		if err != nil {
			return 0, err
		}
		theirs, err := columns(ctx, tx, "bak", t)
		if err != nil {
			return 0, err
		}
		// Copies made by other versions may have more or fewer columns.
		cols := slices.DeleteFunc(ours, func(c string) bool { return c == "rowid" || !slices.Contains(theirs, c) })
		if len(cols) == 0 {
			continue
		}
		list := strings.Join(cols, ", ")
		q := `INSERT OR IGNORE INTO main.` + t + `(` + list + `) SELECT ` + list + ` FROM bak.` + t + ` ORDER BY rowid`
		if t == "media" {
			q = `INSERT INTO main.media(` + list + `) SELECT ` + list + ` FROM bak.media WHERE true
				ON CONFLICT(chat_jid, msg_id) DO UPDATE SET state = 'saved',
				  transcript_by = CASE transcript_by WHEN '' THEN excluded.transcript_by ELSE transcript_by END
				WHERE excluded.state = 'saved'`
		}
		res, err := tx.ExecContext(ctx, q)
		if err != nil {
			return 0, err
		}
		if t == "messages" {
			n, err := res.RowsAffected()
			if err != nil {
				return 0, err
			}
			added = int(n)
		}
	}
	if err := forgetMissing(ctx, tx, hasFile); err != nil {
		return 0, err
	}
	return added, tx.Commit()
}

// forgetMissing gives the files that did not come along another chance to be
// downloaded.
func forgetMissing(ctx context.Context, tx *sql.Tx, hasFile func(chatJID, msgID string) bool) error {
	rows, err := tx.QueryContext(ctx, `SELECT chat_jid, msg_id, kind FROM bak.media WHERE state = 'saved'`)
	if err != nil {
		return err
	}
	refs, err := scanRefs(rows)
	if err != nil {
		return err
	}
	for _, r := range refs {
		if hasFile(r.ChatJID, r.MsgID) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE main.media SET state = '' WHERE chat_jid = ? AND msg_id = ? AND state = 'saved'`, r.ChatJID, r.MsgID); err != nil {
			return err
		}
	}
	return nil
}

// columns returns none when the table does not exist.
func columns(ctx context.Context, tx *sql.Tx, schema, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?)`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func quickCheck(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, schema string) error {
	var res string
	if err := q.QueryRowContext(ctx, `PRAGMA `+schema+`.quick_check(1)`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("banco danificado: %s", res)
	}
	return nil
}
