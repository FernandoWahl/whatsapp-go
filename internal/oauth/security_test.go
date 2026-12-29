package oauth

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

const testPassword = "umaSenhaForte123"

type client struct {
	t   *testing.T
	s   *Server
	mux *http.ServeMux
}

func newClient(t *testing.T) *client {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ow := owner.New(db)
	if err := ow.Create(testPassword); err != nil {
		t.Fatal(err)
	}
	c := &client{t, NewServer(db, ow, "https://issuer.test"), http.NewServeMux()}
	c.s.Routes(c.mux)
	c.mux.Handle("/mcp", c.s.RequireToken(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	return c
}

func (c *client) send(r *http.Request) (*http.Response, map[string]string) {
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, r)
	resp := w.Result()
	var raw map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&raw)
	out := map[string]string{}
	for k, v := range raw {
		out[k] = fmt.Sprint(v)
	}
	return resp, out
}

func (c *client) register(redirect, method string) (int, string, string) {
	body := fmt.Sprintf(`{"redirect_uris":[%q],"token_endpoint_auth_method":%q}`, redirect, method)
	resp, out := c.send(httptest.NewRequest("POST", "/register", strings.NewReader(body)))
	return resp.StatusCode, out["client_id"], out["client_secret"]
}

// token posts to /token; basic, when set, is the client id and secret.
func (c *client) token(form url.Values, basic ...string) (int, map[string]string) {
	r := httptest.NewRequest("POST", "/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if len(basic) == 2 {
		r.SetBasicAuth(basic[0], basic[1])
	}
	resp, out := c.send(r)
	return resp.StatusCode, out
}

func (c *client) mcp(token string) int {
	r := httptest.NewRequest("POST", "/mcp", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	resp, _ := c.send(r)
	return resp.StatusCode
}

const redirect = "https://app.example/cb"

// code approves the client and returns the form that trades its code for tokens.
func (c *client) code(id string) url.Values {
	c.t.Helper()
	verifier, challenge := pkcePair()
	r := httptest.NewRequest("POST", "/authorize", strings.NewReader(url.Values{"response_type": {"code"}, "client_id": {id},
		"redirect_uri": {redirect}, "code_challenge": {challenge}, "action": {"approve"}, "password": {testPassword}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, _ := c.send(r)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	return url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"redirect_uri": {redirect}, "code_verifier": {verifier}}
}

func with(form url.Values, kv ...string) url.Values {
	out := url.Values{}
	for k, v := range form {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out.Set(kv[i], kv[i+1])
	}
	return out
}

func refreshForm(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}
}

func TestClientSecretIsChecked(t *testing.T) {
	c := newClient(t)
	_, id, secret := c.register(redirect, "client_secret_post")
	if st, _ := c.token(with(c.code(id), "client_id", id)); st != 401 {
		t.Errorf("sem segredo: %d", st)
	}
	if st, _ := c.token(with(c.code(id), "client_id", id, "client_secret", "errado")); st != 401 {
		t.Errorf("segredo errado: %d", st)
	}
	st, tok := c.token(with(c.code(id), "client_id", id, "client_secret", secret))
	if st != 200 {
		t.Fatalf("segredo no corpo: %d", st)
	}
	if st, _ := c.token(refreshForm(tok["refresh_token"])); st != 401 {
		t.Errorf("renovar sem segredo: %d", st)
	}
	if st, _ := c.token(refreshForm(tok["refresh_token"]), id, secret); st != 200 {
		t.Errorf("segredo no cabeçalho, depois de uma recusa: %d", st)
	}

	// Clients without a secret, or asking for a method we lack, rely on PKCE.
	for _, method := range []string{"none", "private_key_jwt"} {
		_, pub, none := c.register(redirect, method)
		st, tok := c.token(with(c.code(pub), "client_id", pub))
		if st != 200 || none != "" {
			t.Errorf("%s: %d, segredo %q", method, st, none)
		}
		if st, _ := c.token(with(refreshForm(tok["refresh_token"]), "client_id", id)); st != 400 {
			t.Errorf("%s: renovou para outro cliente: %d", method, st)
		}
		if st, _ := c.token(refreshForm(tok["refresh_token"])); st != 200 {
			t.Errorf("%s: renovar: %d", method, st)
		}
	}
}

func TestReplayRevokesTheFamily(t *testing.T) {
	c := newClient(t)
	_, id, _ := c.register(redirect, "none")
	_, other := c.token(with(c.code(id), "client_id", id))
	form := with(c.code(id), "client_id", id)
	_, first := c.token(form)
	_, second := c.token(refreshForm(first["refresh_token"]))

	if st, _ := c.token(refreshForm(first["refresh_token"])); st != 400 || c.mcp(second["access_token"]) != 200 {
		t.Fatalf("repetir logo é só recusado, sem derrubar: %d", st)
	}
	if _, err := c.s.db.Exec(`UPDATE oauth_tokens SET expires_at = expires_at - 120`); err != nil {
		t.Fatal(err)
	}
	if st, _ := c.token(form); st != 400 {
		t.Errorf("código reutilizado: %d", st)
	}
	if c.mcp(second["access_token"]) != 401 {
		t.Error("reuso tardio deveria derrubar os tokens da mesma autorização")
	}
	if c.mcp(other["access_token"]) != 200 {
		t.Error("outra autorização não tem nada com isso")
	}
}

func TestResetCutsEveryAccess(t *testing.T) {
	c := newClient(t)
	_, id, _ := c.register(redirect, "none")
	_, tok := c.token(with(c.code(id), "client_id", id))
	pending := with(c.code(id), "client_id", id)
	if err := c.s.RotateConnectorToken(); err != nil {
		t.Fatal(err)
	}
	fixed, _ := c.s.ConnectorToken()
	if c.mcp(tok["access_token"]) != 200 || c.mcp(fixed) != 200 {
		t.Fatal("os acessos deveriam valer antes da troca")
	}
	if err := c.s.owner.Reset("outraSenhaForte123"); err != nil {
		t.Fatal(err)
	}
	st1, _ := c.token(refreshForm(tok["refresh_token"]))
	st2, _ := c.token(pending)
	if a, b := c.mcp(tok["access_token"]), c.mcp(fixed); a != 401 || b != 401 || st1 != 400 || st2 != 400 {
		t.Errorf("depois da troca: acesso %d, token fixo %d, renovar %d, código %d", a, b, st1, st2)
	}
}

func TestRegistrationIsBounded(t *testing.T) {
	c := newClient(t)
	_, used, _ := c.register(redirect, "none")
	_, _ = c.token(with(c.code(used), "client_id", used))
	last := ""
	for range maxPending + 20 {
		_, last, _ = c.register(redirect, "none")
	}
	var n int
	if err := c.s.db.QueryRow(`SELECT COUNT(*) FROM oauth_clients`).Scan(&n); err != nil || n != maxPending+1 {
		t.Errorf("guardados: %d %v", n, err)
	}
	if !c.s.redirectRegistered(used, redirect) || !c.s.redirectRegistered(last, redirect) {
		t.Error("o aprovado e o mais recente deveriam ficar")
	}
}

func TestConsentWarnsAboutNewSites(t *testing.T) {
	c := newClient(t)
	for _, u := range []string{"https://cl\u0430ude.ai/cb", "https://cl%D0%B0ude.ai/cb", "https://claude.ai@evil.example/cb"} {
		if st, _, _ := c.register(u, "none"); st != 400 {
			t.Errorf("%q aceito: %d", u, st)
		}
	}
	for _, u := range []string{"https://xn--claude.example/cb", "http://localhost:8080/cb", "http://[::1]:8080/cb"} {
		if st, _, _ := c.register(u, "none"); st != 201 {
			t.Errorf("%q recusado: %d", u, st)
		}
	}
	page := func(id string) string {
		w := httptest.NewRecorder()
		c.mux.ServeHTTP(w, httptest.NewRequest("GET", "/authorize?"+url.Values{"response_type": {"code"}, "client_id": {id},
			"redirect_uri": {redirect}, "code_challenge": {"x"}}.Encode(), nil))
		b, _ := io.ReadAll(w.Result().Body)
		return string(b)
	}
	_, id, _ := c.register(redirect, "none")
	if !strings.Contains(page(id), `class="warn"`) {
		t.Error("site novo sem aviso")
	}
	_, _ = c.token(with(c.code(id), "client_id", id))
	if strings.Contains(page(id), `class="warn"`) {
		t.Error("site já autorizado não precisa de aviso")
	}
}

func TestBrokenDatabaseGrantsNothing(t *testing.T) {
	c := newClient(t)
	_, id, _ := c.register(redirect, "none")
	form := with(c.code(id), "client_id", id)
	_, tok := c.token(form)
	form = with(c.code(id), "client_id", id) // not used yet
	// Tokens can be read but no longer marked as used.
	if _, err := c.s.db.Exec(`CREATE TRIGGER t1 BEFORE UPDATE ON oauth_tokens BEGIN SELECT RAISE(ABORT, 'x'); END;
		CREATE TRIGGER t2 BEFORE UPDATE ON oauth_codes BEGIN SELECT RAISE(ABORT, 'x'); END`); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]url.Values{"código": form, "renovar": refreshForm(tok["refresh_token"])} {
		if st, out := c.token(f); st != 500 || out["access_token"] != "" {
			t.Errorf("%s sem poder marcar o uso: %d", name, st)
		}
	}
	c.s.db.Close()
	if st, out := c.token(form); st != 500 || out["access_token"] != "" {
		t.Errorf("banco fora do ar: %d", st)
	}
	if st := c.mcp(tok["access_token"]); st != 500 {
		t.Errorf("acesso com o banco fora do ar: %d", st)
	}
}

func TestDiscoveryAndLongNames(t *testing.T) {
	c := newClient(t)
	if resp, out := c.send(httptest.NewRequest("GET", "/.well-known/oauth-authorization-server", nil)); resp.StatusCode != 200 ||
		out["token_endpoint_auth_methods_supported"] != "[none client_secret_post client_secret_basic]" {
		t.Errorf("descoberta: %d %v", resp.StatusCode, out)
	}
	name := strings.Repeat("n", 500)
	_, out := c.send(httptest.NewRequest("POST", "/register", strings.NewReader(fmt.Sprintf(`{"redirect_uris":[%q],"client_name":%q}`, redirect, name))))
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, httptest.NewRequest("GET", "/authorize?"+url.Values{"response_type": {"code"}, "client_id": {out["client_id"]},
		"redirect_uri": {redirect}, "code_challenge": {"x"}}.Encode(), nil))
	if body := w.Body.String(); strings.Contains(body, name) || !strings.Contains(body, strings.Repeat("n", maxNameLen)+"…") {
		t.Error("nome longo deveria ser cortado")
	}
}

func TestInvalidRequests(t *testing.T) {
	c := newClient(t)
	_, id, _ := c.register(redirect, "none")
	post := func(path, body string) (int, string, string) {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, out := c.send(r)
		return resp.StatusCode, out["error"], resp.Header.Get("Location")
	}
	for _, x := range []struct {
		path, body string
		status     int
		err        string
	}{
		{"/register", "{", 400, "invalid_client_metadata"},
		{"/register", "{}", 400, "invalid_redirect_uri"},
		{"/register", `{"redirect_uris":["ftp://x.example"]}`, 400, "invalid_redirect_uri"},
		{"/token", "%zz", 400, "invalid_request"},
		{"/token", "grant_type=password", 400, "unsupported_grant_type"},
		{"/token", "grant_type=authorization_code", 400, "invalid_request"},
		{"/token", "grant_type=authorization_code&code=x&code_verifier=x", 400, "invalid_grant"},
		{"/token", "grant_type=refresh_token", 400, "invalid_request"},
		{"/token", "grant_type=refresh_token&refresh_token=x", 400, "invalid_grant"},
		{"/token", with(c.code(id), "client_id", "outro").Encode(), 400, "invalid_grant"},
	} {
		if st, e, _ := post(x.path, x.body); st != x.status || e != x.err {
			t.Errorf("%s %s: %d %s", x.path, x.body, st, e)
		}
	}
	for _, path := range []string{"/register", "/token", "/revoke"} {
		if resp, _ := c.send(httptest.NewRequest("GET", path, nil)); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", path, resp.StatusCode)
		}
	}
	if _, out := c.send(httptest.NewRequest("GET", "/.well-known/oauth-protected-resource", nil)); out["resource"] != "https://issuer.test" {
		t.Errorf("recurso protegido: %v", out)
	}

	base := url.Values{"response_type": {"code"}, "client_id": {id}, "redirect_uri": {redirect}, "code_challenge": {"x"}, "state": {"s"}}
	for _, x := range []struct {
		name string
		form url.Values
		loc  string // "" stays on the page
	}{
		{"tipo de resposta", with(base, "response_type", "token"), "error=unsupported_response_type&state=s"},
		{"sem PKCE", with(base, "code_challenge", ""), "error=invalid_request&state=s"},
		{"negado", with(base, "action", "deny"), "error=access_denied&state=s"},
		{"dono já existe", with(base, "action", "create", "password", "outraSenhaForte1", "password2", "outraSenhaForte1"), ""},
		{"ação desconhecida", with(base, "action", "x"), ""},
		{"cliente desconhecido", with(base, "client_id", "x", "action", "deny"), ""},
	} {
		_, _, loc := post("/authorize", x.form.Encode())
		if _, q, _ := strings.Cut(loc, "?"); q != x.loc {
			t.Errorf("%s: %q", x.name, loc)
		}
	}
	for method, target := range map[string]string{"PUT": "/authorize", "GET": "/authorize?" + with(base, "code_challenge_method", "plain").Encode()} {
		if resp, _ := c.send(httptest.NewRequest(method, target, nil)); resp.StatusCode < 400 {
			t.Errorf("%s %s: %d", method, target, resp.StatusCode)
		}
	}
}

func TestFirstPasswordOnConsent(t *testing.T) {
	c := newClient(t)
	if _, err := c.s.db.Exec(`DELETE FROM owner`); err != nil {
		t.Fatal(err)
	}
	_, id, _ := c.register(redirect, "none")
	base := url.Values{"response_type": {"code"}, "client_id": {id}, "redirect_uri": {redirect}, "code_challenge": {"x"}}
	for _, x := range [][3]string{{"approve", testPassword, testPassword}, {"create", testPassword, "diferente"}, {"create", "curta", "curta"}} {
		r := httptest.NewRequest("POST", "/authorize", strings.NewReader(with(base, "action", x[0], "password", x[1], "password2", x[2]).Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if resp, _ := c.send(r); resp.StatusCode != 200 || resp.Header.Get("Location") != "" {
			t.Errorf("%v: %d %s", x, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if ok, _ := c.s.owner.Exists(); ok {
		t.Error("senha criada por um pedido inválido")
	}
}

func TestRevokeEndpoint(t *testing.T) {
	c := newClient(t)
	_, id, _ := c.register(redirect, "none")
	_, tok := c.token(with(c.code(id), "client_id", id))
	r := httptest.NewRequest("POST", "/revoke", strings.NewReader("token="+tok["access_token"]))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := c.send(r); resp.StatusCode != 200 || c.mcp(tok["access_token"]) != 401 {
		t.Errorf("revogar: %d", resp.StatusCode)
	}
}
