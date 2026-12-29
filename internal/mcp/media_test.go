package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"math/rand"
	"os/exec"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func TestMediaResult(t *testing.T) {
	ctx := context.Background()
	big := image.NewRGBA(image.Rect(0, 0, 2000, 3000))
	rand.Read(big.Pix)
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, big, nil); err != nil {
		t.Fatal(err)
	}
	res, err := mediaResult(ctx, &wa.Media{Kind: "foto", MIME: "image/jpeg", Data: photo.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	img, ok := res.Content[1].(mcp.ImageContent)
	if !ok {
		t.Fatalf("%+v", res.Content)
	}
	raw, _ := base64.StdEncoding.DecodeString(img.Data)
	if c, err := jpeg.DecodeConfig(bytes.NewReader(raw)); err != nil || c.Height != 1600 || c.Width != 1066 {
		t.Errorf("foto reduzida: %+v %v", c, err)
	}

	text := func(m *wa.Media) string {
		t.Helper()
		res, err := mediaResult(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(mcp.TextContent).Text
	}
	if s := text(&wa.Media{Kind: "documento", Name: "a.txt", MIME: "text/plain; charset=utf-8", Data: []byte(strings.Repeat("é", maxDocChars+1))}); !strings.Contains(s, "só os primeiros") || !strings.HasSuffix(s, "é") {
		t.Error("texto longo")
	}
	for _, m := range []*wa.Media{{Kind: "áudio", MIME: "audio/ogg"}, {Kind: "vídeo"}, {Kind: "documento", MIME: "application/zip"}} {
		if _, err := mediaResult(ctx, m); err == nil {
			t.Errorf("%s deveria explicar que não abre", m.Kind)
		}
	}

	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("sem poppler")
	}
	pdf := func(content string) []byte {
		return []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
			"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R/Resources<</Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>>>>>endobj\n" +
			"4 0 obj<</Length 99>>stream\n" + content + "\nendstream endobj\ntrailer<</Root 1 0 R>>\n")
	}
	if s := text(&wa.Media{Kind: "documento", Name: "c.pdf", MIME: "application/pdf", Data: pdf("BT /F1 12 Tf 10 100 Td (Contrato) Tj ET")}); !strings.Contains(s, "Contrato") {
		t.Errorf("PDF: %q", s)
	}
	res, err = mediaResult(ctx, &wa.Media{Kind: "documento", MIME: "application/pdf", Data: pdf("10 10 50 50 re f")})
	if err != nil || len(res.Content) != 2 {
		t.Fatalf("PDF digitalizado: %v %+v", err, res)
	}
}
