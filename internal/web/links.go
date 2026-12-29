package web

import (
	"html/template"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var linkRE = regexp.MustCompile(`https?://[^\s<>"]+`)

const maxLinkLabel = 70

// splitLink separates a link from the punctuation that ends the sentence.
func splitLink(s string) (link, rest string) {
	link = strings.TrimRight(s, ".,;:!?*_~'")
	if !strings.Contains(link, "(") {
		link = strings.TrimRight(link, ")")
	}
	return link, s[len(link):]
}

// linkLabel is a readable form of a link. The site always comes first, so a
// link cannot pass for another one.
func linkLabel(link string) string {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" {
		return link
	}
	host, q := strings.TrimPrefix(u.Hostname(), "www."), u.Query()
	phone := ""
	switch host {
	case "wa.me":
		phone = strings.Trim(u.Path, "/")
	case "api.whatsapp.com":
		phone = q.Get("phone")
	}
	if phone = strings.TrimPrefix(phone, "+"); phone != "" && strings.Trim(phone, "0123456789") == "" {
		label := "WhatsApp +" + phone
		if t := printable(q.Get("text")); t != "" {
			label += ": “" + t + "”"
		}
		return label
	}
	label := []rune(host + strings.TrimSuffix(printable(u.Path), "/"))
	if len(label) > maxLinkLabel {
		return string(label[:maxLinkLabel]) + "…"
	}
	return string(label)
}

// printable drops invisible characters, such as the ones that reverse text.
func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
}

// linkify escapes a message and makes its links clickable.
func linkify(text string) template.HTML {
	var b strings.Builder
	last := 0
	for _, m := range linkRE.FindAllStringIndex(text, -1) {
		link, rest := splitLink(text[m[0]:m[1]])
		b.WriteString(template.HTMLEscapeString(text[last:m[0]]))
		href := template.HTMLEscapeString(link)
		b.WriteString(`<a class="link" href="` + href + `" title="` + href + `" target="_blank" rel="noopener noreferrer">` + template.HTMLEscapeString(linkLabel(link)) + `</a>`)
		b.WriteString(template.HTMLEscapeString(rest))
		last = m[1]
	}
	b.WriteString(template.HTMLEscapeString(text[last:]))
	return template.HTML(b.String())
}

// plainLinks makes the links in a one-line preview readable.
func plainLinks(text string) string {
	return linkRE.ReplaceAllStringFunc(text, func(s string) string {
		link, rest := splitLink(s)
		return linkLabel(link) + rest
	})
}
