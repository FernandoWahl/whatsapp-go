package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/mcp"
	"github.com/FernandoWahl/whatsapp-go/internal/oauth"
	"github.com/FernandoWahl/whatsapp-go/internal/owner"
	"github.com/FernandoWahl/whatsapp-go/internal/store"
	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func TestOwnerPages(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := wa.New(db)
	if err != nil {
		t.Fatal(err)
	}
	ow := owner.New(db)
	oa := oauth.NewServer(db, ow, "http://t.test")
	web, err := New(db, ow, w, oa, "http://t.test")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	web.Routes(mux)
	mux.Handle("/mcp", oa.RequireToken(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))

	do := func(method, path string, form url.Values, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: web.sign(time.Now().Add(time.Hour).Unix())})
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec
	}

	if err := db.SaveMessage(store.Message{ChatJID: "5511988887777@s.whatsapp.net", MsgID: "M1", Timestamp: 100, Text: "<script>oi</script> jantar"}); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"/", "/stats", "/connector", "/messages", "/pair"} {
		if rec := do("GET", p, nil, false); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
			t.Errorf("%s sem sessão: %d", p, rec.Code)
		}
	}
	if err := db.SetChatName("5511988887777@s.whatsapp.net", "Zé 5511988887777"); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{
		"/messages?q=ze": `class="sec">Conversas`,
		"/":              "Visão geral",
		"/stats":         `"Messages":"1"`,
		"/connector":     "Nenhum cliente autorizado",
		"/messages":      "5511988887777</span>",
		"/messages?chat=5511988887777%40s.whatsapp.net": `class="m"`,
		"/messages?q=jantar":                            "at=100",
		"/messages?q=nada%3F":                           "Nada encontrado",
	} {
		rec := do("GET", p, nil, true)
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d, sem %q", p, rec.Code, want)
		}
		if strings.Contains(body, "<script>oi") {
			t.Errorf("%s: mensagem não escapada", p)
		}
		if p != "/stats" && !strings.HasSuffix(body, "</html>") {
			t.Errorf("%s: página cortada", p)
		}
	}

	if do("GET", "/repair", nil, true).Code == http.StatusSeeOther {
		t.Error("GET não pode desvincular")
	}

	do("POST", "/settings/toolset", url.Values{"toolset": {"minimal"}}, true)
	if !mcp.Minimal(db) {
		t.Error("toolset não mudou")
	}

	mcpWith := func(tok string) int {
		r := httptest.NewRequest("POST", "/mcp", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		return rec.Code
	}
	if mcpWith("wamcp_") != 401 {
		t.Error("token vazio aceito")
	}
	do("POST", "/connector/token/rotate", nil, true)
	first, _ := oa.ConnectorToken()
	if mcpWith(first) != 200 {
		t.Error("token recusado")
	}
	if strings.Contains(do("GET", "/", nil, true).Body.String(), first) {
		t.Error("token exposto na página")
	}
	do("POST", "/connector/token/rotate", nil, true)
	if mcpWith(first) != 401 {
		t.Error("token antigo aceito depois de rotacionar")
	}
	second, _ := oa.ConnectorToken()
	do("POST", "/connector/token/disable", nil, true)
	if mcpWith(second) != 401 {
		t.Error("token aceito depois de desativar")
	}
}

func TestFormatting(t *testing.T) {
	for in, want := range map[string]string{"5551912345621": "+55 51 ••••• ••21", "": "—", "14155550123": "+14 •••••••23"} {
		if got := maskPhone(in); got != want {
			t.Errorf("maskPhone(%q) = %q", in, got)
		}
	}
	for in, want := range map[int]string{0: "0", 999: "999", 48213: "48.213", 1234567: "1.234.567"} {
		if got := thousands(in); got != want {
			t.Errorf("thousands(%d) = %q", in, got)
		}
	}
}
