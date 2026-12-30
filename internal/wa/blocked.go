package wa

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"go.mau.fi/whatsmeow/types"
)

// ErrBlocked is returned for chats the owner hid from the AI.
var ErrBlocked = errors.New("o dono bloqueou esta conversa para a IA; não tente outro caminho para lê-la ou respondê-la")

// SetBlocked hides a chat from the AI or shows it again.
func (w *WA) SetBlocked(ctx context.Context, chat string, blocked bool) error {
	jid, err := chatAddress(chat)
	if err != nil {
		return err
	}
	if blocked {
		_, err := w.db.ExecContext(ctx, `INSERT OR IGNORE INTO blocked_chats(chat_jid) VALUES(?)`, jid)
		return err
	}
	both, err := w.addresses(ctx, []string{jid})
	if err != nil {
		return err
	}
	list, err := json.Marshal(both)
	if err != nil {
		return err
	}
	_, err = w.db.ExecContext(ctx, `DELETE FROM blocked_chats WHERE chat_jid IN (SELECT value FROM json_each(?))`, string(list))
	return err
}

// Blocked lists the chats hidden from the AI, as they were blocked.
func (w *WA) Blocked(ctx context.Context) ([]string, error) {
	return w.texts(ctx, `SELECT chat_jid FROM blocked_chats ORDER BY rowid`)
}

// BlockedAddresses lists every address of the chats hidden from the AI.
func (w *WA) BlockedAddresses(ctx context.Context) ([]string, error) {
	jids, err := w.Blocked(ctx)
	if err != nil {
		return nil, err
	}
	all, err := w.addresses(ctx, jids)
	if err != nil {
		return nil, err
	}
	for _, jid := range all {
		if v := ninthDigit(jid); v != "" {
			all = append(all, v)
		}
	}
	return all, nil
}

// ninthDigit returns the other way of writing a Brazilian mobile number, with
// or without the 9 added years ago: WhatsApp keeps some accounts without it.
func ninthDigit(jid string) string {
	user, server, _ := strings.Cut(jid, "@")
	if server != types.DefaultUserServer || !strings.HasPrefix(user, "55") {
		return ""
	}
	switch {
	case len(user) == 13 && user[4] == '9':
		return user[:4] + user[5:] + "@" + server
	case len(user) == 12:
		return user[:4] + "9" + user[4:] + "@" + server
	}
	return ""
}

// Allow returns ErrBlocked when chat, an address or bare number, is hidden from
// the AI.
func (w *WA) Allow(ctx context.Context, chat string) error {
	jid, err := chatAddress(chat)
	if err != nil {
		return err
	}
	blocked, err := w.BlockedAddresses(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(blocked, jid) {
		return ErrBlocked
	}
	return nil
}

// chatAddress brings the ways of writing an address to the one chats are
// stored under.
func chatAddress(chat string) (string, error) {
	jid, err := parseJID(chat)
	if err != nil {
		return "", err
	}
	if jid.Server == types.LegacyUserServer {
		jid.Server = types.DefaultUserServer
	}
	return jid.ToNonAD().String(), nil
}

// addresses adds to jids the other address of each person: their number and
// their hidden id name the same chat.
func (w *WA) addresses(ctx context.Context, jids []string) ([]string, error) {
	list, err := json.Marshal(append([]string{}, jids...))
	if err != nil {
		return nil, err
	}
	return w.texts(ctx, `WITH given AS (SELECT value AS jid FROM json_each(?))
		SELECT jid FROM given
		UNION SELECT pn || '@s.whatsapp.net' FROM whatsmeow_lid_map JOIN given ON jid = lid || '@lid'
		UNION SELECT lid || '@lid' FROM whatsmeow_lid_map JOIN given ON jid = pn || '@s.whatsapp.net'`, string(list))
}

func (w *WA) texts(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := w.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
