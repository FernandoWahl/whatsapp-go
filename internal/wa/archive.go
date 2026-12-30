package wa

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// WhatsApp deletes files after about 30 days, so the ones worth keeping are
// copied to MediaDir as they arrive.
const (
	archiveEvery  = 30 * time.Second
	archiveMaxAge = 31 * 24 * time.Hour
)

// errGone marks files WhatsApp can no longer deliver: trying again is useless.
var errGone = errors.New("arquivo indisponível")

// keeps reports whether files of this kind and chat are archived: everything
// from direct chats, only audio and documents from groups.
func keeps(chat, kind string) bool {
	jid, err := types.ParseJID(chat)
	if err != nil {
		return false
	}
	switch jid.Server {
	case types.DefaultUserServer, types.HiddenUserServer:
		return true
	case types.GroupServer:
		return kind == "áudio" || kind == "documento"
	}
	return false // status updates and channels
}

// MediaName is the name in MediaDir of the file of a message.
func MediaName(chat, id string) string {
	sum := sha256.Sum256([]byte(chat + "\n" + id))
	return hex.EncodeToString(sum[:])
}

func (w *WA) mediaPath(chat, id string) string {
	return filepath.Join(w.MediaDir, MediaName(chat, id))
}

// archive writes a file whole or not at all.
func (w *WA) archive(chat, id string, data []byte) error {
	if err := os.MkdirAll(w.MediaDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(w.MediaDir, "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op once renamed
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), w.mediaPath(chat, id))
}

// RunArchive keeps copying new files until ctx ends.
func (w *WA) RunArchive(ctx context.Context) {
	tick := time.NewTicker(archiveEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if w.Connected() {
				w.archivePending(ctx)
			}
		}
	}
}

func (w *WA) archivePending(ctx context.Context) {
	refs, err := w.db.PendingMedia(time.Now().Add(-archiveMaxAge).Unix())
	if err != nil {
		log.Printf("listar mídias a guardar: %v", err)
		return
	}
	saved, gone, retry := 0, 0, 0
	for _, r := range refs {
		if ctx.Err() != nil {
			return
		}
		if !keeps(r.ChatJID, r.Kind) {
			w.setMediaState(r.ChatJID, r.MsgID, "skipped")
			continue
		}
		itemCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := w.Media(itemCtx, r.ChatJID, r.MsgID) // archives what it downloads
		cancel()
		switch {
		case err == nil:
			saved++
		case errors.Is(err, errGone):
			gone++
		default:
			retry++
		}
	}
	if saved+gone+retry > 0 {
		log.Printf("mídias guardadas: %d, indisponíveis: %d, a tentar de novo: %d", saved, gone, retry)
	}
}

func (w *WA) setMediaState(chat, id, state string) {
	if err := w.db.SetMediaState(chat, id, state); err != nil {
		log.Printf("marcar mídia: %v", err)
	}
}
