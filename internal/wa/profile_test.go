package wa

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

func TestProfile(t *testing.T) {
	w, f := newFake(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			rw.Write([]byte("jpeg"))
		case "/big":
			rw.Write(make([]byte, maxPhotoBytes+1))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()

	jid, _ := types.ParseJID(person)
	f.users = map[types.JID]types.UserInfo{jid: {Status: "Ocupado", VerifiedName: &types.VerifiedName{}}}
	f.photo = srv.URL + "/ok"
	p, err := w.Profile(ctx, "+5511988887777")
	if err != nil || p.Group || p.About != "Ocupado" || p.Phone != "+5511988887777" || p.Business.Email != "loja@exemplo.com" || string(p.Photo) != "jpeg" {
		t.Fatalf("pessoa: %+v %v", p, err)
	}

	f.groups = []*types.GroupInfo{{JID: types.NewJID("1", types.GroupServer), GroupName: types.GroupName{Name: "Futebol"},
		GroupTopic: types.GroupTopic{Topic: "Terça"}, OwnerPN: jid, Participants: []types.GroupParticipant{
			{JID: types.NewJID("7", types.HiddenUserServer)}, {JID: jid, IsAdmin: true},
		}}}
	for path, note := range map[string]string{"/ok": "", "/big": "não foi", "/nada": "não foi"} {
		f.photo = srv.URL + path
		p, err = w.Profile(ctx, "1@g.us")
		if err != nil || !strings.HasPrefix(p.PhotoNote, note) || (note == "") != (p.PhotoNote == "") || (note == "") != (len(p.Photo) > 0) {
			t.Fatalf("%s: aviso %q, %d bytes, %v", path, p.PhotoNote, len(p.Photo), err)
		}
	}
	if !p.Group || p.Name != "Futebol" || p.About != "Terça" || p.Owner != "+5511988887777" || len(p.Members) != 2 ||
		!p.Members[0].Admin || p.Members[0].Phone != "+5511988887777" || p.Members[1].Phone != "" {
		t.Fatalf("grupo: %+v", p)
	}

	for err, note := range map[error]string{whatsmeow.ErrProfilePictureNotSet: "sem foto", whatsmeow.ErrProfilePictureUnauthorized: "foto oculta para você"} {
		f.photoErr = err
		if p, err := w.Profile(ctx, person); err != nil || p.PhotoNote != note {
			t.Errorf("esperava %q: %+v %v", note, p, err)
		}
	}
	f.err = errors.New("offline")
	for _, who := range []string{"", person, "1@g.us", "status@broadcast"} {
		if _, err := w.Profile(ctx, who); err == nil {
			t.Errorf("%q deveria falhar", who)
		}
	}
}
