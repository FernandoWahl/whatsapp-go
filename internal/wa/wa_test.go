package wa

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

// Unlinking deletes the whatsmeow device; pairing again needs a new one.
func TestUnpairThenPairUsesNewDevice(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	jid := types.NewJID("5511999999999", types.DefaultUserServer)
	w.client.Store.ID = &jid
	old := w.client

	if err := w.Unpair(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !old.Store.Deleted || w.Paired() {
		t.Fatal("aparelho antigo deveria estar apagado")
	}
	w.renewDevice()
	if w.client == old || w.client.Store.Deleted {
		t.Fatal("pareamento reutilizou o aparelho apagado")
	}
	if _, err := w.client.GetQRChannel(context.Background()); err != nil {
		t.Fatalf("QR indisponível: %v", err)
	}
}

func TestChatName(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	w.saveName("123@g.us", "Família")
	ctx := context.Background()
	for jid, want := range map[string]string{
		"123@g.us":                       "Família",
		"5511999999999@s.whatsapp.net":   "+5511999999999",
		"5511999999999:3@s.whatsapp.net": "+5511999999999",
		"status@broadcast":               "Status",
	} {
		if got := w.ChatName(ctx, jid); got != want {
			t.Errorf("%s: %q, esperava %q", jid, got, want)
		}
	}
}

func TestFindChats(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	w.saveName("1@g.us", "Família São João")
	w.save(store.Message{ChatJID: "1@g.us", MsgID: "a", Timestamp: 2, Text: "oi"})
	w.saveName("2@g.us", "Futebol") // no messages
	w.save(store.Message{ChatJID: "5511988887777@s.whatsapp.net", MsgID: "b", Timestamp: 1, Text: "oi"})
	for q, want := range map[string]int{"": 3, "futeb": 1, "sao joao": 1, "JOÃO família": 1, "joao maria": 0, "98888-7777": 1, "?": 0, "oi": 0} {
		if got, err := w.FindChats(context.Background(), q, false, false, 10); err != nil || len(got) != want {
			t.Errorf("%q: %d conversas, esperava %d (err=%v)", q, len(got), want, err)
		}
	}
}

func TestFavorites(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	w.save(store.Message{ChatJID: "1@g.us", MsgID: "a", Timestamp: 2, Text: "oi"})
	w.save(store.Message{ChatJID: "2@g.us", MsgID: "b", Timestamp: 1, Text: "oi"})
	w.handleEvent(&events.AppState{Index: []string{"favorites"}, SyncActionValue: &waSyncAction.SyncActionValue{
		FavoritesAction: &waSyncAction.FavoritesAction{Favorites: []*waSyncAction.FavoritesAction_Favorite{
			{ID: proto.String("2@g.us")}, {ID: proto.String("5511988887777@s.whatsapp.net")},
		}},
	}})
	ctx := context.Background()
	favs, err := w.FindChats(ctx, "", true, false, 10)
	if err != nil || len(favs) != 2 || favs[0].ChatJID != "2@g.us" || favs[1].Count != 0 {
		t.Fatalf("favoritos: %+v %v", favs, err)
	}
	if all, err := w.FindChats(ctx, "", false, false, 10); err != nil || len(all) != 3 || all[0].Favorite {
		t.Fatalf("todas: %+v %v", all, err)
	}
	if err := w.Unpair(ctx); err != nil {
		t.Fatal(err)
	}
	if favs, _ := w.FindChats(ctx, "", true, false, 10); len(favs) != 0 {
		t.Fatal("favoritos da conta anterior continuaram")
	}
}

func TestHistoryKeepsWrappedAndMedia(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	const chat = "1@g.us"
	msg := func(id string, m *waE2E.Message) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{RemoteJID: proto.String(chat), ID: proto.String(id), FromMe: proto.Bool(false)},
			Participant:      proto.String("5511988887777@s.whatsapp.net"),
			MessageTimestamp: proto.Uint64(100),
			Message:          m,
		}}
	}
	w.storeHistory(&waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{{
		ID: proto.String(chat), Name: proto.String("Futebol"),
		Messages: []*waHistorySync.HistorySyncMsg{
			msg("a", &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{Conversation: proto.String("temporária")}}}),
			msg("b", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("praia"), MediaKey: []byte("k"), DirectPath: proto.String("/p"), Mimetype: proto.String("image/jpeg"), JPEGThumbnail: []byte("miniatura")}}),
			msg("c", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{}}),
			msg("d", &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("x")}}),
		},
	}}})
	got, err := db.GetMessages(chat, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, m := range got {
		texts[m.MsgID] = m.Text
		if m.SenderJID != "5511988887777@s.whatsapp.net" {
			t.Errorf("remetente: %s", m.SenderJID)
		}
	}
	want := map[string]string{"a": "temporária", "b": "[foto] praia", "c": "[áudio]"}
	if !maps.Equal(texts, want) {
		t.Fatalf("gravou %v, esperava %v", texts, want)
	}
}

func TestSentMessageIsStored(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	w.saveSent(types.NewJID("1", types.GroupServer), whatsmeow.SendResponse{ID: "X", Timestamp: time.Unix(100, 0)}, &waE2E.Message{Conversation: proto.String("oi")})
	got, err := db.GetMessages("1@g.us", 0, 1)
	if err != nil || len(got) != 1 || !got[0].FromMe || got[0].Text != "oi" || got[0].Timestamp != 100 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestStoredChatKeepsOneConversation(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	own := types.NewJID("5511999999999", types.DefaultUserServer)
	w.client.Store.ID = &own
	pn, lid := types.NewJID("5511988887777", types.DefaultUserServer), types.NewJID("123", types.HiddenUserServer)
	w.client.Store.LIDs = w.container.LIDMap // set by whatsmeow on a really paired device
	if err := w.client.Store.LIDs.PutLIDMapping(context.Background(), lid, pn); err != nil {
		t.Fatal(err)
	}
	if got := w.storedChat(pn); got != pn {
		t.Fatalf("sem conversa salva: %s", got)
	}
	w.save(store.Message{ChatJID: lid.String(), MsgID: "a", Timestamp: 1, Text: "oi"})
	if got := w.storedChat(pn); got != lid {
		t.Fatalf("número deveria cair na conversa existente: %s", got)
	}
	if got := w.storedChat(lid); got != lid {
		t.Fatalf("lid: %s", got)
	}
}

func TestHistoryKeepsMediaKeys(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	const chat = "1@g.us"
	sync := func(path string) {
		w.storeHistory(&waHistorySync.HistorySync{Conversations: []*waHistorySync.Conversation{{ID: proto.String(chat), Messages: []*waHistorySync.HistorySyncMsg{{Message: &waWeb.WebMessageInfo{
			Key:         &waCommon.MessageKey{RemoteJID: proto.String(chat), ID: proto.String("b"), FromMe: proto.Bool(false)},
			Participant: proto.String("5511988887777@s.whatsapp.net"),
			Message: &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
				MediaKey: []byte("k"), DirectPath: proto.String(path), JPEGThumbnail: []byte("miniatura"),
			}}}},
		}}}}}})
	}
	// A marker saved before keys were kept gains its key when paired again.
	w.save(store.Message{ChatJID: chat, MsgID: "b", SenderJID: "5511988887777@s.whatsapp.net", Text: "[foto]"})
	sync("/velho")
	sync("/novo")
	if n, _ := db.CountMessages(); n != 1 {
		t.Fatalf("%d mensagens", n)
	}
	ref, err := db.GetMedia(chat, "b")
	if err != nil {
		t.Fatal(err)
	}
	m := &waE2E.Message{}
	if err := proto.Unmarshal(ref.Proto, m); err != nil {
		t.Fatal(err)
	}
	im := m.GetImageMessage()
	if ref.Kind != "foto" || string(im.GetMediaKey()) != "k" || im.GetDirectPath() != "/novo" || im.JPEGThumbnail != nil {
		t.Fatalf("%s %+v", ref.Kind, im)
	}
	if msgs, _ := db.GetMessages(chat, 0, 1); msgs[0].Media != "foto" {
		t.Fatalf("%+v", msgs[0])
	}
	if !unavailable(fmt.Errorf("x: %w", whatsmeow.ErrMediaDownloadFailedWith410)) || !unavailable(whatsmeow.ErrInvalidMediaEncSHA256) || unavailable(whatsmeow.ErrNoURLPresent) || unavailable(nil) {
		t.Error("unavailable")
	}
}

func TestEditReplacesTextOnlyForTheAuthor(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	chat := types.NewJID("1", types.GroupServer)
	ana, bia := types.NewJID("5511988887777", types.DefaultUserServer), types.NewJID("5511977776666", types.DefaultUserServer)
	send := func(from types.JID, mine bool, id string, m *waE2E.Message) {
		w.handleEvent((&events.Message{RawMessage: m, Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: from, IsFromMe: mine, IsGroup: true},
			ID:            id, Timestamp: time.Unix(100, 0),
		}}).UnwrapRaw())
	}
	edit := func(id, text string) *waE2E.Message {
		return w.client.BuildEdit(chat, id, &waE2E.Message{Conversation: proto.String(text)})
	}
	check := func(want string) {
		t.Helper()
		if got, err := db.GetMessages(chat.String(), 0, 10); err != nil || len(got) != 1 || got[0].Text != want {
			t.Fatalf("esperava só %q: %+v %v", want, got, err)
		}
	}
	anaPhone := ana
	anaPhone.Device = 3 // the edit may come from another of the author's devices
	send(ana, false, "a", &waE2E.Message{Conversation: proto.String("às 15h")})
	send(anaPhone, false, "e1", edit("a", "às 17h"))
	check("às 17h")
	send(bia, false, "e2", edit("a", "forjada"))
	send(bia, true, "e3", edit("a", "forjada"))
	send(ana, false, "e4", edit("desconhecida", "nada"))
	check("às 17h")
	if hits, err := db.SearchMessages("17h", store.Filter{}, 5); err != nil || len(hits) != 1 {
		t.Fatalf("busca pelo texto novo: %+v %v", hits, err)
	}
	if hits, err := db.SearchMessages("15h", store.Filter{}, 5); err != nil || len(hits) != 0 {
		t.Fatalf("busca pelo texto antigo: %+v %v", hits, err)
	}
}
