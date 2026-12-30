package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/backup"
	"github.com/FernandoWahl/whatsapp-go/internal/owner"
)

const (
	configDownloaded = "backup_downloaded" // when a full backup was last downloaded
	remindAfter      = 30 * 24 * time.Hour
	uploadPart       = 1 << 20 // the limit nginx has by default
)

type copyRow struct{ ID, When, Size string }

func (web *Web) backups(w http.ResponseWriter, r *http.Request) {
	copies, err := web.backup.Copies()
	if err != nil {
		fail(w, "listar as cópias", err)
		return
	}
	rows := make([]copyRow, 0, len(copies))
	for _, c := range copies {
		rows = append(rows, copyRow{c.ID, c.At.In(saoPaulo).Format("02/01/2006 15:04"), megabytes(c.Size)})
	}
	auto, err := web.backup.Auto()
	if err != nil {
		fail(w, "ler a configuração", err)
		return
	}
	v, _, err := web.db.GetConfig(configDownloaded)
	if err != nil {
		fail(w, "ler a configuração", err)
		return
	}
	last, remind := "", true
	if ts, err := strconv.ParseInt(v, 10, 64); err == nil {
		since := time.Since(time.Unix(ts, 0))
		last, remind = ago(since), since > remindAfter
	}
	render(w, backupTmpl, map[string]any{
		"Copies": rows, "Auto": auto, "AutoError": web.backup.AutoError(),
		"Last": last, "Remind": remind, "Min": owner.MinPassword, "Part": uploadPart,
	})
}

func megabytes(n int64) string {
	return fmt.Sprintf("%d MB", max(1, (n+1<<19)>>20))
}

func (web *Web) downloadBackup(w http.ResponseWriter, r *http.Request) {
	pw, id := r.PostFormValue("password"), r.PostFormValue("copy")
	if len([]rune(pw)) < owner.MinPassword || pw != r.PostFormValue("password2") {
		http.Error(w, fmt.Sprintf("a senha deve ter ao menos %d caracteres e ser igual nos dois campos", owner.MinPassword), http.StatusBadRequest)
		return
	}
	write, err := web.backup.Prepare(r.Context(), id)
	if errors.Is(err, backup.ErrNoCopy) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		fail(w, "preparar o backup", err)
		return
	}
	name := "whatsapp-backup-" + time.Now().In(saoPaulo).Format("2006-01-02") + ".tar.gz.age"
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := write(w, pw); err != nil {
		log.Printf("baixar o backup: %v", err)
		panic(http.ErrAbortHandler) // the browser must not take a cut file for a whole one
	}
	if id == "" {
		if err := web.db.SetConfig(configDownloaded, strconv.FormatInt(time.Now().Unix(), 10)); err != nil {
			log.Printf("anotar o download do backup: %v", err)
		}
	}
}

func (web *Web) uploadBackup(w http.ResponseWriter, r *http.Request) {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil {
		http.Error(w, "posição inválida", http.StatusBadRequest)
		return
	}
	err = web.backup.Upload(offset, http.MaxBytesReader(w, r.Body, uploadPart))
	if errors.Is(err, backup.ErrOffset) || errors.Is(err, backup.ErrBusy) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		fail(w, "receber o arquivo", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// restoreBackup asks for the owner's password again: an open session is not
// enough to bring messages in.
func (web *Web) restoreBackup(w http.ResponseWriter, r *http.Request) {
	ok, err := web.owner.Verify(r.PostFormValue("owner"), web.KnownDevice(r))
	if errors.Is(err, owner.ErrLocked) {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	if err != nil || !ok {
		http.Error(w, "senha do painel incorreta", http.StatusForbidden)
		return
	}
	// It goes on after the page is closed.
	err = web.backup.Restore(context.WithoutCancel(r.Context()), r.PostFormValue("copy"), r.PostFormValue("password"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (web *Web) backupJob(w http.ResponseWriter, r *http.Request) { writeJSON(w, web.backup.Job()) }

func (web *Web) setAutoBackup(w http.ResponseWriter, r *http.Request) {
	v := r.PostFormValue("auto")
	if v != "on" && v != "off" {
		http.Error(w, "opção inválida", http.StatusBadRequest)
		return
	}
	if err := web.backup.SetAuto(v == "on"); err != nil {
		fail(w, "gravar a configuração", err)
		return
	}
	http.Redirect(w, r, "/backup", http.StatusSeeOther)
}
