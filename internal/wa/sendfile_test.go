package wa

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func TestSendFile(t *testing.T) {
	w, f := newFake(t)
	ctx := context.Background()
	if err := w.db.SaveMessage(store.Message{ChatJID: person, MsgID: "q", SenderJID: person, Timestamp: 1, Text: "manda?"}); err != nil {
		t.Fatal(err)
	}
	id, kind, err := w.SendFile(ctx, person, "../../nota.docx", "segue", "q", []byte("PK"))
	if err != nil || kind != "documento" {
		t.Fatalf("documento: %s %v", kind, err)
	}
	if d := f.last.GetDocumentMessage(); d.GetFileName() != "nota.docx" || d.GetMimetype() != officeTypes[".docx"] || d.GetCaption() != "segue" ||
		d.GetContextInfo().GetStanzaID() != "q" || d.GetFileLength() != 2 || d.GetDirectPath() != "/enviado" {
		t.Errorf("documento: %v", d)
	}
	if m, err := w.db.GetMessage(person, id); err != nil || m.Text != "[documento] nota.docx segue" || !m.FromMe || m.ReplyTo != "q" || m.Media != "documento" {
		t.Errorf("guardada: %+v %v", m, err)
	}
	// It was archived: opening it does not go to WhatsApp, where nothing exists.
	if m, err := w.Media(ctx, person, id); err != nil || string(m.Data) != "PK" {
		t.Errorf("abrir o enviado: %v", err)
	}

	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	if _, kind, err := w.SendFile(ctx, "9@g.us", "", "", "", pic.Bytes()); err != nil || kind != "foto" {
		t.Fatalf("foto: %s %v", kind, err)
	}
	if i := f.last.GetImageMessage(); i.GetMimetype() != "image/png" || i.GetWidth() != 3 || i.GetHeight() != 2 || i.Caption != nil {
		t.Errorf("foto: %v", i)
	}

	calls := len(f.sent)
	for name, data := range map[string][]byte{"vazio.txt": {}, "": []byte("x"), "grande.bin": make([]byte, MaxFileBytes+1)} {
		if _, _, err := w.SendFile(ctx, person, name, "", "", data); err == nil {
			t.Errorf("%q aceito", name)
		}
	}
	f.err = errors.New("offline")
	if _, _, err := w.SendFile(ctx, person, "a.txt", "", "", []byte("x")); err == nil || len(f.sent) != calls {
		t.Errorf("falha escondida: %v", err)
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.pdf": "b.pdf", `C:\\x\\y.txt`: "y.txt", "/": "", " ": "", "nota\u202Efdp.exe": "notafdp.exe", "a\nb.txt": "ab.txt",
	} {
		if got := fileName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for name, want := range map[string]string{"a.PDF": "application/pdf", "a.csv": "text/csv", "sem": "text/plain"} {
		if got := mimeOf(name, []byte("oi")); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
