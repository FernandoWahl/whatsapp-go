package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func newWeb(t *testing.T, issuer string) *Web {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Web{db: db, issuer: issuer}
}

func (web *Web) mustSign(t *testing.T, exp time.Time) string {
	t.Helper()
	v, err := web.sign(exp.Unix())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSessionSignAndValidate(t *testing.T) {
	w := newWeb(t, "")

	valid := w.mustSign(t, time.Now().Add(time.Hour))
	if !w.validSession(valid) {
		t.Fatal("sessão válida deveria passar")
	}

	expired := w.mustSign(t, time.Now().Add(-time.Minute))
	if w.validSession(expired) {
		t.Fatal("sessão expirada não deveria passar")
	}

	last := "0"
	if valid[len(valid)-1] == '0' {
		last = "1"
	}
	tampered := valid[:len(valid)-1] + last
	if w.validSession(tampered) {
		t.Fatal("assinatura adulterada não deveria passar")
	}

	for _, bad := range []string{"", "semponto", "123.", ".abc", "abc.def"} {
		if w.validSession(bad) {
			t.Fatalf("lixo %q não deveria passar", bad)
		}
	}

	// A different key must reject a cookie signed with ours.
	if newWeb(t, "").validSession(valid) {
		t.Fatal("chave diferente não deveria validar")
	}
}

func TestCookieIsProtected(t *testing.T) {
	for issuer, secure := range map[string]bool{"https://wa.example.com": true, "http://localhost:9200": false} {
		web := newWeb(t, issuer)
		in, out := httptest.NewRecorder(), httptest.NewRecorder()
		if err := web.setSession(in); err != nil {
			t.Fatal(err)
		}
		web.logout(out, httptest.NewRequest("GET", "/logout", nil))
		for _, r := range []*httptest.ResponseRecorder{in, out} {
			if c := r.Result().Cookies()[0]; !c.HttpOnly || c.Secure != secure || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("%s: cookie sem proteção: %v", issuer, c)
			}
		}
		if c := out.Result().Cookies()[0]; c.Value != "" || c.Expires.After(time.Now()) {
			t.Errorf("sair deveria apagar o cookie: %v", c)
		}
	}
}

func TestLogoutKillsCopiedCookie(t *testing.T) {
	web := newWeb(t, "")
	in, dev := httptest.NewRecorder(), httptest.NewRecorder()
	if err := errors.Join(web.setSession(in), web.setDevice(dev)); err != nil {
		t.Fatal(err)
	}
	copied := httptest.NewRequest("GET", "/", nil)
	copied.AddCookie(in.Result().Cookies()[0])
	copied.AddCookie(dev.Result().Cookies()[0])

	web.logout(httptest.NewRecorder(), httptest.NewRequest("GET", "/logout", nil))
	if !web.LoggedIn(copied) {
		t.Fatal("quem não tem sessão não pode encerrar a do dono")
	}
	web.logout(httptest.NewRecorder(), copied)
	if web.LoggedIn(copied) {
		t.Fatal("cookie copiado ainda vale depois de sair")
	}
	if !web.KnownDevice(copied) {
		t.Fatal("sair não deveria esquecer o navegador")
	}
	if web.KnownDevice(httptest.NewRequest("GET", "/", nil)) {
		t.Fatal("navegador novo tratado como conhecido")
	}
}

func TestLoginFlow(t *testing.T) {
	web := newWeb(t, "")
	web.owner = owner.New(web.db)
	post := func(password string, cookies ...*http.Cookie) *http.Response {
		form := url.Values{"password": {password}, "password2": {password}}
		r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		web.login(w, r)
		return w.Result()
	}
	const password = "umaSenhaForte123"
	created := post(password)
	if created.Header.Get("Location") != "/pair" || len(created.Cookies()) != 2 {
		t.Fatalf("criar a senha: %d %v", created.StatusCode, created.Cookies())
	}
	for range 6 {
		if r := post("errada"); r.StatusCode == http.StatusFound || len(r.Cookies()) != 0 {
			t.Fatalf("senha errada entrou: %d", r.StatusCode)
		}
	}
	if post(password).StatusCode == http.StatusFound {
		t.Error("navegador novo deveria esperar o bloqueio")
	}
	if r := post(password, created.Cookies()...); r.Header.Get("Location") != "/" {
		t.Errorf("navegador conhecido ficou bloqueado: %d", r.StatusCode)
	}
}

func TestBrokenDatabaseGrantsNothing(t *testing.T) {
	web := newWeb(t, "")
	in, dev := httptest.NewRecorder(), httptest.NewRecorder()
	if err := errors.Join(web.setSession(in), web.setDevice(dev)); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(in.Result().Cookies()[0])
	r.AddCookie(dev.Result().Cookies()[0])
	if err := web.db.SetConfig(sessionKey, "não é hexadecimal"); err != nil {
		t.Fatal(err)
	}
	if web.LoggedIn(r) {
		t.Error("chave ilegível aceitou a sessão")
	}
	web.db.Close()
	if web.LoggedIn(r) || web.KnownDevice(r) {
		t.Error("banco fora do ar aceitou o cookie")
	}
}
