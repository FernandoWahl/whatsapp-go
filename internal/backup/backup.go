// Package backup makes, keeps and restores copies of the messages and files. A
// downloaded copy is a tar.gz encrypted with age under a password, so the usual
// tools open it too.
package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"filippo.io/age"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

const (
	configAuto = "backup_auto" // "off" stops the daily copies
	every      = 24 * time.Hour
	keep       = 7

	dbName     = "messages.db"
	mediaDir   = "media/"
	uploadName = "upload.part"

	// Memory taken by the password: 2^16 KiB = 64 MiB. A file asking for more
	// than 256 MiB is refused.
	workFactor, maxWorkFactor = 16, 18
)

var (
	ErrBusy     = errors.New("já há uma restauração em andamento")
	ErrOffset   = errors.New("parte do arquivo fora de ordem")
	ErrPassword = errors.New("senha do arquivo incorreta")
	ErrNoCopy   = errors.New("cópia não encontrada")

	mediaName = regexp.MustCompile(`^[0-9a-f]{64}$`) // see wa.MediaName
	copyName  = regexp.MustCompile(`^auto-(\d+)\.db$`)
)

// Manager keeps the daily copies in a directory, which also holds files in
// transit. It must be on the same disk as the media.
type Manager struct {
	db  *store.DB
	wa  *wa.WA
	dir string

	mu      sync.Mutex
	job     Job
	autoErr string // why the last daily copy failed, "" if it did not
}

// Job is the current or last restore.
type Job struct {
	Running bool
	Failed  bool
	Text    string // result, "" when none was started
}

// Copy is one of the daily copies.
type Copy struct {
	ID   string
	At   time.Time
	Size int64
}

func New(db *store.DB, w *wa.WA, dir string) *Manager { return &Manager{db: db, wa: w, dir: dir} }

// --- daily copies --------------------------------------------------------------

// Run makes the daily copies until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	m.clean(0) // left by a restart
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		err := m.daily(ctx)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.autoErr = ""
		if err != nil {
			log.Printf("cópia automática: %v", err)
			m.autoErr = err.Error()
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			m.clean(24 * time.Hour)
		}
	}
}

// clean removes files in transit untouched for longer than age.
func (m *Manager) clean(age time.Duration) {
	for _, pattern := range []string{uploadName, "tmp-*"} {
		paths, _ := filepath.Glob(filepath.Join(m.dir, pattern)) // fails only on a bad pattern
		for _, p := range paths {
			if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) >= age {
				if err := os.RemoveAll(p); err != nil {
					log.Printf("apagar arquivo temporário: %v", err)
				}
			}
		}
	}
}

func (m *Manager) daily(ctx context.Context) error {
	if on, err := m.Auto(); err != nil || !on {
		return err
	}
	copies, err := m.Copies()
	if err != nil {
		return err
	}
	if len(copies) > 0 && time.Since(copies[0].At) < every {
		return nil
	}
	if n, err := m.db.CountMessages(); err != nil || n == 0 {
		return err
	}
	tmp, err := m.snapshot(ctx)
	if err != nil {
		return err
	}
	defer os.RemoveAll(filepath.Dir(tmp))
	if err := os.Rename(tmp, filepath.Join(m.dir, fmt.Sprintf("auto-%d.db", time.Now().Unix()))); err != nil {
		return err
	}
	for i, c := range copies { // the new one is not in the list
		if i >= keep-1 {
			if err := os.Remove(filepath.Join(m.dir, c.ID)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Copies lists the daily copies, newest first.
func (m *Manager) Copies() ([]Copy, error) {
	entries, err := os.ReadDir(m.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []Copy
	for i := len(entries) - 1; i >= 0; i-- { // sorted by name, thus by time
		name := copyName.FindStringSubmatch(entries[i].Name())
		if name == nil {
			continue
		}
		ts, err := strconv.ParseInt(name[1], 10, 64)
		if err != nil {
			continue
		}
		st, err := entries[i].Info()
		if err != nil {
			return nil, err
		}
		out = append(out, Copy{name[0], time.Unix(ts, 0), st.Size()})
	}
	return out, nil
}

// Auto reports whether the daily copies are on, as they are by default.
func (m *Manager) Auto() (bool, error) {
	v, _, err := m.db.GetConfig(configAuto)
	return v != "off", err
}

func (m *Manager) SetAuto(on bool) error {
	v := "on"
	if !on {
		v = "off"
	}
	return m.db.SetConfig(configAuto, v)
}

// AutoError returns why the last daily copy failed, "" if it did not.
func (m *Manager) AutoError() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.autoErr
}

func (m *Manager) copyPath(id string) (string, error) {
	p := filepath.Join(m.dir, id)
	if !copyName.MatchString(id) {
		return "", ErrNoCopy
	}
	if _, err := os.Stat(p); err != nil {
		return "", ErrNoCopy
	}
	return p, nil
}

// snapshot returns a new copy of the messages, alone in a temporary directory.
func (m *Manager) snapshot(ctx context.Context) (string, error) {
	tmp, err := m.temp()
	if err != nil {
		return "", err
	}
	p := filepath.Join(tmp, dbName)
	if err := m.db.Snapshot(ctx, p, m.wa.Phone()); err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	return p, nil
}

func (m *Manager) temp() (string, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(m.dir, "tmp-*")
}

// --- download ------------------------------------------------------------------

// Prepare returns the function that writes the protected file: the messages of
// now with their files or, given the id of a daily copy, that copy. What can
// fail before the first byte fails here. The function must be called.
func (m *Manager) Prepare(ctx context.Context, id string) (func(w io.Writer, password string) error, error) {
	if id != "" {
		p, err := m.copyPath(id)
		return func(w io.Writer, password string) error { return pack(w, password, p, "") }, err
	}
	p, err := m.snapshot(ctx)
	return func(w io.Writer, password string) error {
		defer os.RemoveAll(filepath.Dir(p))
		return pack(w, password, p, m.wa.MediaDir)
	}, err
}

// pack writes the database and the files in media, "" for none.
func pack(w io.Writer, password, db, media string) error {
	to, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	to.SetWorkFactor(workFactor)
	enc, err := age.Encrypt(w, to)
	if err != nil {
		return err
	}
	gz, err := gzip.NewWriterLevel(enc, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	if err := addFile(tw, dbName, db); err != nil {
		return err
	}
	if media != "" {
		files, err := os.ReadDir(media)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, f := range files {
			if !mediaName.MatchString(f.Name()) {
				continue
			}
			if err := addFile(tw, mediaDir+f.Name(), filepath.Join(media, f.Name())); err != nil {
				return err
			}
		}
	}
	return errors.Join(tw.Close(), gz.Close(), enc.Close())
}

func addFile(tw *tar.Writer, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Size: st.Size(), Mode: 0o600, ModTime: st.ModTime()}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// --- restore -------------------------------------------------------------------

// Upload stores a part of the file to restore. Part zero starts over.
func (m *Manager) Upload(offset int64, part io.Reader) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job.Running {
		return ErrBusy
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(m.dir, uploadName), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if offset < 0 || offset > st.Size() {
		return ErrOffset
	}
	if err := f.Truncate(offset); err != nil { // drops a part cut halfway and sent again
		return err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	_, err = io.Copy(f, part)
	return errors.Join(err, f.Close())
}

// Restore starts merging the daily copy id or, when it is "", the uploaded file.
// Job tells how it goes.
func (m *Manager) Restore(ctx context.Context, id, password string) error {
	var from string
	if id != "" {
		var err error
		if from, err = m.copyPath(id); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job.Running {
		return ErrBusy
	}
	m.job = Job{Running: true}
	go func() {
		added, err := m.restore(ctx, from, password)
		j := Job{Text: "Backup restaurado. " + plural(added)}
		if err != nil {
			log.Printf("restaurar backup: %v", err)
			j = Job{Failed: true, Text: "Não foi possível restaurar: " + err.Error() + "."}
		}
		m.mu.Lock()
		m.job = j
		m.mu.Unlock()
	}()
	return nil
}

func plural(added int) string {
	switch added {
	case 0:
		return "Nenhuma mensagem estava faltando."
	case 1:
		return "1 mensagem recuperada."
	}
	return fmt.Sprintf("%d mensagens recuperadas.", added)
}

// Job returns the current or last restore.
func (m *Manager) Job() Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.job
}

// restore merges the snapshot at from or, when it is "", the uploaded file,
// which is kept on failure so another password can be tried.
func (m *Manager) restore(ctx context.Context, from, password string) (int, error) {
	tmp, err := m.temp()
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)
	upload := filepath.Join(m.dir, uploadName)
	if from == "" {
		if err := unpack(upload, password, tmp); err != nil {
			return 0, err
		}
		from = filepath.Join(tmp, dbName)
	}
	exists := func(dir, name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	added, err := m.db.Merge(ctx, from, m.wa.Phone(), func(chat, id string) bool {
		n := wa.MediaName(chat, id)
		return exists(tmp, n) || exists(m.wa.MediaDir, n)
	})
	if err != nil {
		return 0, err
	}
	if err := m.adopt(tmp, exists); err != nil {
		return 0, fmt.Errorf("mensagens recuperadas, mas faltaram arquivos: %w", err)
	}
	if err := os.Remove(upload); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("apagar o arquivo enviado: %v", err)
	}
	return added, nil
}

// adopt moves the unpacked files that are missing to the media directory, if
// files are kept at all.
func (m *Manager) adopt(tmp string, exists func(dir, name string) bool) error {
	if m.wa.MediaDir == "" {
		return nil
	}
	files, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.wa.MediaDir, 0o700); err != nil {
		return err
	}
	for _, f := range files {
		if !mediaName.MatchString(f.Name()) || exists(m.wa.MediaDir, f.Name()) {
			continue
		}
		if err := os.Rename(filepath.Join(tmp, f.Name()), filepath.Join(m.wa.MediaDir, f.Name())); err != nil {
			return err
		}
	}
	return nil
}

// unpack opens a protected file into dir. The whole file is read before
// returning, which proves it was neither cut nor altered.
func unpack(path, password, dir string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("o arquivo não foi enviado")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := age.NewScryptIdentity(password)
	if err != nil {
		return ErrPassword // empty
	}
	id.SetMaxWorkFactor(maxWorkFactor)
	dec, err := age.Decrypt(bufio.NewReader(f), id)
	if errors.Is(err, age.ErrIncorrectIdentity) {
		return ErrPassword
	}
	if err != nil {
		return store.ErrNotBackup
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		return broken(err)
	}
	found := false
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return broken(err)
		}
		name := strings.TrimPrefix(h.Name, mediaDir)
		if h.Name != dbName && !mediaName.MatchString(name) {
			continue // from a newer version
		}
		found = found || h.Name == dbName
		if err := extract(filepath.Join(dir, name), tr); err != nil {
			return err
		}
	}
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return broken(err)
	}
	if !found {
		return store.ErrNotBackup
	}
	return nil
}

func broken(err error) error { return fmt.Errorf("o arquivo está incompleto ou danificado (%w)", err) }

func extract(path string, r io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}
