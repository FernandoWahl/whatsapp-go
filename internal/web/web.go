// Package web serves the owner-only pages: first-run registration, login,
// the overview, QR pairing, connector access and the message reader. Access is gated by a signed session cookie; the owner credential
// lives in package owner. The visual shell comes from package ui.
package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/oauth"
	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

const (
	cookieName = "wa_session"
	sessionTTL = 12 * time.Hour
)

type Web struct {
	db     *store.DB
	owner  *owner.Owner
	wa     *wa.WA
	oauth  *oauth.Server
	key    []byte
	issuer string
}

// New loads (or creates) the cookie-signing key and returns the web handler.
func New(db *store.DB, ow *owner.Owner, w *wa.WA, oa *oauth.Server, issuer string) (*Web, error) {
	key, err := loadKey(db)
	if err != nil {
		return nil, err
	}
	return &Web{db: db, owner: ow, wa: w, oauth: oa, key: key, issuer: issuer}, nil
}

func (web *Web) Routes(mux *http.ServeMux) {
	mux.HandleFunc("/login", web.login)
	mux.HandleFunc("/logout", web.logout)
	mux.HandleFunc("GET /icon.svg", icon)
	mux.HandleFunc("GET /favicon.ico", icon)
	mux.HandleFunc("GET /{$}", web.guard(web.overview))
	mux.HandleFunc("GET /stats", web.guard(web.stats))
	mux.HandleFunc("GET /pair", web.guard(web.pair))
	mux.HandleFunc("GET /pair.png", web.guard(web.pairPNG))
	mux.HandleFunc("POST /repair", web.guard(web.repair))
	mux.HandleFunc("GET /connector", web.guard(web.connector))
	mux.HandleFunc("POST /connector/revoke", web.guard(web.revokeClient))
	mux.HandleFunc("POST /connector/token/{action}", web.guard(web.connectorToken))
	mux.HandleFunc("POST /settings/toolset", web.guard(web.setToolset))
	mux.HandleFunc("POST /settings/transcription", web.guard(web.setTranscription))
	mux.HandleFunc("GET /messages", web.guard(web.messages))
	mux.HandleFunc("GET /media", web.guard(web.media))
}

// --- auth --------------------------------------------------------------------

func (web *Web) login(w http.ResponseWriter, r *http.Request) {
	exists, err := web.owner.Exists()
	if err != nil {
		http.Error(w, "erro interno", http.StatusInternalServerError)
		return
	}
	if r.Method == http.MethodGet {
		web.renderLogin(w, !exists, "")
		return
	}
	_ = r.ParseForm()
	pw := r.PostForm.Get("password")
	if !exists {
		if pw != r.PostForm.Get("password2") {
			web.renderLogin(w, true, "As senhas não são iguais.")
			return
		}
		if err := web.owner.Create(pw); err != nil {
			web.renderLogin(w, true, err.Error())
			return
		}
	} else {
		ok, err := web.owner.Verify(pw)
		if errors.Is(err, owner.ErrLocked) {
			web.renderLogin(w, false, err.Error())
			return
		}
		if err != nil || !ok {
			web.renderLogin(w, false, "Senha incorreta.")
			return
		}
	}
	web.setSession(w)
	next := "/"
	if !exists {
		next = "/pair"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func (web *Web) logout(w http.ResponseWriter, r *http.Request) {
	web.setCookie(w, "", time.Unix(1, 0))
	http.Redirect(w, r, "/login", http.StatusFound)
}

func (web *Web) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !web.LoggedIn(r) {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		next(w, r)
	}
}

// LoggedIn reports whether the request carries a valid owner session.
func (web *Web) LoggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && web.validSession(c.Value)
}

func (web *Web) setSession(w http.ResponseWriter) {
	exp := time.Now().Add(sessionTTL).Unix()
	web.setCookie(w, web.sign(exp), time.Unix(exp, 0))
}

func (web *Web) setCookie(w http.ResponseWriter, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(web.issuer, "https://"), // off only for plain-HTTP local use
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
	})
}

func (web *Web) sign(exp int64) string {
	p := strconv.FormatInt(exp, 10)
	return p + "." + web.hmacHex(p)
}

func (web *Web) validSession(v string) bool {
	p, sig, ok := strings.Cut(v, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(p, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(web.hmacHex(p)))
}

func (web *Web) hmacHex(p string) string {
	m := hmac.New(sha256.New, web.key)
	m.Write([]byte(p))
	return hex.EncodeToString(m.Sum(nil))
}

func loadKey(db *store.DB) ([]byte, error) {
	if v, ok, err := db.GetConfig("cookie_key"); err != nil {
		return nil, err
	} else if ok {
		return hex.DecodeString(v)
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := db.SetConfig("cookie_key", hex.EncodeToString(k)); err != nil {
		return nil, err
	}
	return k, nil
}
