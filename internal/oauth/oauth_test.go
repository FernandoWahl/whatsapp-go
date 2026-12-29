package oauth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func newTest(t *testing.T) (*httptest.Server, *http.Client) {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	ow := owner.New(db)
	s := NewServer(db, ow, "http://issuer.test")

	mux := http.NewServeMux()
	s.Routes(mux)
	mux.Handle("/mcp", s.RequireToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"scope":"` + ScopeFrom(r.Context()) + `"}`))
	})))

	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // don't follow redirects; inspect Location
	}}
	return ts, client
}

func pkcePair() (verifier, challenge string) {
	verifier = randID()
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func registerClient(t *testing.T, ts *httptest.Server, c *http.Client, redirect string) string {
	t.Helper()
	body := `{"redirect_uris":["` + redirect + `"],"client_name":"Test","token_endpoint_auth_method":"none"}`
	resp, err := c.Post(ts.URL+"/register", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d", resp.StatusCode)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	id, _ := out["client_id"].(string)
	if id == "" {
		t.Fatal("register sem client_id")
	}
	return id
}

func postForm(t *testing.T, c *http.Client, u string, form url.Values) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("post %s: %v", u, err)
	}
	return resp
}

// authorizeAndGetCode drives /authorize and returns the code from the redirect.
func authorizeAndGetCode(t *testing.T, ts *httptest.Server, c *http.Client, clientID, redirect, challenge, action, password string) string {
	t.Helper()
	form := url.Values{
		"response_type":  {"code"},
		"client_id":      {clientID},
		"redirect_uri":   {redirect},
		"code_challenge": {challenge},
		"scope":          {"whatsapp:read whatsapp:send"},
		"state":          {"st-123"},
		"action":         {action},
		"password":       {password},
		"password2":      {password},
	}
	resp := postForm(t, c, ts.URL+"/authorize", form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d (esperava 302)", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Query().Get("state") != "st-123" {
		t.Fatalf("state não repassado: %q", loc.Query().Get("state"))
	}
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("sem code no redirect: %s", resp.Header.Get("Location"))
	}
	return code
}

func exchange(t *testing.T, ts *httptest.Server, c *http.Client, clientID, redirect, code, verifier string) *http.Response {
	t.Helper()
	return postForm(t, c, ts.URL+"/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	})
}

func TestFullFlowFirstRun(t *testing.T) {
	ts, c := newTest(t)
	const redirect = "https://claude.ai/cb"
	clientID := registerClient(t, ts, c, redirect)
	verifier, challenge := pkcePair()

	// First run: create owner + authorize in one step.
	code := authorizeAndGetCode(t, ts, c, clientID, redirect, challenge, "create", "umaSenhaForte123")

	resp := exchange(t, ts, c, clientID, redirect, code, verifier)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("token status = %d", resp.StatusCode)
	}
	var tok map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&tok)
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	if access == "" || refresh == "" {
		t.Fatalf("faltou access/refresh: %+v", tok)
	}
	if tok["scope"] != "whatsapp:read whatsapp:send" {
		t.Fatalf("scope inesperado: %v", tok["scope"])
	}

	// Access the guarded endpoint.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+access)
	r2, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET /mcp: %v", err)
	}
	defer r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("/mcp com token = %d", r2.StatusCode)
	}

	// Refresh.
	r3 := postForm(t, c, ts.URL+"/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
	})
	defer r3.Body.Close()
	if r3.StatusCode != http.StatusOK {
		t.Fatalf("refresh = %d", r3.StatusCode)
	}
}

func TestMCPRequiresToken(t *testing.T) {
	ts, c := newTest(t)
	resp, err := c.Get(ts.URL + "/mcp")
	if err != nil {
		t.Fatalf("GET /mcp: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/mcp sem token = %d (esperava 401)", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("WWW-Authenticate sem resource_metadata: %q", resp.Header.Get("WWW-Authenticate"))
	}
}

func TestCodeIsSingleUse(t *testing.T) {
	ts, c := newTest(t)
	const redirect = "https://claude.ai/cb"
	clientID := registerClient(t, ts, c, redirect)
	verifier, challenge := pkcePair()
	code := authorizeAndGetCode(t, ts, c, clientID, redirect, challenge, "create", "umaSenhaForte123")

	r1 := exchange(t, ts, c, clientID, redirect, code, verifier)
	r1.Body.Close()
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("1ª troca = %d", r1.StatusCode)
	}
	r2 := exchange(t, ts, c, clientID, redirect, code, verifier)
	defer r2.Body.Close()
	if r2.StatusCode == http.StatusOK {
		t.Fatal("reuso do código deveria falhar")
	}
}

func TestBadPKCE(t *testing.T) {
	ts, c := newTest(t)
	const redirect = "https://claude.ai/cb"
	clientID := registerClient(t, ts, c, redirect)
	_, challenge := pkcePair()
	code := authorizeAndGetCode(t, ts, c, clientID, redirect, challenge, "create", "umaSenhaForte123")

	wrong, _ := pkcePair() // verifier que não corresponde ao challenge
	resp := exchange(t, ts, c, clientID, redirect, code, wrong)
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("PKCE incorreto deveria falhar")
	}
}

func TestUnregisteredRedirectRejected(t *testing.T) {
	ts, c := newTest(t)
	const redirect = "https://claude.ai/cb"
	clientID := registerClient(t, ts, c, redirect)
	_, challenge := pkcePair()
	form := url.Values{
		"response_type":  {"code"},
		"client_id":      {clientID},
		"redirect_uri":   {"https://evil.example/cb"},
		"code_challenge": {challenge},
		"action":         {"create"},
		"password":       {"umaSenhaForte123"},
	}
	resp := postForm(t, c, ts.URL+"/authorize", form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("redirect não registrado = %d (esperava 400)", resp.StatusCode)
	}
}

func TestSecondRunLoginWrongPassword(t *testing.T) {
	ts, c := newTest(t)
	const redirect = "https://claude.ai/cb"
	clientID := registerClient(t, ts, c, redirect)
	_, challenge := pkcePair()
	// create owner first
	_ = authorizeAndGetCode(t, ts, c, clientID, redirect, challenge, "create", "umaSenhaForte123")

	// now a fresh authorize with wrong password must NOT redirect with a code
	_, ch2 := pkcePair()
	form := url.Values{
		"response_type":  {"code"},
		"client_id":      {clientID},
		"redirect_uri":   {redirect},
		"code_challenge": {ch2},
		"action":         {"approve"},
		"password":       {"errada-errada"},
	}
	resp := postForm(t, c, ts.URL+"/authorize", form)
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusFound {
		t.Fatal("senha errada não deveria emitir código")
	}
}

func TestSessionApprovesAndRevokeCutsAccess(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ow := owner.New(db)
	if err := ow.Create("umaSenhaForte123"); err != nil {
		t.Fatal(err)
	}
	s := NewServer(db, ow, "http://issuer.test")
	s.LoggedIn = func(*http.Request) bool { return true }
	mux := http.NewServeMux()
	s.Routes(mux)
	mux.Handle("/mcp", s.RequireToken(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	const redirect = "https://claude.ai/cb"
	id := registerClient(t, ts, c, redirect)
	if cl, err := s.Clients(); err != nil || len(cl) != 0 {
		t.Fatalf("registrar não dá acesso: %v %v", cl, err)
	}
	verifier, challenge := pkcePair()
	code := authorizeAndGetCode(t, ts, c, id, redirect, challenge, "approve", "")
	resp := postForm(t, c, ts.URL+"/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"client_id": {id}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	defer resp.Body.Close()
	var tok map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&tok)
	access, _ := tok["access_token"].(string)

	call := func() int {
		req, _ := http.NewRequest("POST", ts.URL+"/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+access)
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if call() != 200 {
		t.Fatal("token recém-emitido recusado")
	}
	cl, err := s.Clients()
	if err != nil || len(cl) != 1 || cl[0].Host != "claude.ai" || len(cl[0].Permissions) != 2 {
		t.Fatalf("clientes: %+v %v", cl, err)
	}
	if err := s.RevokeClient(id); err != nil {
		t.Fatal(err)
	}
	if call() != 401 {
		t.Fatal("cliente revogado ainda tem acesso")
	}
}
