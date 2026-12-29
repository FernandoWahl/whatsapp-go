package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // decoder for shrink
	"mime"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

const (
	maxDocChars  = 60000
	maxDocPages  = 3 // of a PDF without text, sent as images
	maxImageSide = 1600
)

// mediaResult turns a file into something the model can read: an image or text.
func mediaResult(ctx context.Context, m *wa.Media) (*mcp.CallToolResult, error) {
	mt, _, err := mime.ParseMediaType(m.MIME)
	if err != nil {
		mt = ""
	}
	switch {
	case m.Kind == "áudio":
		return nil, errors.New("áudio não abre por aqui; a transcrição, quando existe, está no texto da mensagem, e o dono pode ouvi-lo no painel")
	case m.Kind == "vídeo":
		return nil, errors.New("vídeos não podem ser vistos por aqui; o dono pode abrir este no painel")
	case mt == "image/jpeg" || mt == "image/png" || mt == "image/webp" || mt == "image/gif":
		data, mt := shrink(m.Data, mt)
		return mcp.NewToolResultImage(m.Name, base64.StdEncoding.EncodeToString(data), mt), nil
	case mt == "application/pdf":
		return pdfResult(ctx, m)
	case strings.HasPrefix(mt, "text/") || mt == "application/json" || mt == "application/xml":
		return docText(m.Name, strings.ToValidUTF8(string(m.Data), "\uFFFD")), nil
	}
	return nil, fmt.Errorf("não sei ler arquivos do tipo %q (%s); o dono pode baixar no painel", mt, m.Name)
}

func docText(name, text string) *mcp.CallToolResult {
	note := ""
	if r := []rune(text); len(r) > maxDocChars {
		text, note = string(r[:maxDocChars]), fmt.Sprintf(" (só os primeiros %d caracteres)", maxDocChars)
	}
	return mcp.NewToolResultText("Documento " + name + note + ":\n\n" + text)
}

func pdfResult(ctx context.Context, m *wa.Media) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	run := func(name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdin = bytes.NewReader(m.Data)
		return cmd.Output()
	}
	text, err := run("pdftotext", "-layout", "-", "-")
	if err != nil {
		return nil, fmt.Errorf("ler o PDF: %w", err)
	}
	if len(bytes.TrimSpace(text)) > 0 {
		return docText(m.Name, string(text)), nil
	}
	res := mcp.NewToolResultText(fmt.Sprintf("Documento %s: PDF sem texto (digitalizado). Imagens das primeiras páginas, até %d:", m.Name, maxDocPages))
	for p := 1; p <= maxDocPages; p++ {
		n := strconv.Itoa(p)
		img, err := run("pdftoppm", "-jpeg", "-scale-to", strconv.Itoa(maxImageSide), "-f", n, "-l", n, "-")
		if err != nil || len(img) == 0 {
			if p == 1 {
				return nil, fmt.Errorf("converter o PDF em imagem: %v", err)
			}
			break // past the last page
		}
		res.Content = append(res.Content, mcp.NewImageContent(base64.StdEncoding.EncodeToString(img), "image/jpeg"))
	}
	return res, nil
}

// shrink reduces big photos, which clients reject or bill dearly. Anything it
// cannot decode is returned as it came.
func shrink(data []byte, mt string) ([]byte, string) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || max(cfg.Width, cfg.Height) <= maxImageSide && len(data) <= 1<<20 || cfg.Width*cfg.Height > 50_000_000 {
		return data, mt
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, mt
	}
	b := src.Bounds()
	long := max(b.Dx(), b.Dy())
	side := min(long, maxImageSide)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, b.Dx()*side/long), max(1, b.Dy()*side/long)))
	for y := range dst.Rect.Dy() {
		for x := range dst.Rect.Dx() {
			dst.Set(x, y, src.At(b.Min.X+x*long/side, b.Min.Y+y*long/side))
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 80}); err != nil {
		return data, mt
	}
	return out.Bytes(), "image/jpeg"
}
