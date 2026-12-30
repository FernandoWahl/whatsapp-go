package web

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/FernandoWahl/whatsapp-go/internal/mcp"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/ui"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func render(w http.ResponseWriter, t *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := t.Execute(w, data); err != nil {
		log.Printf("página %s: %v", t.Name(), err)
	}
}

func fail(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	http.Error(w, "erro: "+what, http.StatusInternalServerError)
}

func (web *Web) host() string {
	_, h, _ := strings.Cut(web.issuer, "://")
	return h
}

func (web *Web) renderLogin(w http.ResponseWriter, firstRun bool, errMsg string) {
	t := loginTmpl
	if firstRun {
		t = setupTmpl
	}
	render(w, t, map[string]any{"Error": errMsg, "Host": web.host()})
}

// --- overview ----------------------------------------------------------------

// status is what the overview shows and /stats refreshes, already formatted.
type status struct {
	Paired    bool
	Connected bool
	State     string
	StateCSS  string
	Phone     string
	Last      string
	Memory    string
	Messages  string
	Chats     string
	Syncing   bool
	SyncPct   int
	Access    string
}

func (web *Web) status() (status, error) {
	msgs, err := web.db.CountMessages()
	if err != nil {
		return status{}, err
	}
	chats, err := web.db.CountChats()
	if err != nil {
		return status{}, err
	}
	last, err := web.db.LastMessageTS()
	if err != nil {
		return status{}, err
	}
	clients, err := web.oauth.Clients()
	if err != nil {
		return status{}, err
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	s := status{
		Paired: web.wa.Paired(), Connected: web.wa.Connected(),
		Phone: maskPhone(web.wa.Phone()), Last: "nenhuma mensagem ainda",
		Memory:   fmt.Sprintf("%d MB em uso", (mem.Sys-mem.HeapReleased)>>20),
		Messages: thousands(msgs), Chats: thousands(chats),
	}
	if last > 0 {
		s.Last = "Última mensagem " + ago(time.Since(time.Unix(last, 0)))
	}
	switch {
	case !s.Paired:
		s.State, s.StateCSS = "Não pareado", "no"
	case !s.Connected:
		s.State, s.StateCSS = "Reconectando", "warn"
	default:
		s.State = "Conectado"
	}
	s.SyncPct, s.Syncing = web.wa.Syncing()
	switch len(clients) {
	case 0:
		s.Access = "OAuth ativo · nenhum cliente autorizado"
	case 1:
		s.Access = "OAuth ativo · 1 cliente autorizado (" + clients[0].Host + ")"
	default:
		s.Access = fmt.Sprintf("OAuth ativo · %d clientes autorizados", len(clients))
	}
	return s, nil
}

func (web *Web) overview(w http.ResponseWriter, r *http.Request) {
	s, err := web.status()
	if err != nil {
		fail(w, "ler o banco", err)
		return
	}
	tok, err := web.oauth.ConnectorToken()
	if err != nil {
		fail(w, "ler o token", err)
		return
	}
	if tok != "" {
		tok = "wamcp_" + strings.Repeat("•", 28) + tok[len(tok)-4:]
	}
	counts, err := web.db.TranscriptCounts()
	if err != nil {
		fail(w, "contar transcrições", err)
		return
	}
	render(w, overviewTmpl, map[string]any{
		"S": s, "MCP": web.host() + "/mcp", "Token": tok,
		"Minimal": mcp.Minimal(web.db), "Tools": mcp.ToolCount,
		"Transcriber": web.wa.TranscriberURL != "", "Mode": web.wa.Transcription(),
		"Whisper": counts["whisper"], "Google": counts["google"], "Waiting": counts[store.ByNone],
	})
}

func (web *Web) stats(w http.ResponseWriter, r *http.Request) {
	s, err := web.status()
	if err != nil {
		fail(w, "ler o banco", err)
		return
	}
	writeJSON(w, s)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func (web *Web) setToolset(w http.ResponseWriter, r *http.Request) {
	v := r.PostFormValue("toolset")
	if v != "minimal" && v != "full" {
		http.Error(w, "conjunto inválido", http.StatusBadRequest)
		return
	}
	if err := web.db.SetConfig(mcp.ConfigToolset, v); err != nil {
		fail(w, "gravar a configuração", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (web *Web) setTranscription(w http.ResponseWriter, r *http.Request) {
	v := r.PostFormValue("mode")
	if v != wa.TranscribeOff && v != wa.TranscribeLocal && v != wa.TranscribeGoogle {
		http.Error(w, "modo inválido", http.StatusBadRequest)
		return
	}
	if err := web.db.SetConfig(wa.ConfigTranscription, v); err != nil {
		fail(w, "gravar a configuração", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (web *Web) connectorToken(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "reveal":
		var tok string
		if tok, err = web.oauth.ConnectorToken(); err == nil {
			writeJSON(w, map[string]string{"token": tok})
			return
		}
	case "rotate":
		err = web.oauth.RotateConnectorToken()
	case "disable":
		err = web.oauth.DisableConnectorToken()
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, "alterar o token", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- connector ---------------------------------------------------------------

type clientRow struct {
	ID, Name, Host, Permissions, Seen string
}

func (web *Web) connector(w http.ResponseWriter, r *http.Request) {
	clients, err := web.oauth.Clients()
	if err != nil {
		fail(w, "listar clientes", err)
		return
	}
	rows := make([]clientRow, 0, len(clients))
	for _, c := range clients {
		rows = append(rows, clientRow{c.ID, c.Name, c.Host, strings.Join(c.Permissions, ", "),
			ago(time.Since(time.Unix(c.LastSeen, 0)))})
	}
	blocked, err := web.wa.Blocked(r.Context())
	if err != nil {
		fail(w, "ler as conversas bloqueadas", err)
		return
	}
	chats := make([]chatRow, 0, len(blocked))
	for _, jid := range blocked {
		chats = append(chats, chatRow{JID: jid, Name: web.wa.ChatName(r.Context(), jid)})
	}
	render(w, connectorTmpl, map[string]any{
		"Blocked": chats,
		"URL":     web.issuer + "/mcp", "Clients": rows, "Public": strings.HasPrefix(web.issuer, "https://"),
	})
}

func (web *Web) revokeClient(w http.ResponseWriter, r *http.Request) {
	if err := web.oauth.RevokeClient(r.PostFormValue("client_id")); err != nil {
		fail(w, "revogar o acesso", err)
		return
	}
	http.Redirect(w, r, "/connector", http.StatusSeeOther)
}

// --- pairing -----------------------------------------------------------------

func (web *Web) pair(w http.ResponseWriter, r *http.Request) {
	if web.wa.Paired() {
		s, err := web.status()
		if err != nil {
			fail(w, "ler o banco", err)
			return
		}
		render(w, pairedTmpl, s)
		return
	}
	if err := web.wa.StartPairing(context.Background()); err != nil {
		log.Printf("iniciar pareamento: %v", err)
	}
	render(w, pairTmpl, nil)
}

func (web *Web) pairPNG(w http.ResponseWriter, r *http.Request) {
	if err := web.wa.StartPairing(context.Background()); err != nil {
		log.Printf("iniciar pareamento: %v", err)
	}
	// The code arrives asynchronously from whatsmeow; wait briefly for it.
	code := web.wa.QR()
	for i := 0; i < 30 && code == ""; i++ {
		time.Sleep(100 * time.Millisecond)
		code = web.wa.QR()
	}
	if code == "" {
		http.Error(w, "nenhum QR pendente", http.StatusNotFound)
		return
	}
	png, err := qrcode.Encode(code, qrcode.Medium, 512)
	if err != nil {
		fail(w, "gerar QR", err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

func (web *Web) repair(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := web.wa.Unpair(ctx); err != nil {
		fail(w, "desvincular", err)
		return
	}
	http.Redirect(w, r, "/pair", http.StatusSeeOther)
}

// --- messages ----------------------------------------------------------------

const pageSize = 60

type chatRow struct {
	JID, Name, Preview, When, Initial string
	Color                             int
	Active, Favorite, Blocked         bool
	At                                int64  // set on search hits: opens the chat at that point
	MsgID                             string // likewise
}

type bubble struct {
	Text           template.HTML
	Who, Time, Day string
	Media, ID      string // Media is the kind of file, "" if none
	By             string // who transcribed the audio
	Seconds        uint32 // audio only, as is Bars
	Length, Bars   string // "1:05"; "3,40,12"
	Mine, Hit      bool
	Quote          string // text of the message this one answers
	QuoteWho       string
	Deleted        bool
}

func (web *Web) messages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.FormValue("q"))
	cur := r.FormValue("chat")
	at, _ := strconv.ParseInt(r.FormValue("at"), 10, 64) // 0 = latest
	hit := r.FormValue("m")
	fav := r.FormValue("fav") != "" // only favorites

	total, err := web.db.CountMessages()
	if err != nil {
		fail(w, "ler as mensagens", err)
		return
	}
	row := func(jid, name, preview string, ts int64) chatRow {
		c := chatRow{JID: jid, Name: name, Preview: plainLinks(preview), When: shortTime(ts), Initial: "?"}
		for _, x := range strings.TrimLeft(name, "+") {
			c.Initial = strings.ToUpper(string(x))
			break
		}
		for _, x := range jid {
			c.Color = (c.Color + int(x)) % 4
		}
		return c
	}
	chats, err := web.wa.FindChats(ctx, q, fav, false, 500)
	if err != nil {
		fail(w, "listar conversas", err)
		return
	}
	blocked, err := web.wa.BlockedAddresses(ctx)
	if err != nil {
		fail(w, "ler as conversas bloqueadas", err)
		return
	}
	var rows, hits []chatRow
	for _, h := range chats {
		c := row(h.ChatJID, h.Name, h.LastText, h.LastTS)
		c.Active, c.Favorite = h.ChatJID == cur && hit == "", h.Favorite
		c.Blocked = slices.Contains(blocked, h.ChatJID)
		rows = append(rows, c)
	}
	if q != "" && !fav {
		msgs, err := web.db.SearchMessages(q, store.Filter{}, 100)
		if err != nil {
			fail(w, "buscar", err)
			return
		}
		for _, h := range msgs {
			c := row(h.ChatJID, web.wa.ChatName(ctx, h.ChatJID), h.Text, h.Timestamp)
			c.At, c.MsgID = h.Timestamp, h.MsgID
			c.Active = h.ChatJID == cur && h.MsgID == hit
			hits = append(hits, c)
		}
	}

	data := map[string]any{"Q": q, "Rows": rows, "Hits": hits, "Fav": fav, "Total": thousands(total), "Cur": cur, "Blocked": slices.Contains(blocked, cur)}
	if cur != "" {
		msgs, older, newer, err := web.db.MessagesAround(cur, at, pageSize)
		if err != nil {
			fail(w, "ler a conversa", err)
			return
		}
		data["Name"] = web.wa.ChatName(ctx, cur)
		data["Msgs"] = web.bubbles(ctx, msgs, strings.HasSuffix(cur, "@g.us"), hit)
		if older {
			data["Older"] = msgs[0].Timestamp
		}
		if newer {
			data["Newer"] = msgs[len(msgs)-1].Timestamp
		}
	}
	render(w, messagesTmpl, data)
}

func (web *Web) bubbles(ctx context.Context, msgs []store.Message, group bool, hit string) []bubble {
	out := make([]bubble, 0, len(msgs))
	day := ""
	for _, m := range msgs {
		t := time.Unix(m.Timestamp, 0).In(saoPaulo)
		text := m.Text
		b := bubble{Mine: m.FromMe, Time: t.Format("15:04"), Hit: hit != "" && m.MsgID == hit, Media: m.Media, ID: m.MsgID,
			By: map[string]string{"whisper": "Whisper", "google": "Google"}[m.TranscriptBy]}
		if m.Media == "foto" || m.Media == "figurinha" || m.Media == "áudio" { // shown in place of the label
			text = strings.TrimSpace(strings.TrimPrefix(m.Text, "["+m.Media+"]"))
		}
		if m.Media == "áudio" {
			secs, bars, err := web.wa.AudioInfo(m.ChatJID, m.MsgID)
			if err != nil {
				log.Printf("ler a duração do áudio: %v", err) // it still plays
			}
			b.Seconds, b.Length = secs, fmt.Sprintf("%d:%02d", secs/60, secs%60)
			b.Bars = strings.Trim(strings.ReplaceAll(fmt.Sprint(bars), " ", ","), "[]")
		}
		b.Text, b.Deleted = linkify(text), m.Deleted
		if m.ReplyTo != "" {
			b.Quote = cmp.Or(m.ReplyText, "mensagem")
			if m.ReplyFrom != "" {
				b.QuoteWho = web.wa.ChatName(ctx, m.ReplyFrom)
			}
		}
		if d := t.Format("02/01/2006"); d != day {
			day, b.Day = d, d
		}
		if group && !m.FromMe {
			if b.Who = m.PushName; b.Who == "" {
				b.Who = web.wa.ChatName(ctx, m.SenderJID)
			}
		}
		out = append(out, b)
	}
	return out
}

// blockChat hides a chat from the AI or shows it again.
func (web *Web) blockChat(w http.ResponseWriter, r *http.Request) {
	chat := r.PostFormValue("chat")
	if chat == "" {
		http.Error(w, "conversa não informada", http.StatusBadRequest)
		return
	}
	if err := web.wa.SetBlocked(r.Context(), chat, r.PostFormValue("block") == "1"); err != nil {
		fail(w, "alterar o bloqueio", err)
		return
	}
	next := "/messages?chat=" + url.QueryEscape(chat)
	if r.PostFormValue("back") == "connector" {
		next = "/connector"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// --- scheduled ---------------------------------------------------------------

type scheduledRow struct {
	ID                             int64
	Name, Text, When, State, Error string
	Pending, Failed                bool
}

func (web *Web) scheduled(w http.ResponseWriter, r *http.Request) {
	list, err := web.db.ListScheduled(time.Now().AddDate(0, 0, -30).Unix())
	if err != nil {
		fail(w, "listar as mensagens agendadas", err)
		return
	}
	var pending, done []scheduledRow
	for _, m := range list {
		row := scheduledRow{
			ID: m.ID, Name: web.wa.ChatName(r.Context(), m.ChatJID), Text: m.Text, Error: m.Error,
			When: time.Unix(m.SendAt, 0).In(saoPaulo).Format("02/01/2006 15:04"), Failed: m.State == store.Failed,
			State: map[string]string{store.Sent: "Enviada", store.Failed: "Não enviada", store.Canceled: "Cancelada"}[m.State],
		}
		if m.State == store.Pending {
			pending = append(pending, row)
		} else {
			done = append(done, row)
		}
	}
	render(w, scheduledTmpl, map[string]any{"Pending": pending, "Done": done})
}

func (web *Web) cancelScheduled(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "mensagem inválida", http.StatusBadRequest)
		return
	}
	if _, err := web.db.CancelScheduled(id); err != nil { // when too late, the list shows it
		fail(w, "cancelar a mensagem", err)
		return
	}
	http.Redirect(w, r, "/scheduled", http.StatusSeeOther)
}

// --- formatting --------------------------------------------------------------

var saoPaulo = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return time.UTC
	}
	return loc
}()

func shortTime(ts int64) string {
	if ts == 0 {
		return ""
	}
	t, now := time.Unix(ts, 0).In(saoPaulo), time.Now().In(saoPaulo)
	if t.Format("20060102") == now.Format("20060102") {
		return t.Format("15:04")
	}
	return t.Format("02/01/06")
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "agora há pouco"
	case d < time.Hour:
		return fmt.Sprintf("há %d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("há %d h", int(d.Hours()))
	}
	return fmt.Sprintf("há %d dias", int(d.Hours()/24))
}

// thousands formats n the Brazilian way: 48213 -> 48.213.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

// maskPhone keeps only the country, area code and last two digits.
func maskPhone(p string) string {
	if len(p) < 8 {
		return "—"
	}
	if strings.HasPrefix(p, "55") && len(p) >= 12 {
		return "+55 " + p[2:4] + " " + strings.Repeat("•", len(p)-8) + " ••" + p[len(p)-2:]
	}
	return "+" + p[:2] + " " + strings.Repeat("•", len(p)-4) + p[len(p)-2:]
}

func icon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write([]byte(ui.AppIcon))
}
