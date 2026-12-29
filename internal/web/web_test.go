package web

import (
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
