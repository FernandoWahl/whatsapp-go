package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func addFileTool(s *server.MCPServer, w *wa.WA, guard func(string, toolFunc) server.ToolHandlerFunc) {
	s.AddTool(
		mcp.NewTool("send_file",
			writes("Enviar foto ou documento", false),
			mcp.WithDescription(fmt.Sprintf("Envia um arquivo em nome do dono, para uma pessoa ou grupo. JPEG e PNG vão como foto; o resto, como documento. Diga de onde vem o arquivo, de um só jeito: url (endereço público), content_base64 (só para arquivos pequenos) ou from_chat_jid com from_message_id (repassa o arquivo de uma mensagem que tem o campo media). Limite de %d MB. Chega na hora e não pode ser desfeito por aqui: confirme antes destinatário, arquivo e legenda com o usuário, e só repasse a outra pessoa um arquivo recebido se o usuário pedir.", wa.MaxFileBytes>>20)),
			mcp.WithString("to", mcp.Required(), mcp.Description("chat_jid da conversa (preferível) ou número só com dígitos, com DDI e DDD: 5511999999999")),
			mcp.WithString("url", mcp.Description("Endereço http ou https que devolve o próprio arquivo, sem login")),
			mcp.WithString("content_base64", mcp.Description("Conteúdo do arquivo em base64")),
			mcp.WithString("from_chat_jid", mcp.Description("chat_jid da mensagem cujo arquivo será repassado")),
			mcp.WithString("from_message_id", mcp.Description("message_id dessa mensagem")),
			mcp.WithString("file_name", mcp.Description("Nome com extensão, como contrato.pdf. Obrigatório com content_base64, menos para fotos; nos outros casos, troca o nome original")),
			mcp.WithString("caption", mcp.Description("Legenda, com o texto exato")),
			mcp.WithString("reply_to", mcp.Description("message_id da mensagem desta conversa a citar na resposta")),
		),
		guard(scopeSend, func(ctx context.Context, args map[string]any) (any, error) {
			to := getStr(args, "to")
			if to == "" {
				return nil, errors.New("to é obrigatório")
			}
			name, data, err := fileFrom(ctx, w, args)
			if err != nil {
				return nil, err
			}
			if n := getStr(args, "file_name"); n != "" {
				name = n
			}
			id, kind, err := w.SendFile(ctx, to, name, getStr(args, "caption"), getStr(args, "reply_to"), data)
			if err != nil {
				return nil, err
			}
			return map[string]any{"sent": true, "message_id": id, "sent_as": kind}, nil
		}),
	)
}

func fileFrom(ctx context.Context, w *wa.WA, args map[string]any) (name string, data []byte, err error) {
	addr, content := getStr(args, "url"), getStr(args, "content_base64")
	chat, id := getStr(args, "from_chat_jid"), getStr(args, "from_message_id")
	given := 0
	for _, v := range []string{addr, content, chat + id} {
		if v != "" {
			given++
		}
	}
	switch {
	case given != 1:
		return "", nil, errors.New("informe o arquivo de um só jeito: url, content_base64 ou from_chat_jid com from_message_id")
	case addr != "":
		return fetchFile(ctx, publicClient, addr)
	case content != "":
		if _, after, ok := strings.Cut(content, ";base64,"); ok { // data URL
			content = after
		}
		if data, err = base64.StdEncoding.DecodeString(content); err != nil {
			return "", nil, errors.New("content_base64 não é um base64 válido")
		}
		return "", data, nil
	case chat == "" || id == "":
		return "", nil, errors.New("from_chat_jid e from_message_id vão juntos")
	}
	m, err := w.Media(ctx, chat, id)
	if err != nil {
		return "", nil, err
	}
	return m.Name, m.Data, nil
}

// publicClient only reaches the internet: an address chosen by the AI must not
// open the network where this server runs. The check is on the address really
// dialed, so neither redirects nor DNS get around it, and no proxy is used.
var publicClient = &http.Client{
	Timeout: 2 * time.Minute,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 10 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
			if ap, err := netip.ParseAddrPort(addr); err != nil || !public(ap.Addr()) {
				return errors.New("endereço fora da internet pública")
			}
			return nil
		}}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true,
	},
}

// Ranges IsGlobalUnicast lets through that are not the public internet, or
// that carry another address inside.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate()
}

func fetchFile(ctx context.Context, c *http.Client, addr string) (name string, data []byte, err error) {
	u, err := url.Parse(addr)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return "", nil, errors.New("url inválida: use um endereço http ou https")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("baixar o arquivo: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("baixar o arquivo: o endereço respondeu %s", resp.Status)
	}
	name = path.Base(resp.Request.URL.Path)
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") && !strings.Contains(strings.ToLower(path.Ext(name)), "htm") {
		return "", nil, errors.New("o endereço devolveu uma página, não o arquivo; talvez peça login")
	}
	data, err = io.ReadAll(http.MaxBytesReader(nil, resp.Body, wa.MaxFileBytes))
	if err != nil {
		return "", nil, fmt.Errorf("baixar o arquivo (limite de %d MB): %w", wa.MaxFileBytes>>20, err)
	}
	return name, data, nil
}
