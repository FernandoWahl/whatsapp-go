package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

func TestProfileResult(t *testing.T) {
	show := func(p *wa.Profile) string {
		t.Helper()
		res, err := profileResult(p, 1)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(res.Content)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), `\"`, `"`)
	}
	for _, c := range []struct {
		p         *wa.Profile
		want, not []string
	}{
		{&wa.Profile{Name: "Ana", About: "Oi", Phone: "+55", Photo: []byte("\xff\xd8\xff\xe0"), Business: &types.BusinessProfile{Email: "a@b.c"}},
			[]string{`"about":"Oi"`, `"phone":"+55"`, `"email":"a@b.c"`, `"image/jpeg"`}, []string{"participants"}},
		{&wa.Profile{Group: true, PhotoNote: "sem foto", Members: []wa.Member{{Name: "Ana", Admin: true}, {Name: "Bia"}}},
			[]string{`"participant_count":2`, `"Ana"`, `"photo":"sem foto"`}, []string{"Bia", "image/", "created_at"}},
	} {
		got := show(c.p)
		for _, s := range c.want {
			if !strings.Contains(got, s) {
				t.Errorf("faltou %s: %s", s, got)
			}
		}
		for _, s := range c.not {
			if strings.Contains(got, s) {
				t.Errorf("sobrou %s: %s", s, got)
			}
		}
	}
}
