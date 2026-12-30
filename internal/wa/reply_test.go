package wa

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	group = "1@g.us"
	other = "5511977776666@s.whatsapp.net"
)

// say delivers a group message; mod may change how it is described.
func say(w *WA, from, id string, m *waE2E.Message, mod func(*types.MessageInfo)) {
	chat, _ := types.ParseJID(group)
	sender, _ := types.ParseJID(from)
	info := types.MessageInfo{ID: id, Timestamp: time.Unix(100, 0), MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: true}}
	if mod != nil {
		mod(&info)
	}
	w.handleEvent((&events.Message{RawMessage: m, Info: info}).UnwrapRaw())
}

func text(s string) *waE2E.Message { return &waE2E.Message{Conversation: proto.String(s)} }

func TestReceivedReplyKeepsTheQuote(t *testing.T) {
	w, _ := newFake(t)
	say(w, person, "b", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("sim, pode"), ContextInfo: &waE2E.ContextInfo{
		StanzaID: proto.String("a"), Participant: proto.String(other), QuotedMessage: text("posso levar o carro?"),
	}}}, nil)
	m, err := w.db.GetMessage(group, "b")
	if err != nil || m.Text != "sim, pode" || m.ReplyTo != "a" || m.ReplyFrom != other || m.ReplyText != "posso levar o carro?" {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestDeleteMarksOnlyWhenAllowed(t *testing.T) {
	w, _ := newFake(t)
	del := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: &waCommon.MessageKey{ID: proto.String("a")}}}
	admin := func(i *types.MessageInfo) { i.Edit = types.EditAttributeAdminRevoke }
	for _, c := range []struct {
		name, from string
		msg        *waE2E.Message
		mod        func(*types.MessageInfo)
		want       bool
	}{
		{"autor", person, del, nil, true},
		{"outro participante", other, del, nil, false},
		{"administrador", other, del, admin, true},
		{"aviso sem tipo", person, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Key: del.ProtocolMessage.Key}}, nil, false},
	} {
		if _, err := w.db.Exec(`DELETE FROM messages`); err != nil {
			t.Fatal(err)
		}
		say(w, person, "a", text("oi"), nil)
		say(w, c.from, "d", c.msg, c.mod)
		if m, err := w.db.GetMessage(group, "a"); err != nil || m.Deleted != c.want || m.Text != "oi" {
			t.Errorf("%s: %+v %v", c.name, m, err)
		}
	}
}

func TestQuoteAndReact(t *testing.T) {
	w, f := newFake(t)
	ctx := context.Background()
	say(w, person, "a", text("vamos?"), nil)
	say(w, person, "som", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{DirectPath: proto.String("/p")}}, nil)
	if err := w.db.SetTranscript(group, "som", "segredo da transcrição", "whisper"); err != nil {
		t.Fatal(err)
	}

	if _, err := w.SendText(ctx, group, "sim", "a"); err != nil {
		t.Fatal(err)
	}
	c := f.last.GetExtendedTextMessage().GetContextInfo()
	if f.last.GetExtendedTextMessage().GetText() != "sim" || c.GetStanzaID() != "a" || c.GetParticipant() != person || c.GetQuotedMessage().GetConversation() != "vamos?" {
		t.Errorf("citação: %v", f.last)
	}
	if m, err := w.db.GetMessage(group, "S1"); err != nil || m.Text != "sim" || m.ReplyTo != "a" || m.ReplyText != "vamos?" {
		t.Errorf("a enviada perdeu a citação: %+v %v", m, err)
	}
	if _, err := w.SendText(ctx, group, "ouvi", "som"); err != nil {
		t.Fatal(err)
	}
	if q := f.last.GetExtendedTextMessage().GetContextInfo().GetQuotedMessage(); q.GetAudioMessage() == nil || q.GetConversation() != "" {
		t.Errorf("citar áudio não pode enviar a transcrição: %v", q)
	}

	if err := w.React(ctx, group, "a", "👍"); err != nil {
		t.Fatal(err)
	}
	if r := f.last.GetReactionMessage(); r.GetText() != "👍" || r.GetKey().GetID() != "a" || r.GetKey().GetParticipant() != person || r.GetKey().GetFromMe() {
		t.Errorf("reação: %v", r)
	}

	if err := w.db.MarkDeleted(group, "a"); err != nil {
		t.Fatal(err)
	}
	calls := len(f.sent)
	for _, id := range []string{"a", "desconhecida"} {
		if _, err := w.SendText(ctx, group, "x", id); err == nil {
			t.Errorf("citou %s", id)
		}
		if w.React(ctx, group, id, "👍") == nil {
			t.Errorf("reagiu a %s", id)
		}
	}
	if len(f.sent) != calls {
		t.Error("pedido inválido chegou ao WhatsApp")
	}
}

func TestWaitingChats(t *testing.T) {
	w, _ := newFake(t)
	say(w, person, "a", text("oi"), nil)
	receive(w, person, "b", text("oi"))
	receive(w, other, "c", text("oi"))
	receive(w, "9@newsletter", "d", text("novidade"))
	if _, err := w.SendText(context.Background(), other, "respondi", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.Exec(`UPDATE messages SET ts = 1 WHERE msg_id = 'c'`); err != nil {
		t.Fatal(err)
	}
	got, err := w.FindChats(context.Background(), "", false, true, 10)
	if err != nil || len(got) != 2 || got[0].ChatJID != person || got[1].ChatJID != group {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestListHidesWhatIsNotAChat(t *testing.T) {
	w, f := newFake(t)
	jid := func(s string) types.JID { j, _ := types.ParseJID(s); return j }
	f.groups = []*types.GroupInfo{
		{JID: jid(group), GroupLinkedParent: types.GroupLinkedParent{LinkedParentJID: jid("2@g.us")}},
		{JID: jid("2@g.us"), GroupName: types.GroupName{Name: "Condomínio"}, GroupParent: types.GroupParent{IsParent: true}},
		{JID: jid("3@g.us"), GroupName: types.GroupName{Name: "Avisos"}, GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}},
	}
	for i, chat := range []string{person, group, "3@g.us", "9@newsletter", "status@broadcast"} {
		receive(w, chat, string(rune('a'+i)), text("oi"))
	}
	w.loadGroupNames()
	got, err := w.FindChats(context.Background(), "", false, false, 10)
	if err != nil || len(got) != 2 || got[0].ChatJID+got[1].ChatJID != person+group && got[0].ChatJID+got[1].ChatJID != group+person {
		t.Fatalf("%+v %v", got, err)
	}
}
