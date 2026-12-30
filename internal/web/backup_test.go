package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func TestBackupPage(t *testing.T) {
	const pw = "senha do arquivo"
	from, to := newPanel(t), newPanel(t)
	for _, p := range []panel{from, to} {
		if err := p.owner.Create("senha do painel"); err != nil {
			t.Fatal(err)
		}
	}
	if err := from.db.SaveMessage(store.Message{ChatJID: "a@g.us", MsgID: "1", Timestamp: 1, Text: "oi"}); err != nil {
		t.Fatal(err)
	}
	if body := from.do("GET", "/backup", nil).Body.String(); !strings.Contains(body, "Você ainda não baixou") {
		t.Error("sem o lembrete de baixar")
	}
	for _, bad := range []url.Values{
		{"password": {"curta"}, "password2": {"curta"}},
		{"password": {pw}, "password2": {pw + "x"}},
	} {
		if rec := from.do("POST", "/backup/download", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("senha %v: %d", bad, rec.Code)
		}
	}
	if rec := from.do("POST", "/backup/download", url.Values{"password": {pw}, "password2": {pw}, "copy": {"../t.db"}}); rec.Code != http.StatusNotFound {
		t.Errorf("cópia inexistente: %d", rec.Code)
	}
	file := from.do("POST", "/backup/download", url.Values{"password": {pw}, "password2": {pw}})
	if file.Code != 200 || !strings.Contains(file.Header().Get("Content-Disposition"), ".tar.gz.age") {
		t.Fatalf("baixar: %d %v", file.Code, file.Header())
	}
	if body := from.do("GET", "/backup", nil).Body.String(); !strings.Contains(body, "Último download agora há pouco") || strings.Contains(body, "Você ainda não baixou") {
		t.Error("download não anotado")
	}

	upload := func(offset string, body string) int {
		r := httptest.NewRequest("POST", "/backup/upload?offset="+offset, strings.NewReader(body))
		rec := httptest.NewRecorder()
		to.uploadBackup(rec, r)
		return rec.Code
	}
	for _, c := range []struct {
		offset, body string
		want         int
	}{
		{"x", "", http.StatusBadRequest},
		{"9", "", http.StatusConflict},
		{"0", file.Body.String(), http.StatusNoContent},
	} {
		if got := upload(c.offset, c.body); got != c.want {
			t.Errorf("enviar em %s: %d", c.offset, got)
		}
	}
	if rec := to.do("POST", "/backup/restore", url.Values{"owner": {"errada"}, "password": {pw}}); rec.Code != http.StatusForbidden {
		t.Errorf("restaurar sem a senha do painel: %d", rec.Code)
	}
	if rec := to.do("POST", "/backup/restore", url.Values{"owner": {"senha do painel"}, "password": {pw}}); rec.Code != http.StatusAccepted {
		t.Fatalf("restaurar: %d %s", rec.Code, rec.Body)
	}
	for to.backup.Job().Running {
		time.Sleep(5 * time.Millisecond)
	}
	if n, _ := to.db.CountMessages(); n != 1 {
		t.Errorf("mensagens: %d, %+v", n, to.backup.Job())
	}
	if body := to.do("GET", "/backup/job", nil).Body.String(); !strings.Contains(body, "1 mensagem recuperada") {
		t.Errorf("resultado: %s", body)
	}

	for v, want := range map[string]int{"off": http.StatusSeeOther, "talvez": http.StatusBadRequest} {
		if rec := to.do("POST", "/settings/backup", url.Values{"auto": {v}}); rec.Code != want {
			t.Errorf("cópias %s: %d", v, rec.Code)
		}
	}
	if on, err := to.backup.Auto(); on || err != nil {
		t.Error("cópias automáticas continuam ligadas")
	}
}

func TestBackupNeedsLogin(t *testing.T) {
	p := newPanel(t)
	mux := http.NewServeMux()
	p.Routes(mux)
	for _, route := range []string{"GET /backup", "GET /backup/job", "POST /backup/download", "POST /backup/upload", "POST /backup/restore", "POST /settings/backup"} {
		method, path, _ := strings.Cut(route, " ")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
			t.Errorf("%s sem login: %d", route, rec.Code)
		}
	}
}
