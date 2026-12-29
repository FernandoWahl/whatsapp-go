package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSessionSignAndValidate(t *testing.T) {
	w := &Web{key: []byte("0123456789abcdef0123456789abcdef")}

	valid := w.sign(time.Now().Add(time.Hour).Unix())
	if !w.validSession(valid) {
		t.Fatal("sessão válida deveria passar")
	}

	expired := w.sign(time.Now().Add(-time.Minute).Unix())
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
	other := &Web{key: []byte("ffffffffffffffffffffffffffffffff")}
	if other.validSession(valid) {
		t.Fatal("chave diferente não deveria validar")
	}
}

func TestCookieIsProtected(t *testing.T) {
	for issuer, secure := range map[string]bool{"https://wa.example.com": true, "http://localhost:9200": false} {
		web := &Web{key: []byte("0123456789abcdef0123456789abcdef"), issuer: issuer}
		in, out := httptest.NewRecorder(), httptest.NewRecorder()
		web.setSession(in)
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
