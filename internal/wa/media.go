package wa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"slices"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

// Media is a downloaded file. MIME and Name come from the sender: do not trust
// them when serving the file.
type Media struct {
	Kind, MIME, Name string
	Data             []byte
}

// shortcut: files are held in memory, so bigger ones are refused; stream to
// disk if videos over this size matter.
const maxMediaBytes = 64 << 20

type capKey struct{}

// cappedMedia enforces maxMediaBytes on the download itself: the size in the
// message is only what the sender claims. It acts on requests marked with
// capKey, since whatsmeow also fetches the history through this client.
type cappedMedia struct{ http.RoundTripper }

func (c cappedMedia) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.RoundTripper.RoundTrip(r)
	if err != nil || r.Context().Value(capKey{}) == nil {
		return resp, err
	}
	limit := int64(maxMediaBytes + 1024) // room for the encryption padding
	if resp.ContentLength > limit {
		limit = 0 // fail on the first read
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, limit)
	return resp, nil
}

// mediaFile is what every kind of media message has in common.
type mediaFile interface {
	whatsmeow.DownloadableMessage
	GetMimetype() string
	GetFileLength() uint64
}

// mediaPart returns the kind of media in m plus a copy holding only what a
// later download needs, or "" when there is none.
func mediaPart(m *waE2E.Message) (string, *waE2E.Message) {
	video := m.GetVideoMessage()
	if video == nil {
		video = m.GetPtvMessage()
	}
	switch {
	case m.GetImageMessage() != nil:
		c := proto.CloneOf(m.GetImageMessage())
		c.JPEGThumbnail, c.ContextInfo = nil, nil
		return "foto", &waE2E.Message{ImageMessage: c}
	case video != nil:
		c := proto.CloneOf(video)
		c.JPEGThumbnail, c.ContextInfo = nil, nil
		return "vídeo", &waE2E.Message{VideoMessage: c}
	case m.GetAudioMessage() != nil:
		c := proto.CloneOf(m.GetAudioMessage())
		c.ContextInfo = nil
		return "áudio", &waE2E.Message{AudioMessage: c}
	case m.GetDocumentMessage() != nil:
		c := proto.CloneOf(m.GetDocumentMessage())
		c.JPEGThumbnail, c.ContextInfo = nil, nil
		return "documento", &waE2E.Message{DocumentMessage: c}
	case m.GetStickerMessage() != nil:
		c := proto.CloneOf(m.GetStickerMessage())
		c.PngThumbnail, c.ContextInfo = nil, nil
		return "figurinha", &waE2E.Message{StickerMessage: c}
	}
	return "", nil
}

// AudioInfo returns the length and the loudness bars (0 to 100, at most 64)
// that the sender's phone attached to a voice note.
func (w *WA) AudioInfo(chat, id string) (seconds uint32, bars []byte, err error) {
	ref, err := w.db.GetMedia(chat, id)
	if err != nil {
		return 0, nil, err
	}
	var msg waE2E.Message
	if err := proto.Unmarshal(ref.Proto, &msg); err != nil {
		return 0, nil, err
	}
	bars = msg.GetAudioMessage().GetWaveform()
	bars = bars[:min(len(bars), 64)]
	for i := range bars {
		bars[i] = min(bars[i], 100)
	}
	return msg.GetAudioMessage().GetSeconds(), bars, nil
}

func fileOf(m *waE2E.Message) mediaFile {
	switch {
	case m.GetImageMessage() != nil:
		return m.GetImageMessage()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage()
	case m.GetAudioMessage() != nil:
		return m.GetAudioMessage()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage()
	case m.GetStickerMessage() != nil:
		return m.GetStickerMessage()
	}
	return nil
}

func setDirectPath(m *waE2E.Message, path string) {
	switch {
	case m.GetImageMessage() != nil:
		m.ImageMessage.DirectPath = &path
	case m.GetVideoMessage() != nil:
		m.VideoMessage.DirectPath = &path
	case m.GetAudioMessage() != nil:
		m.AudioMessage.DirectPath = &path
	case m.GetDocumentMessage() != nil:
		m.DocumentMessage.DirectPath = &path
	case m.GetStickerMessage() != nil:
		m.StickerMessage.DirectPath = &path
	}
}

func (w *WA) saveMedia(chat, id string, m *waE2E.Message) {
	kind, part := mediaPart(m)
	if kind == "" {
		return
	}
	b, err := proto.Marshal(part)
	if err == nil {
		err = w.db.SaveMedia(chat, id, kind, b)
	}
	if err != nil {
		log.Printf("gravar chave de mídia: %v", err)
	}
}

// Media downloads the file of a message. WhatsApp drops files from its servers
// after a while; then the phone is asked, once, to upload it again.
func (w *WA) Media(ctx context.Context, chat, id string) (*Media, error) {
	m, err := w.fetch(ctx, chat, id)
	if errors.Is(err, errGone) {
		w.setMediaState(chat, id, "gone")
	}
	return m, err
}

func (w *WA) fetch(ctx context.Context, chat, id string) (*Media, error) {
	ref, err := w.db.GetMedia(chat, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("não há arquivo salvo para esta mensagem: ela não é mídia ou chegou antes de o serviço guardar as chaves (parear de novo pode recuperar)")
	}
	if err != nil {
		return nil, err
	}
	m := &waE2E.Message{}
	if err := proto.Unmarshal(ref.Proto, m); err != nil {
		return nil, fmt.Errorf("chave de mídia ilegível: %w", err)
	}
	f := fileOf(m)
	if f == nil {
		return nil, errors.New("tipo de mídia desconhecido")
	}
	media := &Media{Kind: ref.Kind, MIME: f.GetMimetype(), Name: m.GetDocumentMessage().GetFileName()}
	if w.MediaDir != "" {
		if media.Data, err = os.ReadFile(w.mediaPath(chat, id)); err == nil {
			return media, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if ref.State == "gone" { // pairing again brings a new key and another chance
		return nil, fmt.Errorf("%w: expirou no WhatsApp e o celular não conseguiu devolvê-lo", errGone)
	}
	if f.GetFileLength() > maxMediaBytes {
		return nil, fmt.Errorf("%w: grande demais (%d MB, limite %d MB)", errGone, f.GetFileLength()>>20, maxMediaBytes>>20)
	}
	ctx = context.WithValue(ctx, capKey{}, true)
	select { // a page full of photos must not fill the memory
	case w.downloads <- struct{}{}:
		defer func() { <-w.downloads }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, err := w.remote().Download(ctx, f)
	if unavailable(err) {
		log.Printf("mídia (%s, %d bytes) pedida de novo ao celular: %v", ref.Kind, f.GetFileLength(), err)
		var path string
		if path, err = w.requestReupload(ctx, ref, f.GetMediaKey()); err != nil {
			return nil, err
		}
		setDirectPath(m, path)
		data, err = w.remote().Download(ctx, f)
		if errors.Is(err, whatsmeow.ErrInvalidMediaEncSHA256) {
			// Seen with PDFs: the phone encrypts the new copy with a key it does not tell.
			return nil, fmt.Errorf("%w: expirou no WhatsApp, e a cópia reenviada pelo celular não pode ser aberta por aqui; abra no próprio celular", errGone)
		}
		if err == nil {
			w.saveMedia(chat, id, m)
		}
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, fmt.Errorf("%w: maior que o tamanho informado e que o limite de %d MB", errGone, maxMediaBytes>>20)
	}
	if err != nil {
		return nil, fmt.Errorf("baixar do WhatsApp: %w", err)
	}
	media.Data = data
	if w.MediaDir != "" && keeps(chat, ref.Kind) {
		if err := w.archive(chat, id, data); err != nil {
			return nil, fmt.Errorf("guardar o arquivo: %w", err)
		}
		w.setMediaState(chat, id, "saved")
	}
	return media, nil
}

// unavailable reports whether the copy on WhatsApp's servers is gone or damaged.
func unavailable(err error) bool {
	for _, damaged := range []error{whatsmeow.ErrInvalidMediaEncSHA256, whatsmeow.ErrInvalidMediaSHA256, whatsmeow.ErrInvalidMediaHMAC} {
		if errors.Is(err, damaged) {
			return true
		}
	}
	var he whatsmeow.DownloadHTTPError
	return errors.As(err, &he) && slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusGone}, he.StatusCode)
}

const reuploadTimeout = 20 * time.Second

// requestReupload asks the phone to upload an expired file again and returns
// its new path.
func (w *WA) requestReupload(ctx context.Context, ref store.MediaRef, key []byte) (string, error) {
	chat, err := types.ParseJID(ref.ChatJID)
	if err != nil {
		return "", err
	}
	sender, err := types.ParseJID(ref.SenderJID)
	if err != nil {
		return "", err
	}
	reply := make(chan *events.MediaRetry, 1)
	w.mu.Lock()
	w.reuploads[ref.MsgID] = append(w.reuploads[ref.MsgID], reply)
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		left := slices.DeleteFunc(w.reuploads[ref.MsgID], func(c chan *events.MediaRetry) bool { return c == reply })
		if w.reuploads[ref.MsgID] = left; len(left) == 0 {
			delete(w.reuploads, ref.MsgID)
		}
	}()

	info := &types.MessageInfo{ID: ref.MsgID, MessageSource: types.MessageSource{
		Chat: chat, Sender: sender.ToNonAD(), IsFromMe: ref.FromMe, IsGroup: chat.Server == types.GroupServer,
	}}
	if err := w.remote().SendMediaRetryReceipt(ctx, info, key); err != nil {
		return "", fmt.Errorf("pedir o arquivo ao celular: %w", err)
	}
	select {
	case evt := <-reply:
		n, err := whatsmeow.DecryptMediaRetryNotification(evt, key)
		log.Printf("reenvio de mídia (%s, %s): resposta %v, erro %v", chat.Server, sender.Server, n.GetResult(), err)
		if errors.Is(err, whatsmeow.ErrMediaNotAvailableOnPhone) || err == nil && n.GetResult() == waMmsRetry.MediaRetryNotification_NOT_FOUND {
			return "", fmt.Errorf("%w: expirou no WhatsApp e não está mais no celular", errGone)
		}
		if err == nil && n.GetResult() != waMmsRetry.MediaRetryNotification_SUCCESS {
			err = fmt.Errorf("%w: o celular não conseguiu reenviar (%v)", errGone, n.GetResult())
		}
		return n.GetDirectPath(), err
	case <-time.After(reuploadTimeout):
		return "", errors.New("o arquivo expirou no WhatsApp e o celular não respondeu; tente de novo com ele ligado e conectado")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (w *WA) handleReupload(evt *events.MediaRetry) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.reuploads[evt.MessageID] {
		select {
		case c <- evt:
		default: // already answered
		}
	}
}
