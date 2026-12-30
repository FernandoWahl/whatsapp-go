package wa

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func TestSchedule(t *testing.T) {
	w, f := newFake(t)
	ctx := context.Background()
	at := time.Now().Add(time.Hour)
	add := func(to, text string) store.Scheduled {
		t.Helper()
		s, err := w.Schedule(to, text, at)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	outcome := func(id int64) store.Scheduled {
		t.Helper()
		list, err := w.db.ListScheduled(0)
		if err != nil {
			t.Fatal(err)
		}
		return list[slices.IndexFunc(list, func(s store.Scheduled) bool { return s.ID == id })]
	}

	first, gone := add("+5511988887777", "parabéns"), add(person, "desisti")
	if ok, err := w.db.CancelScheduled(gone.ID); !ok || err != nil {
		t.Fatalf("cancelar: %v %v", ok, err)
	}
	if w.sendDue(ctx, at.Add(-time.Minute)); len(f.sent) != 0 {
		t.Errorf("enviou antes da hora: %v", f.sent)
	}
	w.sendDue(ctx, at)
	w.sendDue(ctx, at)
	if !slices.Equal(f.sent, []string{person + " parabéns"}) || outcome(first.ID).State != store.Sent {
		t.Errorf("enviadas: %v, %+v", f.sent, outcome(first.ID))
	}
	if m, err := w.db.GetMessage(person, first.MsgID); err != nil || m.Text != "parabéns" {
		t.Errorf("não ficou na conversa: %v", err)
	}
	if ok, _ := w.db.CancelScheduled(first.ID); ok {
		t.Error("cancelou uma já enviada")
	}

	// The service stopped after sending, before taking note.
	if _, err := w.db.Exec(`UPDATE scheduled SET state = 'pending' WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	if w.sendDue(ctx, at); len(f.sent) != 1 || outcome(first.ID).State != store.Sent {
		t.Errorf("enviou de novo: %v", f.sent)
	}

	late := add(person, "tarde")
	if w.sendDue(ctx, at.Add(maxLate+time.Second)); len(f.sent) != 1 || outcome(late.ID).State != store.Failed {
		t.Errorf("atrasada: %+v", outcome(late.ID))
	}

	other := add(person, "outra conta")
	if _, err := w.db.Exec(`UPDATE scheduled SET account = '5511900000000' WHERE id = ?`, other.ID); err != nil {
		t.Fatal(err)
	}
	if w.sendDue(ctx, at); len(f.sent) != 1 || outcome(other.ID).State != store.Failed {
		t.Errorf("outra conta: %+v", outcome(other.ID))
	}

	hidden := add(person, "bloqueada depois")
	if err := w.SetBlocked(ctx, person, true); err != nil {
		t.Fatal(err)
	}
	if w.sendDue(ctx, at); len(f.sent) != 1 || outcome(hidden.ID).State != store.Failed {
		t.Errorf("bloqueada: %+v", outcome(hidden.ID))
	}
	if err := w.SetBlocked(ctx, person, false); err != nil {
		t.Fatal(err)
	}

	flaky := add(person, "instável")
	f.err = errors.New("sem rede")
	for i := range maxSendAttempts {
		if outcome(flaky.ID).State != store.Pending {
			t.Fatalf("desistiu na tentativa %d", i)
		}
		w.sendDue(ctx, at)
	}
	if s := outcome(flaky.ID); s.State != store.Failed || s.Error != "sem rede" || s.Attempts != maxSendAttempts {
		t.Errorf("desistência: %+v", s)
	}

	for _, to := range []string{"", "Ana", "status@broadcast", "1@newsletter"} {
		if _, err := w.Schedule(to, "x", at); err == nil {
			t.Errorf("destinatário %q aceito", to)
		}
	}
	for _, when := range []time.Time{time.Now().Add(-time.Second), time.Now().AddDate(2, 0, 0)} {
		if _, err := w.Schedule(person, "x", when); err == nil {
			t.Errorf("horário %v aceito", when)
		}
	}
}

func TestBlocked(t *testing.T) {
	w, _ := newFake(t)
	ctx := context.Background()
	if _, err := w.db.Exec(`INSERT INTO whatsmeow_lid_map(lid, pn) VALUES('77', '5511988887777')`); err != nil {
		t.Fatal(err)
	}
	same := []string{person, "77@lid", "5511988887777", "+5511988887777", "5511988887777:3@s.whatsapp.net", "5511988887777@c.us", "551188887777"}
	for _, by := range []string{person, "77@lid"} {
		if err := w.SetBlocked(ctx, by, true); err != nil {
			t.Fatal(err)
		}
		for _, jid := range same {
			if err := w.Allow(ctx, jid); !errors.Is(err, ErrBlocked) {
				t.Errorf("bloqueada por %s, passou como %s: %v", by, jid, err)
			}
		}
		if err := w.Allow(ctx, "5511988887778"); err != nil {
			t.Errorf("outra pessoa: %v", err)
		}
		if err := w.SetBlocked(ctx, "77@lid", false); err != nil { // by either address
			t.Fatal(err)
		}
		if err := w.Allow(ctx, by); err != nil {
			t.Errorf("continua bloqueada: %v", err)
		}
	}
	if err := w.SetBlocked(ctx, "9@g.us", true); err != nil {
		t.Fatal(err)
	}
	if err := w.db.SetChatName("9@g.us", "Grupo"); err != nil {
		t.Fatal(err)
	}
	for exclude, want := range map[string]int{"9@g.us": 0, "outra@g.us": 1} {
		if c, err := w.FindChats(ctx, "", false, false, 5, exclude); err != nil || len(c) != want {
			t.Errorf("sem %s: %v %v", exclude, c, err)
		}
	}
	// When the list cannot be read, nothing is allowed.
	if _, err := w.db.Exec(`DROP TABLE blocked_chats`); err != nil {
		t.Fatal(err)
	}
	if w.Allow(ctx, person) == nil {
		t.Error("liberou sem saber quem está bloqueado")
	}
}
