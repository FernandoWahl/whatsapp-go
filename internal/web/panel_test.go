package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"

	"github.com/FernandoWahl/whatsapp-go/internal/backup"
	"github.com/FernandoWahl/whatsapp-go/internal/oauth"
	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

// No test may reach WhatsApp: everything but localhost goes to a closed port.
func TestMain(m *testing.M) {
	os.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	os.Exit(m.Run())
}

type panel struct {
	*Web
	do func(method, path string, form url.Values) *httptest.ResponseRecorder
}

// newPanel serves the whole panel to a signed-in owner.
func newPanel(t *testing.T) panel {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w, err := wa.New(db)
	if err != nil {
		t.Fatal(err)
	}
	ow := owner.New(db)
	web := New(db, ow, w, oauth.NewServer(db, ow, "https://t.test"), backup.New(db, w, t.TempDir()), "https://t.test")
	mux := http.NewServeMux()
	web.Routes(mux)
	session := &http.Cookie{Name: cookieName, Value: web.mustSign(t, time.Now().Add(time.Hour))}
	return panel{web, func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(session)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}}
}

func TestSettings(t *testing.T) {
	p := newPanel(t)
	p.wa.TranscriberURL = "http://transcriber.test"
	for _, c := range []struct {
		path, field, value string
		want               int
	}{
		{"/settings/transcription", "mode", wa.TranscribeGoogle, http.StatusSeeOther},
		{"/settings/transcription", "mode", "outro", http.StatusBadRequest},
		{"/settings/toolset", "toolset", "outro", http.StatusBadRequest},
		{"/connector/token/outro", "", "", http.StatusNotFound},
		{"/connector/token/rotate", "", "", http.StatusSeeOther},
		{"/repair", "", "", http.StatusSeeOther},
	} {
		if rec := p.do("POST", c.path, url.Values{c.field: {c.value}}); rec.Code != c.want {
			t.Errorf("%s %s: %d", c.path, c.value, rec.Code)
		}
	}
	if p.wa.Transcription() != wa.TranscribeGoogle {
		t.Error("modo não gravado")
	}
	tok, err := p.oauth.ConnectorToken()
	if err != nil || tok == "" || !strings.Contains(p.do("POST", "/connector/token/reveal", nil).Body.String(), tok) {
		t.Errorf("mostrar o token: %v", err)
	}
	if body := p.do("GET", "/", nil).Body.String(); !strings.Contains(body, "••"+tok[len(tok)-4:]) {
		t.Error("visão geral sem o token mascarado")
	}
	if rec := p.do("GET", "/icon.svg", nil); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("ícone: %d", rec.Code)
	}
}

func TestPairingPageOffline(t *testing.T) {
	p := newPanel(t)
	if rec := p.do("GET", "/pair", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "/pair.png") {
		t.Errorf("página: %d", rec.Code)
	}
	if rec := p.do("GET", "/pair.png", nil); rec.Code != http.StatusNotFound {
		t.Errorf("sem QR: %d", rec.Code)
	}
}

func TestAuthorizedApplications(t *testing.T) {
	p := newPanel(t)
	add := func(id, host string) {
		t.Helper()
		if _, err := p.db.Exec(`INSERT INTO oauth_clients(client_id, redirect_uris, name, created_at) VALUES(?, ?, 'App', 1)`, id, `["https://`+host+`/cb"]`); err != nil {
			t.Fatal(err)
		}
		if _, err := p.db.Exec(`INSERT INTO oauth_tokens(token_hash, kind, client_id, scope, expires_at) VALUES(?, 'refresh', ?, 'whatsapp:read', ?)`, id, id, time.Now().Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	add("c1", "um.example")
	if body := p.do("GET", "/", nil).Body.String(); !strings.Contains(body, "1 cliente autorizado (um.example)") {
		t.Error("um cliente")
	}
	add("c2", "dois.example")
	if body := p.do("GET", "/", nil).Body.String(); !strings.Contains(body, "2 clientes autorizados") {
		t.Error("dois clientes")
	}
	p.do("POST", "/connector/revoke", url.Values{"client_id": {"c1"}})
	if body := p.do("GET", "/connector", nil).Body.String(); strings.Contains(body, "um.example") || !strings.Contains(body, "dois.example") {
		t.Error("revogar deveria tirar só o escolhido")
	}
}

func TestGroupConversation(t *testing.T) {
	p := newPanel(t)
	const group = "1@g.us"
	now := time.Now().Unix()
	for i := range int64(2*pageSize + 5) {
		if err := p.db.SaveMessage(store.Message{ChatJID: group, MsgID: "m" + thousands(int(i)), SenderJID: "5511988887777@s.whatsapp.net", Timestamp: now - 1000 + i, Text: "oi"}); err != nil {
			t.Fatal(err)
		}
	}
	audio, err := proto.Marshal(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{Seconds: proto.Uint32(65), Waveform: []byte{3, 200, 12}}})
	if err != nil {
		t.Fatal(err)
	}
	for id, blob := range map[string][]byte{"som": audio, "ruim": {0xff}} {
		if err := p.db.SaveMessage(store.Message{ChatJID: group, MsgID: id, PushName: "Zé", Timestamp: now, Text: "[áudio]"}); err != nil {
			t.Fatal(err)
		}
		if err := p.db.SaveMedia(group, id, "áudio", blob); err != nil {
			t.Fatal(err)
		}
	}
	page := p.do("GET", "/messages?chat="+group, nil).Body.String()
	for _, want := range []string{"1:05", "3,100,12", "0:00", "Zé", "&#43;5511988887777", "at="} {
		if !strings.Contains(page, want) {
			t.Errorf("conversa sem %q", want)
		}
	}
	if rec := p.do("GET", "/messages?fav=1&q=oi&chat="+group+"&at="+time.Now().Add(-950*time.Second).Format("0")+"1", nil); rec.Code != 200 {
		t.Errorf("meio da conversa: %d", rec.Code)
	}

	p.wa.MediaDir = t.TempDir() // nothing archived and no connection
	if rec := p.do("GET", "/media?chat="+group+"&m=som", nil); rec.Code != http.StatusNotFound {
		t.Errorf("mídia sem conexão: %d", rec.Code)
	}
}

func TestPagesReportABrokenDatabase(t *testing.T) {
	p := newPanel(t)
	for _, table := range []string{"messages", "oauth_clients"} {
		if _, err := p.db.Exec(`ALTER TABLE ` + table + ` RENAME TO x_` + table); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/", "/stats", "/connector", "/messages", "/messages?chat=1@g.us"} {
		if rec := p.do("GET", path, nil); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "SQL") {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if _, err := p.db.Exec(`CREATE TRIGGER ro BEFORE INSERT ON config BEGIN SELECT RAISE(ABORT, 'x'); END`); err != nil {
		t.Fatal(err)
	}
	for path, form := range map[string]url.Values{
		"/settings/toolset": {"toolset": {"full"}}, "/settings/transcription": {"mode": {"off"}}, "/connector/token/rotate": nil,
	} {
		if rec := p.do("POST", path, form); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}
