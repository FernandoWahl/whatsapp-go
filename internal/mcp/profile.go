package mcp

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/FernandoWahl/whatsapp-go/internal/wa"
)

// profileResult returns the details as JSON text, followed by the photo.
func profileResult(p *wa.Profile, limit int) (*mcp.CallToolResult, error) {
	out := map[string]any{"chat_jid": p.JID, "name": p.Name, "group": p.Group}
	set := func(key, v string) {
		if v != "" {
			out[key] = v
		}
	}
	set("photo", p.PhotoNote)
	if p.Group {
		set("description", p.About)
		set("owner", p.Owner)
		if !p.Created.IsZero() {
			out["created_at"] = tsStr(p.Created.Unix())
		}
		members := []map[string]any{}
		for _, m := range p.Members[:min(len(p.Members), limit)] {
			members = append(members, map[string]any{"jid": m.JID, "name": m.Name, "phone": m.Phone, "admin": m.Admin})
		}
		out["participant_count"], out["participants"] = len(p.Members), members
	} else {
		set("about", p.About)
		set("phone", p.Phone)
	}
	if b := p.Business; b != nil {
		names := []string{}
		for _, c := range b.Categories {
			names = append(names, c.Name)
		}
		out["business"] = map[string]any{"address": b.Address, "email": b.Email, "categories": names}
	}
	text, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	res := mcp.NewToolResultText(string(text))
	if mt := http.DetectContentType(p.Photo); strings.HasPrefix(mt, "image/") {
		data, mt := shrink(p.Photo, mt)
		res.Content = append(res.Content, mcp.NewImageContent(base64.StdEncoding.EncodeToString(data), mt))
	}
	return res, nil
}
