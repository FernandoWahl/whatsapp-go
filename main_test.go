package main

import (
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

// Runs the whole program as the container does: start, first password, SIGTERM,
// set-password.
func TestServeStopAndSetPassword(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	dbPath, base := t.TempDir()+"/wa.db", "http://"+addr
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1") // keeps the test away from WhatsApp
	t.Setenv("DB_PATH", dbPath)
	t.Setenv("ADDR", addr)
	t.Setenv("ISSUER", base+"/")
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"whatsapp-go"}

	guard := make(chan os.Signal, 1) // the signal must never kill the test itself
	signal.Notify(guard, syscall.SIGTERM)
	defer signal.Stop(guard)
	done := make(chan struct{})
	go func() { defer close(done); main() }()

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var resp *http.Response
	for range 100 {
		if resp, err = c.Get(base + "/health"); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if h := resp.Header; resp.StatusCode != 200 || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("health: %d %v", resp.StatusCode, h)
	}

	login := func(origin string) int {
		form := url.Values{"password": {"umaSenhaForte123"}, "password2": {"umaSenhaForte123"}}
		r, _ := http.NewRequest("POST", base+"/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		return status(t, c, r)
	}
	get := func(path string) int {
		r, _ := http.NewRequest("GET", base+path, nil)
		return status(t, c, r)
	}
	if st := login("https://evil.example"); st != http.StatusForbidden {
		t.Errorf("formulário de outro site: %d", st)
	}
	if st := get("/messages"); st != http.StatusFound {
		t.Errorf("sem sessão: %d", st)
	}
	if st := login(base); st != http.StatusFound {
		t.Errorf("criar a senha: %d", st)
	}
	if st := get("/messages"); st != http.StatusOK {
		t.Errorf("com sessão: %d", st)
	}
	if st := get("/mcp"); st != http.StatusUnauthorized {
		t.Errorf("mcp sem token: %d", st)
	}

	for stopped := false; !stopped; {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
			stopped = true
		case <-time.After(200 * time.Millisecond):
		}
	}

	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.WriteString("outraSenhaForte123\n"); err != nil {
		t.Fatal(err)
	}
	out.Close()
	os.Stdin, os.Args = in, []string{"whatsapp-go", "set-password"}
	main()

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if ok, err := owner.New(db).Verify("outraSenhaForte123", false); err != nil || !ok {
		t.Errorf("senha nova recusada: %v", err)
	}
}

func status(t *testing.T, c *http.Client, r *http.Request) int {
	t.Helper()
	resp, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}
