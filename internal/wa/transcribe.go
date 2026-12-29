package wa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

// ConfigTranscription is the config key of the transcription mode. Audios only go
// to Google if the owner asks.
const (
	ConfigTranscription = "transcription"
	TranscribeOff       = "off"
	TranscribeLocal     = "local"
	TranscribeGoogle    = "google"
)

const (
	transcribeEvery = 15 * time.Second
	localPause      = 5 * time.Minute // after a failure
	googlePause     = time.Hour       // likewise: usually the quota or the sign-in
	maxAttempts     = 5
)

// Transcription returns the current mode; off when there is no service for it.
func (w *WA) Transcription() string {
	v, _, err := w.db.GetConfig(ConfigTranscription)
	switch {
	case w.TranscriberURL == "" || err != nil:
		return TranscribeOff
	case v == "":
		return TranscribeLocal
	}
	return v
}

// RunTranscription transcribes the archived voice notes until ctx ends: first
// all of them with Whisper, which is local, then again with Google, which is
// better. While Google fails, the Whisper text stays.
func (w *WA) RunTranscription(ctx context.Context) {
	tick := time.NewTicker(transcribeEvery)
	defer tick.Stop()
	var localAfter, googleAfter time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if w.Transcription() != TranscribeOff && time.Now().After(localAfter) {
			if !w.transcribePending(ctx, store.ByNone, "whisper") {
				localAfter = time.Now().Add(localPause)
			}
		}
		if w.Transcription() == TranscribeGoogle && time.Now().After(googleAfter) {
			if !w.transcribePending(ctx, "whisper", "google") {
				googleAfter = time.Now().Add(googlePause)
			}
		}
	}
}

// transcribePending redoes with one service the audios last done by another. It
// stops at the first failure and reports whether there was none.
func (w *WA) transcribePending(ctx context.Context, done, by string) bool {
	refs, err := w.db.PendingTranscripts(done, maxAttempts)
	if err != nil {
		log.Printf("listar áudios a transcrever: %v", err)
		return false
	}
	for _, r := range refs {
		if mode := w.Transcription(); ctx.Err() != nil || mode == TranscribeOff || by == "google" && mode != TranscribeGoogle {
			return true
		}
		text, err := w.transcribe(ctx, r, by)
		if err == nil {
			err = w.db.SetTranscript(r.ChatJID, r.MsgID, text, by)
		}
		if err != nil {
			log.Printf("transcrever com %s: %v", by, err)
			if errors.Is(err, errRefused) {
				if err := w.db.CountAttempt(r.ChatJID, r.MsgID); err != nil {
					log.Printf("contar tentativa: %v", err)
				}
			}
			return false
		}
	}
	if len(refs) > 0 {
		log.Printf("áudios transcritos com %s: %d", by, len(refs))
	}
	return true
}

// errRefused means the service answered but could not do this audio, unlike a
// service that is down.
var errRefused = errors.New("não transcreveu")

func (w *WA) transcribe(ctx context.Context, r store.MediaRef, by string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	m, err := w.Media(ctx, r.ChatJID, r.MsgID)
	if err != nil {
		return "", err
	}
	path := map[string]string{"whisper": "/local", "google": "/google"}[by]
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.TranscriberURL+path, bytes.NewReader(m.Data))
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct{ Text, Error string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("resposta %s: %w", resp.Status, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: %s", errRefused, out.Error)
	}
	return out.Text, nil
}
