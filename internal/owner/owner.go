// Package owner holds the single-owner credential: the one-time registration
// that gates configuration, pairing, and the OAuth consent. Passwords are
// stored as argon2id hashes, never in clear.
package owner

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

// MinPassword is the shortest owner password accepted at registration.
const MinPassword = 12

// After maxFails wrong passwords in a row, one attempt is allowed per lockFor.
const (
	maxFails = 5
	lockFor  = time.Minute
)

// argon2id parameters (OWASP-ish baseline for an interactive login).
const (
	argonTime    = 1
	argonMem     = 64 * 1024 // 64 MiB
	argonThreads = 4
	argonKeyLen  = 32
	saltLen      = 16
)

var (
	ErrExists   = errors.New("owner já existe")
	ErrNoOwner  = errors.New("nenhum owner cadastrado")
	ErrLocked   = errors.New("muitas tentativas; aguarde um minuto e tente de novo")
	ErrTooShort = fmt.Errorf("a senha deve ter ao menos %d caracteres", MinPassword)
)

// Owner also serializes password hashing: each hash takes 64 MiB, so parallel
// attempts could exhaust a small container.
//
// shortcut: the lockout is global, so an attacker can delay the owner's login
// (open sessions keep working); go per-IP if that happens.
type Owner struct {
	db *store.DB

	mu    sync.Mutex
	fails int
	until time.Time
}

func New(db *store.DB) *Owner { return &Owner{db: db} }

// Exists reports whether the one-time registration has been done.
func (o *Owner) Exists() (bool, error) {
	var n int
	if err := o.db.QueryRow(`SELECT COUNT(*) FROM owner WHERE id = 1`).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// Create performs the one-time owner registration. It fails if an owner
// already exists or the password is too short.
func (o *Owner) Create(password string) error {
	if len([]rune(password)) < MinPassword {
		return ErrTooShort
	}
	exists, err := o.Exists()
	if err != nil {
		return err
	}
	if exists {
		return ErrExists
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	h, err := hash(password)
	if err != nil {
		return err
	}
	_, err = o.db.Exec(`INSERT INTO owner(id, password_hash, created_at) VALUES (1, ?, ?)`,
		h, time.Now().Unix())
	return err
}

// Reset replaces the owner password and drops the key that signs session
// cookies, so a restart ends every open session. For use from the server only.
func (o *Owner) Reset(password string) error {
	if len([]rune(password)) < MinPassword {
		return ErrTooShort
	}
	h, err := hash(password)
	if err != nil {
		return err
	}
	res, err := o.db.Exec(`UPDATE owner SET password_hash = ? WHERE id = 1`, h)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNoOwner
	}
	_, err = o.db.Exec(`DELETE FROM config WHERE key = 'cookie_key'`)
	return err
}

// Verify reports whether password matches the stored owner credential.
// Comparison is constant-time. Returns ErrNoOwner if none is registered
// and ErrLocked after too many wrong attempts.
func (o *Owner) Verify(password string) (bool, error) {
	var h string
	err := o.db.QueryRow(`SELECT password_hash FROM owner WHERE id = 1`).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNoOwner
	}
	if err != nil {
		return false, err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if time.Now().Before(o.until) {
		return false, ErrLocked
	}
	ok, err := verify(password, h)
	if err != nil {
		return false, err
	}
	if ok {
		o.fails = 0
		return true, nil
	}
	if o.fails++; o.fails >= maxFails {
		o.until = time.Now().Add(lockFor)
	}
	return false, nil
}

func hash(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMem, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMem, argonTime, argonThreads, b64(salt), b64(key)), nil
}

func verify(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("formato de hash inválido")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, err
	}
	var mem, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, t, mem, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
