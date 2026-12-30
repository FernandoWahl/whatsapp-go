package backup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

const chat, secret = "5511999990000@s.whatsapp.net", "uma senha bem longa"

func newManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir + "/wa.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w, err := wa.New(db)
	if err != nil {
		t.Fatal(err)
	}
	w.MediaDir = dir + "/media"
	return New(db, w, dir+"/backups")
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func (m *Manager) add(t *testing.T, id, text string, ts int64) {
	t.Helper()
	must(t, m.db.SaveMessage(store.Message{ChatJID: chat, MsgID: id, Timestamp: ts, Text: text}))
}

func (m *Manager) text(t *testing.T, id string) string {
	t.Helper()
	msg, err := m.db.GetMessage(chat, id)
	must(t, err)
	return msg.Text
}

// full returns a manager with an audio, whose file is archived, and its backup.
func full(t *testing.T) (*Manager, []byte) {
	t.Helper()
	m := newManager(t)
	m.add(t, "a", "conserto do carro", 1)
	m.add(t, "b", "[áudio]", 2)
	m.add(t, "c", "[foto]", 3)
	must(t, m.wa.SetBlocked(context.Background(), chat, true))
	_, err := m.db.Exec(`INSERT INTO whatsmeow_lid_map(lid, pn) VALUES('9', '5511999990000')`)
	must(t, err,
		m.db.SaveMedia(chat, "b", "áudio", []byte("k")), m.db.SetMediaState(chat, "b", "saved"),
		m.db.SetTranscript(chat, "b", "bom dia", "whisper"),
		m.db.SaveMedia(chat, "c", "foto", []byte("k")), m.db.SetMediaState(chat, "c", "saved"), // its file is lost
		m.db.SetConfig("connector_token", "TOKEN-SECRETO"),
		os.MkdirAll(m.wa.MediaDir, 0o700),
		os.WriteFile(filepath.Join(m.wa.MediaDir, wa.MediaName(chat, "b")), []byte("som"), 0o600))
	return m, m.download(t, "")
}

func (m *Manager) download(t *testing.T, id string) []byte {
	t.Helper()
	write, err := m.Prepare(context.Background(), id)
	must(t, err)
	var buf bytes.Buffer
	must(t, write(&buf, secret))
	return buf.Bytes()
}

func (m *Manager) upload(t *testing.T, file []byte) {
	t.Helper()
	half := len(file) / 2
	must(t, m.Upload(0, bytes.NewReader(file[:half])), m.Upload(int64(half), bytes.NewReader(file[half:])))
}

func (m *Manager) leftovers(t *testing.T) []string {
	t.Helper()
	tmp, err := filepath.Glob(m.dir + "/tmp-*")
	must(t, err)
	return tmp
}

func TestRestoreOnNewInstall(t *testing.T) {
	old, file := full(t)
	if bytes.Contains(file, []byte("carro")) {
		t.Error("arquivo sem criptografia")
	}
	m := newManager(t)
	m.upload(t, file)
	if n, err := m.restore(context.Background(), "", secret); err != nil || n != 3 {
		t.Fatalf("restaurar: %d, %v", n, err)
	}
	if hits, err := m.db.SearchMessages("carro", store.Filter{}, 10); err != nil || len(hits) != 1 {
		t.Errorf("busca: %v, %v", hits, err)
	}
	if got := m.text(t, "b"); got != "[áudio] bom dia" {
		t.Errorf("transcrição: %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(m.wa.MediaDir, wa.MediaName(chat, "b"))); string(b) != "som" {
		t.Errorf("arquivo: %q, %v", b, err)
	}
	if ref, err := m.db.GetMedia(chat, "b"); err != nil || ref.State != "saved" {
		t.Errorf("áudio: %q, %v", ref.State, err)
	}
	if ref, err := m.db.GetMedia(chat, "c"); err != nil || ref.State != "" {
		t.Errorf("foto sem arquivo deveria ser baixada de novo: %q, %v", ref.State, err)
	}
	if _, ok, _ := m.db.GetConfig("connector_token"); ok {
		t.Error("o token não deveria ir no backup")
	}
	if err := m.wa.Allow(context.Background(), chat); !errors.Is(err, wa.ErrBlocked) {
		t.Errorf("a conversa voltou visível para a IA: %v", err)
	}
	var pn string
	must(t, m.db.QueryRow(`SELECT pn FROM whatsmeow_lid_map WHERE lid = '9'`).Scan(&pn))
	if _, err := os.Stat(m.dir + "/" + uploadName); err == nil || len(m.leftovers(t))+len(old.leftovers(t)) > 0 {
		t.Error("sobraram arquivos temporários")
	}
}

// Pairing first brings the recent messages without transcripts; what is stored
// must survive the restore.
func TestRestoreOverMessages(t *testing.T) {
	_, file := full(t)
	m := newManager(t)
	m.add(t, "a", "texto editado", 1)
	m.add(t, "b", "[áudio]", 2)
	m.add(t, "nova", "só aqui", 9)
	must(t, m.db.SaveMedia(chat, "b", "áudio", []byte("k2")))
	for i, want := range []int{1, 0} { // twice: the second finds nothing to add
		m.upload(t, file)
		if n, err := m.restore(context.Background(), "", secret); err != nil || n != want {
			t.Fatalf("restauração %d: %d, %v", i, n, err)
		}
	}
	for id, want := range map[string]string{"a": "texto editado", "b": "[áudio] bom dia", "nova": "só aqui"} {
		if got := m.text(t, id); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	if hits, _ := m.db.SearchMessages("bom dia", store.Filter{}, 10); len(hits) != 1 {
		t.Error("transcrição fora da busca")
	}
	if ref, err := m.db.GetMedia(chat, "b"); err != nil || ref.State != "saved" {
		t.Errorf("áudio: %q, %v", ref.State, err)
	}
}

func TestRestoreRefusals(t *testing.T) {
	_, file := full(t)
	flipped := bytes.Clone(file)
	flipped[len(flipped)-5] ^= 1
	for name, c := range map[string]struct {
		file     []byte
		password string
		want     string
	}{
		"senha errada": {file, "outra senha longa", ErrPassword.Error()},
		"senha vazia":  {file, "", ErrPassword.Error()},
		"cortado":      {file[:len(file)-20], secret, "incompleto ou danificado"},
		"alterado":     {flipped, secret, "incompleto ou danificado"},
		"outro tipo":   {[]byte("uma foto qualquer"), secret, store.ErrNotBackup.Error()},
	} {
		m := newManager(t)
		m.upload(t, c.file)
		if _, err := m.restore(context.Background(), "", c.password); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if n, _ := m.db.CountMessages(); n != 0 || len(m.leftovers(t)) > 0 {
			t.Errorf("%s: deixou %d mensagens e %v", name, n, m.leftovers(t))
		}
	}

	// A wrong password can be corrected without sending the file again.
	m := newManager(t)
	m.upload(t, file)
	_, _ = m.restore(context.Background(), "", "outra senha longa")
	if _, err := m.restore(context.Background(), "", secret); err != nil {
		t.Errorf("segunda tentativa: %v", err)
	}
	if err := m.Upload(5, strings.NewReader("x")); !errors.Is(err, ErrOffset) {
		t.Errorf("parte fora de ordem: %v", err)
	}
	for _, id := range []string{"../wa.db", "auto-1.db", "auto-1.db/../../wa.db"} {
		if err := m.Restore(context.Background(), id, ""); !errors.Is(err, ErrNoCopy) {
			t.Errorf("cópia %s: %v", id, err)
		}
	}
}

func TestOtherAccount(t *testing.T) {
	m := newManager(t)
	m.add(t, "a", "oi", 1)
	p := t.TempDir() + "/x.db"
	must(t, m.db.Snapshot(context.Background(), p, "5511911111111"))
	none := func(string, string) bool { return false }
	if _, err := m.db.Merge(context.Background(), p, "5511922222222", none); !errors.Is(err, store.ErrOtherAccount) {
		t.Errorf("outro número: %v", err)
	}
	for _, account := range []string{"", "5511911111111"} {
		if _, err := m.db.Merge(context.Background(), p, account, none); err != nil {
			t.Errorf("conta %q: %v", account, err)
		}
	}
}

func TestDailyCopies(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	count := func() int {
		t.Helper()
		c, err := m.Copies()
		must(t, err)
		return len(c)
	}
	if must(t, m.daily(ctx)); count() != 0 {
		t.Error("não deveria copiar um banco vazio")
	}
	m.add(t, "a", "oi", 1)
	must(t, m.SetAuto(false), m.daily(ctx))
	if count() != 0 {
		t.Error("copiou desligado")
	}
	must(t, m.SetAuto(true), m.daily(ctx), m.daily(ctx))
	if count() != 1 {
		t.Errorf("no mesmo dia: %d cópias", count())
	}

	first, _ := m.Copies()
	for i := range 8 { // makes it eight old copies
		b, err := os.ReadFile(m.dir + "/" + first[0].ID)
		must(t, err, os.WriteFile(filepath.Join(m.dir, "auto-"+string(rune('1'+i))+"000000000.db"), b, 0o600))
	}
	must(t, os.Remove(m.dir+"/"+first[0].ID), os.Remove(m.dir+"/auto-8000000000.db"))
	for _, c := range []string{"2", "3", "4", "5", "6", "7"} { // dates in the past
		must(t, os.Rename(m.dir+"/auto-"+c+"000000000.db", m.dir+"/auto-100000000"+c+".db"))
	}
	must(t, m.daily(ctx))
	copies, _ := m.Copies()
	if len(copies) != keep || time.Since(copies[0].At) > time.Minute || copies[keep-1].ID != "auto-1000000002.db" {
		t.Errorf("rodízio: %v", copies)
	}

	_, err := m.db.Exec(`DELETE FROM messages`)
	must(t, err, m.Restore(ctx, copies[0].ID, ""))
	for m.Job().Running {
		time.Sleep(5 * time.Millisecond)
	}
	if j := m.Job(); j.Failed || m.text(t, "a") != "oi" {
		t.Errorf("restaurar a cópia: %+v", j)
	}

	// A downloaded daily copy is a backup like any other.
	other := newManager(t)
	other.upload(t, m.download(t, copies[0].ID))
	if n, err := other.restore(ctx, "", secret); err != nil || n != 1 {
		t.Errorf("cópia baixada: %d, %v", n, err)
	}
}

// A failed copy is reported and does not cost the ones already kept.
func TestDailyCopyFails(t *testing.T) {
	m := newManager(t)
	m.add(t, "a", "oi", 1)
	old := m.dir + "/auto-1000000000.db"
	must(t, os.MkdirAll(m.dir, 0o700), os.WriteFile(old, nil, 0o600))
	_, err := m.db.Exec(`ALTER TABLE messages RENAME TO x; CREATE VIEW messages AS SELECT * FROM missing`)
	must(t, err)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	for i := 0; m.AutoError() == "" && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done
	if m.AutoError() == "" {
		t.Error("falha não informada")
	}
	if _, err := os.Stat(old); err != nil || len(m.leftovers(t)) > 0 {
		t.Errorf("cópia antiga: %v; sobras: %v", err, m.leftovers(t))
	}
}

func TestSnapshotHoldsNoAccess(t *testing.T) {
	m, _ := full(t)
	p, err := m.snapshot(context.Background())
	must(t, err)
	b, err := os.ReadFile(p)
	must(t, err)
	for _, s := range []string{"TOKEN-SECRETO", "owner", "oauth", "whatsmeow_device", "whatsmeow_sessions"} {
		if bytes.Contains(b, []byte(s)) {
			t.Errorf("a cópia contém %s", s)
		}
	}
}
