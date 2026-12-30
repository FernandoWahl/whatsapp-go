// Package oauth is a small, self-contained OAuth 2.0 authorization server:
// just enough for a claude.ai custom connector to sign in and call the MCP
// endpoint. It supports Dynamic Client Registration (RFC 7591), the
// authorization-code grant with PKCE S256 (required), refresh tokens, and
// the discovery documents claude.ai looks for. The single owner (see package
// owner) is the only human who can approve.
package oauth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/ui"
)

const (
	codeTTL    = 5 * time.Minute
	accessTTL  = time.Hour
	refreshTTL = 30 * 24 * time.Hour

	replayGrace = time.Minute // an old token repeated this soon is a retry, not a theft
	maxPending  = 100         // applications registered and never approved
	maxNameLen  = 60
)

// AllowedScopes are the only scopes this server understands.
var AllowedScopes = []string{"whatsapp:read", "whatsapp:send", "whatsapp:admin"}

type Server struct {
	db     *store.DB
	owner  *owner.Owner
	issuer string // e.g. https://wa.example.com, no trailing slash

	// LoggedIn reports whether the request carries an owner session, which
	// spares the password on the consent screen.
	LoggedIn func(*http.Request) bool

	// KnownDevice reports whether the browser has signed in before.
	KnownDevice func(*http.Request) bool
}

func NewServer(db *store.DB, ow *owner.Owner, issuer string) *Server {
	no := func(*http.Request) bool { return false }
	return &Server{db: db, owner: ow, issuer: strings.TrimRight(issuer, "/"), LoggedIn: no, KnownDevice: no}
}

// Routes registers the OAuth endpoints on mux.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("/.well-known/oauth-authorization-server", s.metadata)
	mux.HandleFunc("/.well-known/oauth-protected-resource", s.protectedResource)
	mux.HandleFunc("/register", s.register)
	mux.HandleFunc("/authorize", s.authorize)
	mux.HandleFunc("/token", s.token)
	mux.HandleFunc("/revoke", s.revoke)
}

// --- discovery ---------------------------------------------------------------

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                s.issuer,
		"authorization_endpoint":                s.issuer + "/authorize",
		"token_endpoint":                        s.issuer + "/token",
		"registration_endpoint":                 s.issuer + "/register",
		"revocation_endpoint":                   s.issuer + "/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
		"scopes_supported":                      AllowedScopes,
	})
}

func (s *Server) protectedResource(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.issuer,
		"authorization_servers":    []string{s.issuer},
		"scopes_supported":         AllowedScopes,
		"bearer_methods_supported": []string{"header"},
	})
}

// --- dynamic client registration (RFC 7591) ---------------------------------

type regRequest struct {
	RedirectURIs            []string `json:"redirect_uris"`
	ClientName              string   `json:"client_name"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	Scope                   string   `json:"scope"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	var req regRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_client_metadata", "corpo JSON inválido")
		return
	}
	if len(req.RedirectURIs) == 0 {
		writeErr(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris é obrigatório")
		return
	}
	for _, u := range req.RedirectURIs {
		if !validRedirect(u) {
			writeErr(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri inválido: "+u)
			return
		}
	}
	clientID := "cli_" + randID()
	authMethod := req.TokenEndpointAuthMethod
	if authMethod != "client_secret_post" && authMethod != "client_secret_basic" {
		authMethod = "none" // PKCE still protects it; the reply tells the client
	}
	var secret, secretHash string
	if authMethod != "none" {
		secret = randID()
		secretHash = sha256hex(secret)
	}
	uris, _ := json.Marshal(req.RedirectURIs)
	_, err := s.db.Exec(
		`INSERT INTO oauth_clients(client_id, client_secret_hash, redirect_uris, name, created_at) VALUES(?,?,?,?,?)`,
		clientID, nullable(secretHash), string(uris), req.ClientName, time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "falha ao registrar cliente")
		return
	}
	// Anyone can register, so only the latest never-approved ones are kept.
	if _, err := s.db.Exec(
		`DELETE FROM oauth_clients WHERE client_id IN (
		   SELECT client_id FROM oauth_clients c
		   WHERE NOT EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.client_id = c.client_id)
		     AND NOT EXISTS (SELECT 1 FROM oauth_codes o WHERE o.client_id = c.client_id)
		   ORDER BY rowid DESC LIMIT -1 OFFSET ?)`, maxPending); err != nil {
		log.Printf("limpar aplicativos nunca aprovados: %v", err)
	}
	resp := map[string]any{
		"client_id":                  clientID,
		"client_id_issued_at":        time.Now().Unix(),
		"redirect_uris":              req.RedirectURIs,
		"token_endpoint_auth_method": authMethod,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"client_name":                req.ClientName,
	}
	if secret != "" {
		resp["client_secret"] = secret
	}
	writeJSON(w, http.StatusCreated, resp)
}

// --- authorization endpoint --------------------------------------------------

type authParams struct {
	ResponseType  string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	State         string
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	var p authParams
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		p = authParams{
			ResponseType:  q.Get("response_type"),
			ClientID:      q.Get("client_id"),
			RedirectURI:   q.Get("redirect_uri"),
			CodeChallenge: q.Get("code_challenge"),
			Scope:         q.Get("scope"),
			State:         q.Get("state"),
		}
		if m := q.Get("code_challenge_method"); m != "" && m != "S256" {
			errorPage(w, http.StatusBadRequest, "Somente PKCE S256 é suportado.")
			return
		}
	} else if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			errorPage(w, http.StatusBadRequest, "Formulário inválido.")
			return
		}
		p = authParams{
			ResponseType:  r.PostForm.Get("response_type"),
			ClientID:      r.PostForm.Get("client_id"),
			RedirectURI:   r.PostForm.Get("redirect_uri"),
			CodeChallenge: r.PostForm.Get("code_challenge"),
			Scope:         r.PostForm.Get("scope"),
			State:         r.PostForm.Get("state"),
		}
	} else {
		errorPage(w, http.StatusMethodNotAllowed, "Método não suportado.")
		return
	}

	// Validate the client and redirect_uri BEFORE trusting any redirect.
	if !s.redirectRegistered(p.ClientID, p.RedirectURI) {
		errorPage(w, http.StatusBadRequest, "client_id ou redirect_uri não reconhecido.")
		return
	}
	if p.ResponseType != "code" {
		s.redirectErr(w, r, p, "unsupported_response_type")
		return
	}
	if p.CodeChallenge == "" {
		s.redirectErr(w, r, p, "invalid_request") // PKCE required
		return
	}
	p.Scope = normalizeScope(p.Scope)

	ownerExists, err := s.owner.Exists()
	if err != nil {
		errorPage(w, http.StatusInternalServerError, "Erro interno.")
		return
	}

	if r.Method == http.MethodGet {
		s.renderConsent(w, r, p, !ownerExists, "")
		return
	}

	// POST: an action from the consent/first-run page.
	switch r.PostForm.Get("action") {
	case "deny":
		s.redirectErr(w, r, p, "access_denied")
		return
	case "create":
		if ownerExists {
			s.renderConsent(w, r, p, false, "Já existe um dono. Faça login.")
			return
		}
		pw := r.PostForm.Get("password")
		if pw != r.PostForm.Get("password2") {
			s.renderConsent(w, r, p, true, "As senhas não são iguais.")
			return
		}
		if err := s.owner.Create(pw); err != nil {
			s.renderConsent(w, r, p, true, err.Error())
			return
		}
	case "approve":
		if !ownerExists {
			s.renderConsent(w, r, p, true, "Crie a conta dona primeiro.")
			return
		}
		if s.LoggedIn(r) {
			break
		}
		ok, err := s.owner.Verify(r.PostForm.Get("password"), s.KnownDevice(r))
		if errors.Is(err, owner.ErrLocked) {
			s.renderConsent(w, r, p, false, err.Error())
			return
		}
		if err != nil || !ok {
			s.renderConsent(w, r, p, false, "Senha incorreta.")
			return
		}
	default:
		errorPage(w, http.StatusBadRequest, "Ação inválida.")
		return
	}

	// Approved (or just-created owner): issue an authorization code.
	code := randID()
	_, err = s.db.Exec(
		`INSERT INTO oauth_codes(code, client_id, redirect_uri, code_challenge, scope, expires_at, used) VALUES(?,?,?,?,?,?,0)`,
		sha256hex(code), p.ClientID, p.RedirectURI, p.CodeChallenge, p.Scope, time.Now().Add(codeTTL).Unix())
	if err != nil {
		errorPage(w, http.StatusInternalServerError, "Falha ao emitir código.")
		return
	}
	redirectTo(w, r, p.RedirectURI, url.Values{"code": {code}, "state": {p.State}})
}

// --- token endpoint ----------------------------------------------------------

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	if err := r.ParseForm(); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_request", "formulário inválido")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.tokenFromCode(w, r)
	case "refresh_token":
		s.tokenFromRefresh(w, r)
	default:
		writeErr(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type não suportado")
	}
}

func (s *Server) tokenFromCode(w http.ResponseWriter, r *http.Request) {
	code := r.PostForm.Get("code")
	clientID, secret := credentials(r)
	redirectURI := r.PostForm.Get("redirect_uri")
	verifier := r.PostForm.Get("code_verifier")
	if code == "" || verifier == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "code e code_verifier obrigatórios")
		return
	}

	var gotClient, gotRedirect, challenge, scope string
	var expires int64
	err := s.db.QueryRow(
		`SELECT client_id, redirect_uri, code_challenge, scope, expires_at FROM oauth_codes WHERE code = ?`,
		sha256hex(code)).Scan(&gotClient, &gotRedirect, &challenge, &scope, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "código inválido")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
		return
	}
	// Single use: burn it regardless of outcome below.
	first, err := s.claim(`UPDATE oauth_codes SET used = 1 WHERE code = ? AND used = 0`, code)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
		return
	}
	if !first {
		s.replayed(sha256hex(code))
	}
	if !first || time.Now().Unix() > expires {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "código expirado ou já usado")
		return
	}
	if gotClient != clientID || gotRedirect != redirectURI {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "client_id/redirect_uri não conferem")
		return
	}
	if !verifyPKCE(verifier, challenge) {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "PKCE inválido")
		return
	}
	if !s.authenticated(w, clientID, secret) {
		return
	}
	s.issueTokens(w, clientID, scope, sha256hex(code))
}

func (s *Server) tokenFromRefresh(w http.ResponseWriter, r *http.Request) {
	refresh := r.PostForm.Get("refresh_token")
	if refresh == "" {
		writeErr(w, http.StatusBadRequest, "invalid_request", "refresh_token obrigatório")
		return
	}
	var clientID, scope, family string
	var expires int64
	err := s.db.QueryRow(
		`SELECT client_id, scope, expires_at, family FROM oauth_tokens WHERE token_hash = ? AND kind = 'refresh'`,
		sha256hex(refresh)).Scan(&clientID, &scope, &expires, &family)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "refresh_token inválido")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
		return
	}
	id, secret := credentials(r)
	if id != "" && id != clientID {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "refresh_token de outro cliente")
		return
	}
	if !s.authenticated(w, clientID, secret) {
		return
	}
	// Rotate: the old refresh token works only once.
	first, err := s.claim(`UPDATE oauth_tokens SET revoked = 1 WHERE token_hash = ? AND revoked = 0`, refresh)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
		return
	}
	if !first {
		s.replayed(family)
	}
	if !first || time.Now().Unix() > expires {
		writeErr(w, http.StatusBadRequest, "invalid_grant", "refresh_token expirado ou revogado")
		return
	}
	s.issueTokens(w, clientID, scope, cmp.Or(family, sha256hex(refresh)))
}

// credentials reads the client id and secret from the Basic header or the form.
func credentials(r *http.Request) (id, secret string) {
	if u, p, ok := r.BasicAuth(); ok { // form-encoded inside the header, RFC 6749 2.3.1
		id, err1 := url.QueryUnescape(u)
		secret, err2 := url.QueryUnescape(p)
		if err1 == nil && err2 == nil {
			return id, secret
		}
		return u, p
	}
	return r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
}

// authenticated checks the secret of clients that were given one, and answers
// the request when it is wrong.
func (s *Server) authenticated(w http.ResponseWriter, clientID, secret string) bool {
	var want sql.NullString
	err := s.db.QueryRow(`SELECT client_secret_hash FROM oauth_clients WHERE client_id = ?`, clientID).Scan(&want)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
		return false
	}
	if err != nil || want.String != "" && subtle.ConstantTimeCompare([]byte(sha256hex(secret)), []byte(want.String)) != 1 {
		log.Printf("oauth: segredo do cliente recusado (enviado: %v)", secret != "")
		w.Header().Set("WWW-Authenticate", `Basic realm="token"`)
		writeErr(w, http.StatusUnauthorized, "invalid_client", "client_secret ausente ou incorreto")
		return false
	}
	return true
}

// claim runs an update that only the first use of a code or token can make.
func (s *Server) claim(update, value string) (bool, error) {
	res, err := s.db.Exec(update, sha256hex(value))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// replayed handles a second use of a code or refresh token: one of the two
// users stole it, so everything descending from that approval is revoked.
func (s *Server) replayed(family string) {
	if family == "" { // issued before families were recorded
		return
	}
	recent := time.Now().Add(refreshTTL - replayGrace).Unix()
	_, err := s.db.Exec(
		`UPDATE oauth_tokens SET revoked = 1 WHERE family = ? AND NOT EXISTS (
		   SELECT 1 FROM oauth_tokens WHERE family = ? AND kind = 'refresh' AND expires_at > ?)`, family, family, recent)
	if err != nil {
		log.Printf("oauth: revogar tokens reutilizados: %v", err)
	}
}

func (s *Server) issueTokens(w http.ResponseWriter, clientID, scope, family string) {
	access := randID()
	refresh := randID()
	now := time.Now()
	_, err1 := s.db.Exec(
		`INSERT INTO oauth_tokens(token_hash, kind, client_id, scope, expires_at, revoked, family) VALUES(?,?,?,?,?,0,?)`,
		sha256hex(access), "access", clientID, scope, now.Add(accessTTL).Unix(), family)
	_, err2 := s.db.Exec(
		`INSERT INTO oauth_tokens(token_hash, kind, client_id, scope, expires_at, revoked, family) VALUES(?,?,?,?,?,0,?)`,
		sha256hex(refresh), "refresh", clientID, scope, now.Add(refreshTTL).Unix(), family)
	if err1 != nil || err2 != nil {
		writeErr(w, http.StatusInternalServerError, "server_error", "falha ao emitir tokens")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  access,
		"token_type":    "Bearer",
		"expires_in":    int(accessTTL.Seconds()),
		"refresh_token": refresh,
		"scope":         scope,
	})
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	_ = r.ParseForm()
	tok := r.PostForm.Get("token")
	if tok != "" {
		_, _ = s.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE token_hash = ?`, sha256hex(tok))
	}
	w.WriteHeader(http.StatusOK) // RFC 7009: 200 regardless
}

// --- bearer middleware -------------------------------------------------------

type ctxKey int

const scopeKey ctxKey = 0

// RequireToken rejects requests without a valid access token and, on success,
// puts the granted scope string in the request context (see ScopeFrom).
func (s *Server) RequireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		tok, ok := strings.CutPrefix(auth, "Bearer ")
		if !ok || tok == "" {
			s.challenge(w)
			return
		}
		if strings.HasPrefix(tok, tokenPrefix) {
			want, err := s.ConnectorToken()
			if err != nil {
				writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
				return
			}
			if want == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(want)) != 1 {
				s.challenge(w)
				return
			}
			next.ServeHTTP(w, r.WithContext(contextWithScope(r.Context(), strings.Join(AllowedScopes, " "))))
			return
		}
		var scope string
		var expires int64
		var revoked int
		err := s.db.QueryRow(
			`SELECT scope, expires_at, revoked FROM oauth_tokens WHERE token_hash = ? AND kind = 'access'`,
			sha256hex(tok)).Scan(&scope, &expires, &revoked)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (revoked == 1 || time.Now().Unix() > expires)) {
			s.challenge(w)
			return
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "server_error", "erro interno")
			return
		}
		ctx := contextWithScope(r.Context(), scope)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate",
		`Bearer resource_metadata="`+s.issuer+`/.well-known/oauth-protected-resource"`)
	writeErr(w, http.StatusUnauthorized, "invalid_token", "token ausente ou inválido")
}

// --- connector token ---------------------------------------------------------

const (
	tokenPrefix = "wamcp_"
	tokenConfig = "connector_token"
)

// ConnectorToken returns the owner's fixed token, for clients without OAuth
// (scripts, Claude Code), or "" when there is none. It is kept readable because
// the panel can reveal it; the same database already holds the WhatsApp session.
func (s *Server) ConnectorToken() (string, error) {
	v, _, err := s.db.GetConfig(tokenConfig)
	return v, err
}

// RotateConnectorToken replaces the fixed token; the previous one stops working.
func (s *Server) RotateConnectorToken() error {
	return s.db.SetConfig(tokenConfig, tokenPrefix+randID())
}

// DisableConnectorToken removes the fixed token.
func (s *Server) DisableConnectorToken() error { return s.db.SetConfig(tokenConfig, "") }

// --- authorized clients ------------------------------------------------------

// Client is an application that currently holds access.
type Client struct {
	ID, Name, Host string
	Permissions    []string
	LastSeen       int64 // when it last obtained tokens
}

// Clients lists the applications holding a live refresh token.
func (s *Server) Clients() ([]Client, error) {
	rows, err := s.db.Query(
		`SELECT c.client_id, COALESCE(c.name, ''), c.redirect_uris, t.scope, MAX(t.expires_at) last
		 FROM oauth_tokens t JOIN oauth_clients c ON c.client_id = t.client_id
		 WHERE t.kind = 'refresh' AND t.revoked = 0 AND t.expires_at > ?
		 GROUP BY c.client_id ORDER BY last DESC`, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Client
	for rows.Next() {
		var c Client
		var urisJSON, scope string
		var expires int64
		if err := rows.Scan(&c.ID, &c.Name, &urisJSON, &scope, &expires); err != nil {
			return nil, err
		}
		var uris []string
		if err := json.Unmarshal([]byte(urisJSON), &uris); err != nil {
			return nil, err
		}
		if len(uris) > 0 {
			c.Host = hostOf(uris[0])
		}
		c.Name = cmp.Or(c.Name, c.Host)
		for _, sc := range strings.Fields(scope) {
			c.Permissions = append(c.Permissions, permissions[sc].Label)
		}
		c.LastSeen = expires - int64(refreshTTL.Seconds())
		out = append(out, c)
	}
	return out, rows.Err()
}

// RevokeClient cuts an application off at once, including pending codes.
func (s *Server) RevokeClient(id string) error {
	if _, err := s.db.Exec(`UPDATE oauth_codes SET used = 1 WHERE client_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE oauth_tokens SET revoked = 1 WHERE client_id = ?`, id)
	return err
}

// --- helpers -----------------------------------------------------------------

func (s *Server) redirectRegistered(clientID, redirectURI string) bool {
	if clientID == "" || !validRedirect(redirectURI) { // rules may be newer than the registration
		return false
	}
	var urisJSON string
	err := s.db.QueryRow(`SELECT redirect_uris FROM oauth_clients WHERE client_id = ?`, clientID).Scan(&urisJSON)
	if err != nil {
		return false
	}
	var uris []string
	if json.Unmarshal([]byte(urisJSON), &uris) != nil {
		return false
	}
	for _, u := range uris {
		if subtle.ConstantTimeCompare([]byte(u), []byte(redirectURI)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) redirectErr(w http.ResponseWriter, r *http.Request, p authParams, code string) {
	redirectTo(w, r, p.RedirectURI, url.Values{"error": {code}, "state": {p.State}})
}

func redirectTo(w http.ResponseWriter, r *http.Request, base string, q url.Values) {
	u, err := url.Parse(base)
	if err != nil {
		errorPage(w, http.StatusBadRequest, "redirect_uri inválido.")
		return
	}
	rq := u.Query()
	for k, vs := range q {
		if len(vs) > 0 && vs[0] != "" {
			rq.Set(k, vs[0])
		}
	}
	u.RawQuery = rq.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func normalizeScope(req string) string {
	if strings.TrimSpace(req) == "" {
		return strings.Join(AllowedScopes, " ")
	}
	var kept []string
	for _, s := range strings.Fields(req) {
		for _, a := range AllowedScopes {
			if s == a {
				kept = append(kept, s)
			}
		}
	}
	if len(kept) == 0 {
		return strings.Join(AllowedScopes, " ")
	}
	return strings.Join(kept, " ")
}

func verifyPKCE(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	calc := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(calc), []byte(challenge)) == 1
}

func validRedirect(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.User != nil {
		return false
	}
	// A host with other alphabets can look just like a known one on the consent
	// screen. Real ones arrive as punycode (xn--…), which is easy to tell apart.
	if strings.ContainsFunc(p.Host, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false
	}
	// https anywhere; http only for loopback (claude.ai uses https).
	switch p.Scheme {
	case "https":
		return p.Host != ""
	case "http":
		h := p.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	default:
		return false
	}
}

func randID() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func errorPage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = errTmpl.Execute(w, msg)
}

// contextWithScope / ScopeFrom carry the granted scope to the MCP layer.
func contextWithScope(ctx context.Context, scope string) context.Context {
	return context.WithValue(ctx, scopeKey, scope)
}

// WithScope attaches a granted scope string to ctx (used to bridge the scope
// from the HTTP request into the MCP handler context).
func WithScope(ctx context.Context, scope string) context.Context {
	return contextWithScope(ctx, scope)
}

// HasScope reports whether the space-separated scope string grants want.
func HasScope(scope, want string) bool {
	for _, s := range strings.Fields(scope) {
		if s == want {
			return true
		}
	}
	return false
}

// ScopeFrom returns the granted scope string from a request context.
func ScopeFrom(ctx context.Context) string {
	if v, ok := ctx.Value(scopeKey).(string); ok {
		return v
	}
	return ""
}

// --- templates ---------------------------------------------------------------

var errTmpl = template.Must(template.New("err").Parse(ui.Doc("Erro", `
<div class="card big" style="width:100%;max-width:452px">
 <h1>Não foi possível continuar</h1>
 <p class="sub">{{.}}</p>
</div>`)))

type permission struct {
	Icon          template.HTML
	Label, Detail string
}

type consentData struct {
	P        authParams
	FirstRun bool
	LoggedIn bool
	Error    string
	Name     string // chosen by the client itself, so Host is always shown too
	Host     string
	Initial  string
	NewHost  bool // no application of this site has access yet
	Scopes   []permission
}

var permissions = map[string]permission{
	"whatsapp:read":  {template.HTML(ui.Icon("search", "20")), "Ler e buscar mensagens", "conversas, contatos e histórico"},
	"whatsapp:send":  {template.HTML(ui.Icon("send", "20")), "Enviar mensagens", "textos e arquivos, na hora ou agendados, em seu nome"},
	"whatsapp:admin": {template.HTML(ui.Icon("group", "20")), "Criar e gerenciar grupos", "criar grupos e ajustar participantes"},
}

func (s *Server) renderConsent(w http.ResponseWriter, r *http.Request, p authParams, firstRun bool, errMsg string) {
	d := consentData{P: p, FirstRun: firstRun, LoggedIn: s.LoggedIn(r), Error: errMsg, Host: hostOf(p.RedirectURI)}
	var name sql.NullString
	if err := s.db.QueryRow(`SELECT name FROM oauth_clients WHERE client_id = ?`, p.ClientID).Scan(&name); err != nil {
		errorPage(w, http.StatusInternalServerError, "Erro interno.")
		return
	}
	d.Name = cmp.Or(name.String, d.Host)
	if n := []rune(d.Name); len(n) > maxNameLen { // must not push the rest off the screen
		d.Name = string(n[:maxNameLen]) + "…"
	}
	clients, err := s.Clients()
	if err != nil {
		errorPage(w, http.StatusInternalServerError, "Erro interno.")
		return
	}
	d.NewHost = !slices.ContainsFunc(clients, func(c Client) bool { return c.Host == d.Host })
	d.Initial = strings.ToUpper(string([]rune(d.Name)[:1]))
	for _, sc := range strings.Fields(p.Scope) {
		d.Scopes = append(d.Scopes, permissions[sc])
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = consentTmpl.Execute(w, d)
}

func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil && p.Host != "" {
		return p.Host
	}
	return u
}

var consentTmpl = template.Must(template.New("consent").Parse(ui.Doc("Autorizar", `
<div class="stack" style="max-width:452px;gap:18px">
 <div class="card big">
  <div style="display:flex;align-items:center;justify-content:center;gap:14px;margin-bottom:22px;color:#B4BDB8">
   <div class="logo" style="width:48px;height:48px;border-radius:13px;background:#D97757;font-weight:700;font-size:20px">{{.Initial}}</div>
   `+ui.Icon("arrow", "26")+`
   <div class="logo" style="width:48px;height:48px;border-radius:13px">`+ui.Icon("logo", "26")+`</div>
  </div>
  <h1 style="text-align:center;font-size:22px;line-height:1.25;overflow-wrap:anywhere">Permitir que {{.Name}} acesse seu WhatsApp MCP?</h1>
  <p class="sub" style="margin:10px 0 22px;text-align:center;font-size:13px">{{if .FirstRun}}Primeiro acesso: crie a senha de dono{{else if .LoggedIn}}Conectado como <b>dono</b>{{else}}Confirme com a senha de dono{{end}} · <b>{{.Host}}</b></p>
  {{if .Error}}<div class="err" role="alert">{{.Error}}</div>{{end}}
  {{if .NewHost}}<div class="warn" role="note"><b>{{.Host}}</b> ainda não tem acesso. O nome acima foi escolhido pelo próprio aplicativo: só aprove se o endereço estiver certo e foi você quem começou esta conexão agora.</div>{{end}}
  <div class="perm">{{range .Scopes}}<div>{{.Icon}}<div><b>{{.Label}}</b><div class="d">{{.Detail}}</div></div></div>{{end}}</div>
  <form method="post" action="/authorize">
   <input type="hidden" name="response_type" value="{{.P.ResponseType}}">
   <input type="hidden" name="client_id" value="{{.P.ClientID}}">
   <input type="hidden" name="redirect_uri" value="{{.P.RedirectURI}}">
   <input type="hidden" name="code_challenge" value="{{.P.CodeChallenge}}">
   <input type="hidden" name="scope" value="{{.P.Scope}}">
   <input type="hidden" name="state" value="{{.P.State}}">
   {{if or .FirstRun (not .LoggedIn)}}<div style="margin-bottom:22px">
    <label class="fl" for="pw">Senha de dono</label>
    <input id="pw" type="password" name="password" autofocus autocomplete="{{if .FirstRun}}new-password{{else}}current-password{{end}}" placeholder="{{if .FirstRun}}mínimo 12 caracteres{{else}}sua senha de dono{{end}}">
    {{if .FirstRun}}<label class="fl" for="pw2">Confirmar senha</label>
    <input id="pw2" type="password" name="password2" autocomplete="new-password" placeholder="repita a senha">{{end}}
   </div>{{end}}
   <div class="pair" style="flex-direction:row-reverse">
    <button class="btn" type="submit" name="action" value="{{if .FirstRun}}create{{else}}approve{{end}}">{{if .FirstRun}}Criar e aprovar{{else}}Aprovar{{end}}</button>
    <button class="btn ghost" type="submit" name="action" value="deny">Negar</button>
   </div>
  </form>
 </div>
 <p class="foot">Protegido por PKCE. Ao aprovar, você volta para {{.Host}} e o acesso pode ser revogado a qualquer momento no painel.</p>
</div>`)))
