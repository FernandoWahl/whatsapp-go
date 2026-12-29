package wa

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func TestTranscription(t *testing.T) {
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
	if w.Transcription() != TranscribeOff {
		t.Error("sem serviço deveria estar desligada")
	}
	googleFails := true
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch {
		case string(b) != "som":
			t.Errorf("recebeu %q", b)
		case r.URL.Path == "/local":
			io.WriteString(rw, `{"text":"pixel no cartão"}`)
		case googleFails:
			rw.WriteHeader(http.StatusBadGateway)
			io.WriteString(rw, `{"error":"sem login"}`)
		default:
			io.WriteString(rw, `{"text":"Pix no cartão"}`)
		}
	}))
	defer srv.Close()
	w.MediaDir, w.TranscriberURL = dir+"/media", srv.URL

	const chat = "1@g.us"
	w.save(store.Message{ChatJID: chat, MsgID: "a", Timestamp: 100, Text: "[áudio]"})
	w.saveMedia(chat, "a", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}})
	if err := w.archive(chat, "a", []byte("som")); err != nil {
		t.Fatal(err)
	}
	w.setMediaState(chat, "a", "saved")
	check := func(text, by, found, notFound string) {
		t.Helper()
		msgs, err := db.GetMessages(chat, 0, 1)
		if err != nil || msgs[0].Text != text || msgs[0].TranscriptBy != by {
			t.Fatalf("%+v %v", msgs, err)
		}
		for q, want := range map[string]int{found: 1, notFound: 0} {
			if hits, err := db.SearchMessages(q, store.Filter{}, 5); err != nil || len(hits) != want {
				t.Errorf("busca %q: %d %v", q, len(hits), err)
			}
		}
	}
	ctx := context.Background()
	if !w.transcribePending(ctx, store.ByNone, "whisper") {
		t.Fatal("whisper")
	}
	check("[áudio] pixel no cartão", "whisper", "pixel", "pix")
	mode := func(v string) {
		t.Helper()
		if err := db.SetConfig(ConfigTranscription, v); err != nil {
			t.Fatal(err)
		}
	}
	mode(TranscribeGoogle)
	if w.transcribePending(ctx, "whisper", "google") {
		t.Fatal("falha do Google deveria aparecer")
	}
	check("[áudio] pixel no cartão", "whisper", "pixel", "pix")
	mode("") // the default is local only
	googleFails = false
	w.transcribePending(ctx, "whisper", "google")
	check("[áudio] pixel no cartão", "whisper", "pixel", "pix") // local only: nothing sent
	mode(TranscribeGoogle)
	if !w.transcribePending(ctx, "whisper", "google") {
		t.Fatal("google")
	}
	check("[áudio] Pix no cartão", "google", "pix", "pixel")
}
