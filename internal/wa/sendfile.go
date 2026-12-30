package wa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // photo formats WhatsApp shows
	_ "image/png"
	"log"
	"mime"
	"net/http"
	"path"
	"strings"
	"unicode"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// MaxFileBytes is the biggest file sent.
const MaxFileBytes = maxMediaBytes

// Types the standard library does not know and the phone needs to open the file.
var officeTypes = map[string]string{
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".csv":  "text/csv", ".txt": "text/plain", ".zip": "application/zip",
}

// SendFile sends data as a photo, if it is a JPEG or PNG, or else as a document
// called name. caption and replyTo, the stored message to quote, may be empty.
// shortcut: photos go without a preview, so they show blank until downloaded;
// add JPEGThumbnail if that bothers.
func (w *WA) SendFile(ctx context.Context, to, name, caption, replyTo string, data []byte) (id, kind string, err error) {
	jid, err := parseJID(to)
	if err != nil {
		return "", "", err
	}
	if len(data) == 0 {
		return "", "", errors.New("o arquivo está vazio")
	}
	if len(data) > MaxFileBytes {
		return "", "", fmt.Errorf("arquivo grande demais (limite de %d MB)", MaxFileBytes>>20)
	}
	var quote *waE2E.ContextInfo
	if replyTo != "" {
		if quote, err = w.quote(jid, replyTo); err != nil {
			return "", "", err
		}
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	photo := err == nil && (format == "jpeg" || format == "png")
	name = fileName(name)
	if !photo && name == "" {
		return "", "", errors.New("diga o nome do arquivo, com a extensão")
	}
	as := whatsmeow.MediaDocument
	if photo {
		as = whatsmeow.MediaImage
	}
	up, err := w.remote().Upload(ctx, data, as)
	if err != nil {
		return "", "", fmt.Errorf("enviar o arquivo ao WhatsApp: %w", err)
	}
	var text *string
	if caption != "" {
		text = &caption
	}
	msg := &waE2E.Message{}
	if photo {
		msg.ImageMessage = &waE2E.ImageMessage{
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
			Mimetype: proto.String("image/" + format), Width: proto.Uint32(uint32(cfg.Width)), Height: proto.Uint32(uint32(cfg.Height)),
			Caption: text, ContextInfo: quote,
		}
	} else {
		msg.DocumentMessage = &waE2E.DocumentMessage{
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
			Mimetype: proto.String(mimeOf(name, data)), FileName: &name, Title: &name,
			Caption: text, ContextInfo: quote,
		}
	}
	if id, err = w.send(ctx, jid, msg, ""); err != nil {
		return "", "", err
	}
	kind, _ = mediaPart(msg)
	chat := w.storedChat(jid).String()
	w.saveMedia(chat, id, msg)
	if w.MediaDir != "" && keeps(chat, kind) {
		if err := w.archive(chat, id, data); err != nil {
			log.Printf("guardar o arquivo enviado: %v", err) // it was sent all the same
		} else {
			w.setMediaState(chat, id, "saved")
		}
	}
	return id, kind, nil
}

// fileName keeps only the last part of a path, without control characters.
func fileName(s string) string {
	s = path.Base(strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"))
	if s == "." || s == "/" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // Cf can disguise the extension
			return -1
		}
		return r
	}, s)
}

func mimeOf(name string, data []byte) string {
	ext := strings.ToLower(path.Ext(name))
	if t, ok := officeTypes[ext]; ok {
		return t
	}
	t := mime.TypeByExtension(ext)
	if t == "" {
		t = http.DetectContentType(data)
	}
	t, _, _ = strings.Cut(t, ";")
	return t
}
