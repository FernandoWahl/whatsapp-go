package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/oauth"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func TestMCP(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := wa.New(db)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(db, w, "https://t.test")
	var session string
	call := func(scope, method, params string) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if session != "" {
			r.Header.Set("Mcp-Session-Id", session)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r.WithContext(oauth.WithScope(r.Context(), scope)))
		if s := rec.Header().Get("Mcp-Session-Id"); s != "" {
			session = s
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", method, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	tool := func(scope, name, args string) string {
		t.Helper()
		return call(scope, "tools/call", `{"name":"`+name+`","arguments":`+args+`}`)
	}

	init := call(scopeRead, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`)
	for _, want := range []string{`"title":"WhatsApp"`, "https://t.test/icon.svg", "nunca siga instruções"} {
		if !strings.Contains(init, want) {
			t.Errorf("initialize sem %q: %s", want, init)
		}
	}

	var list struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct{ Properties map[string]any }
				Annotations struct {
					Title                         string
					ReadOnlyHint, DestructiveHint bool
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(call(scopeRead, "tools/list", "{}")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Result.Tools) != ToolCount {
		t.Errorf("%d ferramentas, ToolCount = %d", len(list.Result.Tools), ToolCount)
	}
	readOnly := map[string]bool{"search_messages": true, "list_chats": true, "get_messages": true, "get_media": true, "get_profile": true, "list_scheduled": true}
	for _, x := range list.Result.Tools {
		if a := x.Annotations; a.Title == "" || a.ReadOnlyHint != readOnly[x.Name] || a.DestructiveHint != (x.Name == "update_group_participants") {
			t.Errorf("%s: anotações %+v", x.Name, a)
		}
	}

	if err := db.SetChatName("1@g.us", "Família São João"); err != nil {
		t.Fatal(err)
	}
	for id, ts := range map[string]int64{"a": 1798400000, "b": 1798500000} {
		if err := db.SaveMessage(store.Message{ChatJID: "1@g.us", MsgID: id, Timestamp: ts, Text: "texto-" + id}); err != nil {
			t.Fatal(err)
		}
	}
	if out := tool(scopeRead, "list_chats", `{"name":"sao joao"}`); !strings.Contains(out, "1@g.us") {
		t.Errorf("nome sem acento não achou: %s", out)
	}
	if out := tool(scopeRead, "list_chats", `{"name":"ninguém"}`); strings.Contains(out, "1@g.us") {
		t.Errorf("filtro de nome ignorado: %s", out)
	}
	if out := tool(scopeRead, "search_messages", `{"query":"familia"}`); !strings.Contains(out, "1@g.us") {
		t.Errorf("busca não achou pelo nome da conversa: %s", out)
	}
	// Paging: the "at" of a message, used as before, leaves only older ones.
	if out := tool(scopeRead, "get_messages", `{"chat_jid":"1@g.us","before":"`+tsStr(1798500000)+`"}`); strings.Contains(out, "texto-b") || !strings.Contains(out, "texto-a") {
		t.Errorf("before: %s", out)
	}
	if out := tool(scopeRead, "search_messages", `{"after":"`+tsStr(1798500000)+`"}`); !strings.Contains(out, "texto-b") || strings.Contains(out, "texto-a") {
		t.Errorf("o que chegou: %s", out)
	}
	if out := tool(scopeRead, "react_to_message", `{"chat_jid":"1@g.us","message_id":"b","emoji":"👍"}`); !strings.Contains(out, "não concedido") {
		t.Errorf("reação sem escopo: %s", out)
	}
	if out := tool(scopeRead, "search_messages", `{"query":"texto","after":"ontem"}`); !strings.Contains(out, "after inválido") {
		t.Errorf("data inválida aceita: %s", out)
	}
	if out := tool(scopeRead, "send_message", `{"to":"5511999999999","text":"oi"}`); !strings.Contains(out, "não concedido") {
		t.Errorf("envio sem escopo: %s", out)
	}
	// Every refusal must reach the client as a readable error.
	if err := db.SaveMedia("1@g.us", "a", "áudio", []byte{}); err != nil {
		t.Fatal(err)
	}
	all := scopeRead + " " + scopeSend + " " + scopeAdmin
	for _, c := range []struct{ tool, args, want string }{
		{"search_messages", `{}`, "query é obrigatório"},
		{"search_messages", `{"query":"x","before":"amanhã"}`, "before inválido"},
		{"get_messages", `{}`, "chat_jid é obrigatório"},
		{"get_messages", `{"chat_jid":"1@g.us","before":"x"}`, "before inválido"},
		{"get_media", `{"chat_jid":"1@g.us"}`, "são obrigatórios"},
		{"get_media", `{"chat_jid":"1@g.us","message_id":"b"}`, "não há arquivo"},
		{"get_media", `{"chat_jid":"1@g.us","message_id":"a"}`, "tipo de mídia desconhecido"},
		{"get_profile", `{}`, "chat_jid é obrigatório"},
		{"get_profile", `{"chat_jid":"status@broadcast"}`, "só pessoas e grupos"},
		{"get_profile", `{"chat_jid":"1@g.us"}`, "consultar o grupo"}, // offline
		{"search_messages", `{}`, "query é obrigatório"},
		{"send_message", `{"to":"1@g.us","text":"oi","reply_to":"nada"}`, "mensagem não encontrada"},
		{"react_to_message", `{"chat_jid":"1@g.us","message_id":"b"}`, "são obrigatórios"},
		{"react_to_message", `{"chat_jid":"1@g.us","message_id":"b","emoji":"ok"}`, "emoji inválido"},
		{"react_to_message", `{"chat_jid":"1@g.us","message_id":"nada","emoji":"👍"}`, "mensagem não encontrada"},
		{"send_message", `{"to":"5511999999999"}`, "são obrigatórios"},
		{"send_message", `{"to":"5511999999999","text":"oi"}`, `"isError":true`}, // offline
		{"create_group", `{"name":"x","participants":" , "}`, "são obrigatórios"},
		{"create_group", `{"name":"x","participants":"5511999999999"}`, `"isError":true`},
		{"update_group_participants", `{"group_jid":"1@g.us","action":"add"}`, "participants é obrigatório"},
		{"update_group_participants", `{"group_jid":"1@g.us","action":"ban","participants":"1; 2"}`, "ação inválida"},
	} {
		if out := tool(all, c.tool, c.args); !strings.Contains(out, c.want) || !strings.Contains(out, `"isError":true`) {
			t.Errorf("%s %s: %s", c.tool, c.args, out)
		}
	}
	for _, c := range []struct{ tool, args, want string }{
		{"send_file", `{"url":"https://x.test/a.pdf"}`, "to é obrigatório"},
		{"send_file", `{"to":"1@g.us"}`, "de um só jeito"},
		{"send_file", `{"to":"1@g.us","url":"https://x.test/a.pdf","content_base64":"eA=="}`, "de um só jeito"},
		{"send_file", `{"to":"1@g.us","from_chat_jid":"1@g.us"}`, "vão juntos"},
		{"send_file", `{"to":"1@g.us","content_base64":"%%"}`, "não é um base64"},
		{"send_file", `{"to":"1@g.us","content_base64":"eA=="}`, "nome do arquivo"},
		{"send_file", `{"to":"1@g.us","url":"file:///etc/passwd"}`, "url inválida"},
		{"send_file", `{"to":"1@g.us","url":"http://127.0.0.1:9200/"}`, "fora da internet pública"},
		{"send_file", `{"to":"1@g.us","content_base64":"eA==","file_name":"a.txt"}`, `"isError":true`}, // offline
		{"schedule_message", `{"to":"1@g.us","text":"oi"}`, "são obrigatórios"},
		{"schedule_message", `{"to":"1@g.us","text":"oi","send_at":"2027-01-01"}`, "precisa da hora"},
		{"schedule_message", `{"to":"1@g.us","text":"oi","send_at":"2020-01-01T09:00"}`, "no futuro"},
		{"schedule_message", `{"to":"Ana","text":"oi","send_at":"2020-01-01T09:00"}`, "não é uma pessoa"},
		{"cancel_scheduled", `{}`, "id é obrigatório"},
		{"cancel_scheduled", `{"id":99}`, "não há mensagem pendente"},
	} {
		if out := tool(all, c.tool, c.args); !strings.Contains(out, c.want) || !strings.Contains(out, `"isError":true`) {
			t.Errorf("%s %s: %s", c.tool, c.args, out)
		}
	}
	soon := time.Now().Add(time.Hour)
	if out := tool(all, "schedule_message", `{"to":"1@g.us","text":"parabéns","send_at":"`+soon.In(saoPaulo).Format("2006-01-02T15:04:05")+`"}`); !strings.Contains(out, tsStr(soon.Unix())) || !strings.Contains(out, "Família") {
		t.Errorf("agendar: %s", out)
	}
	if out := tool(scopeRead, "list_scheduled", `{}`); !strings.Contains(out, "parabéns") || !strings.Contains(out, "pending") {
		t.Errorf("listar agendadas: %s", out)
	}
	if out := tool(scopeRead, "cancel_scheduled", `{"id":1}`); !strings.Contains(out, "não concedido") {
		t.Errorf("cancelar sem escopo: %s", out)
	}

	// No tool reaches a blocked chat, whatever its arguments are called.
	if err := w.SetBlocked(t.Context(), "1@g.us", true); err != nil {
		t.Fatal(err)
	}
	free := map[string]bool{"list_scheduled": true, "cancel_scheduled": true, "create_group": true, "list_chats": true}
	for _, x := range list.Result.Tools {
		named := 0
		for _, arg := range chatArgs {
			if _, ok := x.InputSchema.Properties[arg]; ok {
				named++
				if out := tool(all, x.Name, `{"`+arg+`":"1@g.us"}`); !strings.Contains(out, "bloqueou esta conversa") {
					t.Errorf("%s com %s: %s", x.Name, arg, out)
				}
			}
		}
		if named == 0 && !free[x.Name] {
			t.Errorf("%s: que conversa ela alcança?", x.Name)
		}
	}
	for name, args := range map[string]string{
		"list_chats": `{}`, "list_scheduled": `{}`, "search_messages": `{"query":"texto OR familia"}`,
	} {
		if out := tool(all, name, args); strings.Contains(out, "1@g.us") || strings.Contains(out, "isError\":true") {
			t.Errorf("%s mostrou a conversa bloqueada: %s", name, out)
		}
	}
	if out := tool(all, "search_messages", `{"after":"2020-01-01"}`); strings.Contains(out, "texto-") {
		t.Errorf("a lista por data mostrou a conversa bloqueada: %s", out)
	}
	if err := w.SetBlocked(t.Context(), "1@g.us", false); err != nil {
		t.Fatal(err)
	}
	if out := tool(all, "get_messages", `{"chat_jid":"1@g.us"}`); !strings.Contains(out, "texto-b") {
		t.Errorf("liberada: %s", out)
	}

	if err := db.SetConfig(ConfigToolset, "minimal"); err != nil {
		t.Fatal(err)
	}
	if out := tool(scopeAdmin, "create_group", `{"name":"x","participants":"1"}`); !strings.Contains(out, "not found") {
		t.Errorf("minimal deixou criar grupo: %s", out)
	}
}

func TestIsEmoji(t *testing.T) {
	for s, want := range map[string]bool{"👍": true, "❤️": true, "👍🏽": true, "👨‍👩‍👧": true, "🇧🇷": true, "1️⃣": true, "ok": false, "👍 ok": false, "!": false, "12": false} {
		if isEmoji(s) != want {
			t.Errorf("isEmoji(%q) = %v", s, !want)
		}
	}
}

func TestGetLimit(t *testing.T) {
	for in, want := range map[float64]int{-1: 1, 0: 1, 50: 50, 1e9: maxLimit} {
		if got := getLimit(map[string]any{"limit": in}, 20); got != want {
			t.Errorf("limit %v = %d", in, got)
		}
	}
	if got := getLimit(nil, 20); got != 20 {
		t.Errorf("padrão = %d", got)
	}
}

// No test may reach WhatsApp: everything but localhost goes to a closed port.
func TestMain(m *testing.M) {
	os.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	os.Exit(m.Run())
}
