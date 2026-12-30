package wa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

const (
	scheduleEvery = 15 * time.Second
	// A message this late has lost its moment and is not sent.
	maxLate         = time.Hour
	maxAhead        = 366 * 24 * time.Hour
	maxSendAttempts = 5
)

// Schedule stores a text message to be sent at a time.
func (w *WA) Schedule(to, text string, at time.Time) (store.Scheduled, error) {
	jid, err := parseJID(to)
	if err != nil {
		return store.Scheduled{}, err
	}
	digits := strings.Trim(jid.User, "0123456789") == "" && jid.User != ""
	if !isChat(jid.String()) || jid.Server == types.DefaultUserServer && !digits {
		return store.Scheduled{}, fmt.Errorf("%q não é uma pessoa nem um grupo", to)
	}
	if left := time.Until(at); left <= 0 || left > maxAhead {
		return store.Scheduled{}, errors.New("o horário precisa estar no futuro, em até um ano")
	}
	s := store.Scheduled{
		Account: w.Phone(), ChatJID: jid.ToNonAD().String(), Text: text, SendAt: at.Unix(),
		MsgID: w.cli().GenerateMessageID(), State: store.Pending,
	}
	s.ID, err = w.db.AddScheduled(s)
	return s, err
}

// RunSchedule sends the scheduled messages on time until ctx ends.
func (w *WA) RunSchedule(ctx context.Context) {
	tick := time.NewTicker(scheduleEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if w.Connected() {
				w.sendDue(ctx, time.Now())
			}
		}
	}
}

func (w *WA) sendDue(ctx context.Context, now time.Time) {
	due, err := w.db.DueScheduled(now.Unix())
	if err != nil {
		log.Printf("listar mensagens agendadas: %v", err)
		return
	}
	for _, s := range due {
		if ctx.Err() != nil {
			return
		}
		ok, err := w.db.ClaimScheduled(s.ID)
		if err != nil {
			log.Printf("agendada %d: %v", s.ID, err)
			continue
		}
		if !ok {
			continue // canceled meanwhile
		}
		state, reason := store.Sent, ""
		if retry, err := w.sendScheduled(ctx, s, now); err != nil {
			log.Printf("agendada %d, tentativa %d: %v", s.ID, s.Attempts+1, err)
			if retry && s.Attempts+1 < maxSendAttempts {
				continue
			}
			state, reason = store.Failed, err.Error()
		}
		if err := w.db.FinishScheduled(s.ID, state, reason); err != nil {
			log.Printf("agendada %d: %v", s.ID, err) // the next round finds it was sent
		}
	}
}

// sendScheduled tells whether trying again can help.
func (w *WA) sendScheduled(ctx context.Context, s store.Scheduled, now time.Time) (retry bool, err error) {
	jid, err := types.ParseJID(s.ChatJID)
	if err != nil {
		return false, err
	}
	if _, err := w.db.GetMessage(w.storedChat(jid).String(), s.MsgID); err == nil {
		return false, nil // sent, but the service stopped before taking note
	} else if !errors.Is(err, sql.ErrNoRows) {
		return true, err
	}
	if s.Account != "" && s.Account != w.Phone() {
		return false, errors.New("foi agendada com outro número de WhatsApp")
	}
	if now.Sub(time.Unix(s.SendAt, 0)) > maxLate {
		return false, errors.New("o serviço estava desligado ou sem conexão no horário")
	}
	if err := w.Allow(ctx, s.ChatJID); err != nil {
		return !errors.Is(err, ErrBlocked), err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err = w.send(ctx, jid, &waE2E.Message{Conversation: proto.String(s.Text)}, s.MsgID)
	return true, err
}
