// Package web serves the owner-only pages: first-run registration, login,
// the overview, QR pairing, connector access, the message reader, scheduled messages and backups. Access is gated by a signed session cookie; the owner credential
// lives in package owner. The visual shell comes from package ui.
package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/backup"
	"github.com/FernandoWahl/whatsapp-go/internal/oauth"
	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

const (
	cookieName   = "wa_session"
	sessionTTL   = 12 * time.Hour
	deviceCookie = "wa_device" // marks a browser that has signed in; grants no access
	deviceTTL    = 365 * 24 * time.Hour

	// Config entries. Dropping one voids every cookie made from it.
	sessionKey = "cookie_key"
	deviceKey  = "device_key"
)

type Web struct {
	db     *store.DB
	owner  *owner.Owner
	wa     *wa.WA
	oauth  *oauth.Server
	backup *backup.Manager
	issuer string
}

// New returns the web handler.
func New(db *store.DB, ow *owner.Owner, w *wa.WA, oa *oauth.Server, bk *backup.Manager, issuer string) *Web {
	return &Web{db: db, owner: ow, wa: w, oauth: oa, backup: bk, issuer: issuer}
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
	mux.HandleFunc("POST /messages/block", web.guard(web.blockChat))
	mux.HandleFunc("GET /scheduled", web.guard(web.scheduled))
	mux.HandleFunc("POST /scheduled/cancel", web.guard(web.cancelScheduled))
	mux.HandleFunc("GET /media", web.guard(web.media))
	mux.HandleFunc("GET /backup", web.guard(web.backups))
	mux.HandleFunc("POST /backup/download", web.guard(web.downloadBackup))
	mux.HandleFunc("POST /backup/upload", web.guard(web.uploadBackup))
	mux.HandleFunc("POST /backup/restore", web.guard(web.restoreBackup))
	mux.HandleFunc("GET /backup/job", web.guard(web.backupJob))
	mux.HandleFunc("POST /settings/backup", web.guard(web.setAutoBackup))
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
		ok, err := web.owner.Verify(pw, web.KnownDevice(r))
		if errors.Is(err, owner.ErrLocked) {
			web.renderLogin(w, false, err.Error())
			return
		}
		if err != nil || !ok {
			web.renderLogin(w, false, "Senha incorreta.")
			return
		}
	}
	if err := errors.Join(web.setSession(w), web.setDevice(w)); err != nil {
		log.Printf("abrir a sessão: %v", err)
		http.Error(w, "erro interno", http.StatusInternalServerError)
		return
	}
	next := "/"
	if !exists {
		next = "/pair"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

// logout ends every open session, so a copied cookie dies with it.
func (web *Web) logout(w http.ResponseWriter, r *http.Request) {
	if web.LoggedIn(r) {
		if _, err := web.db.Exec(`DELETE FROM config WHERE key = ?`, sessionKey); err != nil {
			log.Printf("encerrar as sessões: %v", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
	}
	web.setCookie(w, cookieName, "", time.Unix(1, 0))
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

// KnownDevice reports whether this browser has signed in before.
func (web *Web) KnownDevice(r *http.Request) bool {
	c, err := r.Cookie(deviceCookie)
	if err != nil {
		return false
	}
	want, err := web.secret(deviceKey)
	if err != nil {
		log.Printf("ler a chave dos navegadores: %v", err)
		return false
	}
	return hmac.Equal([]byte(c.Value), []byte(want))
}

func (web *Web) setDevice(w http.ResponseWriter) error {
	v, err := web.secret(deviceKey)
	if err == nil {
		web.setCookie(w, deviceCookie, v, time.Now().Add(deviceTTL))
	}
	return err
}

func (web *Web) setSession(w http.ResponseWriter) error {
	exp := time.Now().Add(sessionTTL)
	v, err := web.sign(exp.Unix())
	if err == nil {
		web.setCookie(w, cookieName, v, exp)
	}
	return err
}

func (web *Web) setCookie(w http.ResponseWriter, name, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(web.issuer, "https://"), // off only for plain-HTTP local use
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
	})
}

func (web *Web) sign(exp int64) (string, error) {
	p := strconv.FormatInt(exp, 10)
	mac, err := web.hmacHex(p)
	return p + "." + mac, err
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
	want, err := web.hmacHex(p)
	if err != nil {
		log.Printf("conferir a sessão: %v", err)
		return false
	}
	return hmac.Equal([]byte(sig), []byte(want))
}

func (web *Web) hmacHex(p string) (string, error) {
	k, err := web.secret(sessionKey)
	if err != nil {
		return "", err
	}
	key, err := hex.DecodeString(k)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(p))
	return hex.EncodeToString(m.Sum(nil)), nil
}

// secret returns the random value kept under a config entry, creating it when
// missing. It is read every time, so set-password takes effect at once.
func (web *Web) secret(name string) (string, error) {
	if v, ok, err := web.db.GetConfig(name); err != nil || ok {
		return v, err
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return "", err
	}
	v := hex.EncodeToString(k)
	return v, web.db.SetConfig(name, v)
}
