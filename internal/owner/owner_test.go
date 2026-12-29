package owner

import (
	"errors"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func newOwner(t *testing.T) *Owner {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db)
}

func TestCreateAndVerify(t *testing.T) {
	o := newOwner(t)

	if ok, _ := o.Exists(); ok {
		t.Fatal("não deveria existir owner ainda")
	}
	if err := o.Create("umaSenhaForte123"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if ok, _ := o.Exists(); !ok {
		t.Fatal("owner deveria existir")
	}

	if ok, err := o.Verify("umaSenhaForte123", false); err != nil || !ok {
		t.Fatalf("senha correta deveria validar: ok=%v err=%v", ok, err)
	}
	if ok, _ := o.Verify("senhaErrada999", false); ok {
		t.Fatal("senha errada não deveria validar")
	}
}

func TestCreateTwiceFails(t *testing.T) {
	o := newOwner(t)
	if err := o.Create("umaSenhaForte123"); err != nil {
		t.Fatalf("1º create: %v", err)
	}
	if err := o.Create("outraSenhaForte123"); !errors.Is(err, ErrExists) {
		t.Fatalf("2º create deveria falhar com ErrExists, veio: %v", err)
	}
}

func TestShortPasswordRejected(t *testing.T) {
	o := newOwner(t)
	if err := o.Create("curta"); !errors.Is(err, ErrTooShort) {
		t.Fatalf("esperava ErrTooShort, veio: %v", err)
	}
}

func TestVerifyNoOwner(t *testing.T) {
	o := newOwner(t)
	if _, err := o.Verify("qualquer", false); !errors.Is(err, ErrNoOwner) {
		t.Fatalf("esperava ErrNoOwner, veio: %v", err)
	}
}

func TestLockoutAfterWrongPasswords(t *testing.T) {
	o := newOwner(t)
	if err := o.Create("umaSenhaForte123"); err != nil {
		t.Fatal(err)
	}
	for range maxFails {
		if ok, err := o.Verify("errada", false); ok || err != nil {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
	}
	if _, err := o.Verify("umaSenhaForte123", false); !errors.Is(err, ErrLocked) {
		t.Fatalf("esperava ErrLocked, veio: %v", err)
	}
	if ok, err := o.Verify("umaSenhaForte123", true); !ok || err != nil {
		t.Fatalf("estranhos não podem travar quem já entrou antes: ok=%v err=%v", ok, err)
	}
	for range maxFails {
		_, _ = o.Verify("errada", true)
	}
	if _, err := o.Verify("umaSenhaForte123", true); !errors.Is(err, ErrLocked) {
		t.Fatalf("navegador conhecido também tem limite, veio: %v", err)
	}
	o.strangers.until = time.Time{}
	if ok, err := o.Verify("umaSenhaForte123", false); !ok || err != nil {
		t.Fatalf("depois da espera deveria entrar: ok=%v err=%v", ok, err)
	}
}

func TestReset(t *testing.T) {
	o := newOwner(t)
	if err := o.Reset("novaSenhaForte1"); !errors.Is(err, ErrNoOwner) {
		t.Fatalf("esperava ErrNoOwner, veio: %v", err)
	}
	if err := o.Create("umaSenhaForte123"); err != nil {
		t.Fatal(err)
	}
	if err := o.Reset("novaSenhaForte1"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := o.Verify("umaSenhaForte123", false); ok {
		t.Fatal("senha antiga ainda vale")
	}
	if ok, err := o.Verify("novaSenhaForte1", false); !ok || err != nil {
		t.Fatalf("senha nova recusada: %v", err)
	}
}
