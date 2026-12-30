package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

func TestScheduledPage(t *testing.T) {
	p := newPanel(t)
	if _, err := p.wa.Schedule("1@g.us", "<b>parabéns</b>", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if body := p.do("GET", "/scheduled", nil).Body.String(); !strings.Contains(body, "&lt;b&gt;parabéns") || !strings.Contains(body, "/scheduled/cancel") {
		t.Errorf("pendente fora da página: %s", body)
	}
	for id, want := range map[string]int{"1": http.StatusSeeOther, "x": http.StatusBadRequest} {
		if rec := p.do("POST", "/scheduled/cancel", url.Values{"id": {id}}); rec.Code != want {
			t.Errorf("cancelar %s: %d", id, rec.Code)
		}
	}
	if body := p.do("GET", "/scheduled", nil).Body.String(); !strings.Contains(body, "Cancelada") || strings.Contains(body, "/scheduled/cancel") {
		t.Error("cancelamento não aparece")
	}
}

func TestBlockChat(t *testing.T) {
	p := newPanel(t)
	if err := p.db.SaveMessage(store.Message{ChatJID: "1@g.us", MsgID: "a", Timestamp: 1, Text: "segredo"}); err != nil {
		t.Fatal(err)
	}
	set := func(block, back string) string {
		return p.do("POST", "/messages/block", url.Values{"chat": {"1@g.us"}, "block": {block}, "back": {back}}).Header().Get("Location")
	}
	if to := set("1", ""); to != "/messages?chat=1%40g.us" {
		t.Errorf("volta para %q", to)
	}
	// The owner still reads it.
	if body := p.do("GET", "/messages?chat=1@g.us", nil).Body.String(); !strings.Contains(body, "segredo") || !strings.Contains(body, "Liberar para a IA") || !strings.Contains(body, `class="lock"`) {
		t.Error("conversa bloqueada no painel")
	}
	if body := p.do("GET", "/connector", nil).Body.String(); !strings.Contains(body, `value="1@g.us"`) {
		t.Error("fora da lista de bloqueadas")
	}
	if to := set("0", "connector"); to != "/connector" {
		t.Errorf("volta para %q", to)
	}
	if b, err := p.wa.Blocked(context.Background()); err != nil || len(b) != 0 {
		t.Errorf("continua bloqueada: %v %v", b, err)
	}
	if rec := p.do("POST", "/messages/block", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("sem conversa: %d", rec.Code)
	}
}
