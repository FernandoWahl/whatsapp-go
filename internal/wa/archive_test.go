package wa

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"go.mau.fi/whatsmeow/proto/waE2E"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func TestArchive(t *testing.T) {
	for _, c := range []struct {
		chat, kind string
		want       bool
	}{
		{"1@s.whatsapp.net", "foto", true}, {"1@lid", "vídeo", true}, {"1@g.us", "áudio", true}, {"1@g.us", "documento", true},
		{"1@g.us", "foto", false}, {"status@broadcast", "áudio", false}, {"1@newsletter", "documento", false},
	} {
		if keeps(c.chat, c.kind) != c.want {
			t.Errorf("keeps(%s, %s)", c.chat, c.kind)
		}
	}

	dir := t.TempDir()
	db, err := store.Open(dir + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	w.MediaDir = dir + "/media"
	const chat = "1@g.us"
	msg := &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus")}}
	w.save(store.Message{ChatJID: chat, MsgID: "a", Timestamp: 100, Text: "[áudio]"})
	w.saveMedia(chat, "a", msg)
	pending := func(since int64) int {
		refs, err := db.PendingMedia(since)
		if err != nil {
			t.Fatal(err)
		}
		return len(refs)
	}
	if pending(100) != 1 || pending(101) != 0 {
		t.Fatal("pendentes por data")
	}
	w.setMediaState(chat, "a", "gone")
	if pending(0) != 0 {
		t.Fatal("arquivo indisponível não pode ser tentado sempre")
	}
	if _, err := w.Media(context.Background(), chat, "a"); !errors.Is(err, errGone) {
		t.Fatalf("indisponível não deveria pedir de novo ao celular: %v", err)
	}
	w.saveMedia(chat, "a", msg) // paired again: new key
	if pending(0) != 1 {
		t.Fatal("chave nova deveria dar outra chance")
	}
	if err := w.archive(chat, "a", []byte("som")); err != nil {
		t.Fatal(err)
	}
	m, err := w.Media(context.Background(), chat, "a") // offline: only the copy can answer
	if err != nil || string(m.Data) != "som" || m.MIME != "audio/ogg; codecs=opus" {
		t.Fatalf("%+v %v", m, err)
	}
}
