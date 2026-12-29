package web

import "testing"

func TestLinks(t *testing.T) {
	for in, want := range map[string]string{
		"https://wa.me/5511900001111?text=Ol%C3%A1!%20Quero%20uma%20Torta%20para%20a%20virada.": "WhatsApp +5511900001111: “Olá! Quero uma Torta para a virada”.",
		"veja (https://www.a.com/x%20y/?t=1), ok":                                               "veja (a.com/x y), ok",
		"https://wa.me/falso?text=oi":                                                           "wa.me/falso",
		"sem link":                                                                              "sem link",
		"https://a.com/%E2%80%AEtxt":                                                            "a.com/txt",
	} {
		if got := plainLinks(in); got != want {
			t.Errorf("%q: %q, esperava %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`<b> https://a.com/?a=1&b="onclick=x`: `&lt;b&gt; <a class="link" href="https://a.com/?a=1&amp;b=" title="https://a.com/?a=1&amp;b=" target="_blank" rel="noopener noreferrer">a.com</a>&#34;onclick=x`,
		"javascript:alert(1)":                 "javascript:alert(1)",
	} {
		if got := string(linkify(in)); got != want {
			t.Errorf("%q:\n%s\nesperava\n%s", in, got, want)
		}
	}
}
