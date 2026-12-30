package wa

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	"google.golang.org/protobuf/proto"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

// No test may reach WhatsApp: everything but localhost goes to a closed port.
func TestMain(m *testing.M) {
	os.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	os.Exit(m.Run())
}

type fakeWhatsApp struct {
	err       error // returned by every call but the ones below
	files     map[string][]byte
	broken    error // returned for paths not in files
	onReceipt func(id types.MessageID)
	groups    []*types.GroupInfo
	fetched   []appstate.WAPatchName
	sent      []string
	last      *waE2E.Message
	users     map[types.JID]types.UserInfo
	photo     string // address of every profile picture
	photoErr  error
}

func (f *fakeWhatsApp) GetGroupInfo(context.Context, types.JID) (*types.GroupInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.groups[0], nil
}

func (f *fakeWhatsApp) GetUserInfo(context.Context, []types.JID) (map[types.JID]types.UserInfo, error) {
	return f.users, f.err
}

func (f *fakeWhatsApp) GetBusinessProfile(context.Context, types.JID) (*types.BusinessProfile, error) {
	return &types.BusinessProfile{Email: "loja@exemplo.com"}, f.err
}

func (f *fakeWhatsApp) GetProfilePictureInfo(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	return &types.ProfilePictureInfo{URL: f.photo}, f.photoErr
}

func (f *fakeWhatsApp) Download(_ context.Context, m whatsmeow.DownloadableMessage) ([]byte, error) {
	if b, ok := f.files[m.GetDirectPath()]; ok {
		return b, nil
	}
	return nil, f.broken
}

func (f *fakeWhatsApp) SendMediaRetryReceipt(_ context.Context, m *types.MessageInfo, _ []byte) error {
	if f.onReceipt != nil {
		f.onReceipt(m.ID)
	}
	return f.err
}

func (f *fakeWhatsApp) Upload(_ context.Context, data []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	return whatsmeow.UploadResponse{DirectPath: "/enviado", FileLength: uint64(len(data))}, f.err
}

func (f *fakeWhatsApp) SendMessage(_ context.Context, to types.JID, m *waE2E.Message, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	f.sent, f.last = append(f.sent, to.String()+" "+m.GetConversation()), m
	id := "S1"
	if len(extra) > 0 && extra[0].ID != "" {
		id = extra[0].ID
	}
	return whatsmeow.SendResponse{ID: id, Timestamp: time.Unix(100, 0)}, f.err
}

func (f *fakeWhatsApp) CreateGroup(_ context.Context, r whatsmeow.ReqCreateGroup) (*types.GroupInfo, error) {
	f.sent = append(f.sent, fmt.Sprint(r.Name, " ", r.Participants))
	return &types.GroupInfo{JID: types.NewJID("9", types.GroupServer)}, f.err
}

func (f *fakeWhatsApp) UpdateGroupParticipants(_ context.Context, _ types.JID, ps []types.JID, _ whatsmeow.ParticipantChange) ([]types.GroupParticipant, error) {
	var out []types.GroupParticipant
	for i, p := range ps {
		out = append(out, types.GroupParticipant{JID: p, Error: i * 403})
	}
	return out, f.err
}

func (f *fakeWhatsApp) GetJoinedGroups(context.Context) ([]*types.GroupInfo, error) {
	return f.groups, f.err
}

func (f *fakeWhatsApp) FetchAppState(_ context.Context, name appstate.WAPatchName, _, _ bool) error {
	f.fetched = append(f.fetched, name)
	return f.err
}

func newFake(t *testing.T) (*WA, *fakeWhatsApp) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeWhatsApp{files: map[string][]byte{}}
	w.fake, w.MediaDir = f, dir+"/media"
	return w, f
}

const person = "5511988887777@s.whatsapp.net"

// receive stores a message carrying a file, as when it arrives.
func receive(w *WA, chat, id string, m *waE2E.Message) {
	jid, _ := types.ParseJID(chat)
	w.handleEvent(&events.Message{Message: m, Info: types.MessageInfo{ID: id, Timestamp: time.Now(),
		MessageSource: types.MessageSource{Chat: jid, Sender: jid}}})
}

func TestEveryKindOfFile(t *testing.T) {
	w, f := newFake(t)
	path := proto.String("/ok")
	f.files["/ok"], f.files["/novo"] = []byte("dados"), []byte("dados")
	for kind, m := range map[string]*waE2E.Message{
		"foto":      {ImageMessage: &waE2E.ImageMessage{DirectPath: path, JPEGThumbnail: []byte("x")}},
		"vídeo":     {VideoMessage: &waE2E.VideoMessage{DirectPath: path}},
		"áudio":     {AudioMessage: &waE2E.AudioMessage{DirectPath: path}},
		"documento": {DocumentMessage: &waE2E.DocumentMessage{DirectPath: path, FileName: proto.String("nota.pdf")}},
		"figurinha": {StickerMessage: &waE2E.StickerMessage{DirectPath: path}},
	} {
		receive(w, person, kind, m)
		got, err := w.Media(context.Background(), person, kind)
		if err != nil || got.Kind != kind || string(got.Data) != "dados" || got.Name != m.GetDocumentMessage().GetFileName() {
			t.Errorf("%s: %+v %v", kind, got, err)
		}
		if setDirectPath(m, "/novo"); fileOf(m).GetDirectPath() != "/novo" {
			t.Errorf("%s: endereço novo ignorado", kind)
		}
		delete(f.files, "/ok") // from now on only the archived copy answers
		if got, err := w.Media(context.Background(), person, kind); err != nil || string(got.Data) != "dados" {
			t.Errorf("%s arquivado: %v", kind, err)
		}
		f.files["/ok"] = []byte("dados")
	}
	receive(w, person, "ptv", &waE2E.Message{PtvMessage: &waE2E.VideoMessage{DirectPath: path}})
	if m, err := w.Media(context.Background(), person, "ptv"); err != nil || m.Kind != "vídeo" {
		t.Errorf("vídeo redondo: %+v %v", m, err)
	}
}

func TestTextOf(t *testing.T) {
	poll := &waE2E.PollCreationMessage{Name: proto.String("pizza?")}
	for want, m := range map[string]*waE2E.Message{
		"oi":                     {Conversation: proto.String("oi")},
		"link":                   {ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("link")}},
		"[foto] praia":           {ImageMessage: &waE2E.ImageMessage{Caption: proto.String("praia")}},
		"[vídeo] gol":            {VideoMessage: &waE2E.VideoMessage{Caption: proto.String("gol")}},
		"[vídeo]":                {PtvMessage: &waE2E.VideoMessage{}},
		"[documento] a.pdf nota": {DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"), Caption: proto.String("nota")}},
		"[figurinha]":            {StickerMessage: &waE2E.StickerMessage{}},
		"[localização] casa":     {LocationMessage: &waE2E.LocationMessage{Name: proto.String("casa")}},
		"[localização]":          {LiveLocationMessage: &waE2E.LiveLocationMessage{}},
		"[contato] Zé":           {ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Zé")}},
		"[enquete] pizza?":       {PollCreationMessageV3: poll},
		"":                       {ReactionMessage: &waE2E.ReactionMessage{}},
	} {
		if got := textOf(m); got != want {
			t.Errorf("%q, esperava %q", got, want)
		}
	}
}

func TestDownloadRefusals(t *testing.T) {
	w, f := newFake(t)
	ctx := context.Background()
	doc := func(size uint64) *waE2E.Message {
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{DirectPath: proto.String("/x"), FileLength: proto.Uint64(size)}}
	}
	if _, err := w.Media(ctx, person, "nada"); err == nil {
		t.Error("mensagem sem arquivo")
	}
	receive(w, person, "grande", doc(maxMediaBytes+1))
	if _, err := w.Media(ctx, person, "grande"); !errors.Is(err, errGone) {
		t.Errorf("declarado grande demais: %v", err)
	}
	f.broken = fmt.Errorf("último servidor: %w", &http.MaxBytesError{Limit: 1})
	receive(w, person, "mentiu", doc(10))
	if _, err := w.Media(ctx, person, "mentiu"); !errors.Is(err, errGone) {
		t.Errorf("tamanho mentiroso: %v", err)
	}
	if refs, err := w.db.PendingMedia(0); err != nil || len(refs) != 0 {
		t.Errorf("não podem ser tentados de novo: %v %v", refs, err)
	}
	f.broken = errors.New("sem rede")
	receive(w, person, "rede", doc(10))
	if _, err := w.Media(ctx, person, "rede"); err == nil || errors.Is(err, errGone) {
		t.Errorf("queda de rede não é definitiva: %v", err)
	}
	if err := w.db.SaveMedia(person, "lixo", "foto", []byte{0xff}); err != nil {
		t.Fatal(err)
	}
	if err := w.db.SaveMedia(person, "vazio", "foto", []byte{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"lixo", "vazio"} {
		if _, err := w.Media(ctx, person, id); err == nil {
			t.Errorf("%s abriu", id)
		}
	}
	busy, cancel := context.WithCancel(ctx)
	cancel()
	for range cap(w.downloads) {
		w.downloads <- struct{}{}
	}
	if _, err := w.Media(busy, person, "rede"); !errors.Is(err, context.Canceled) {
		t.Errorf("fila cheia: %v", err)
	}
}

// answer builds the phone's encrypted reply to a request for an expired file.
func answer(t *testing.T, id string, key []byte, n *waMmsRetry.MediaRetryNotification) *events.MediaRetry {
	t.Helper()
	plain, err := proto.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	iv := make([]byte, 12)
	enc, err := gcmutil.Encrypt(hkdfutil.SHA256(key, nil, []byte("WhatsApp Media Retry Notification"), 32), iv, plain, []byte(id))
	if err != nil {
		t.Fatal(err)
	}
	return &events.MediaRetry{MessageID: id, IV: iv, Ciphertext: enc}
}

func TestExpiredFileIsAskedToThePhone(t *testing.T) {
	key := []byte("chave-inventada-de-32-bytes-....")
	notif := func(r waMmsRetry.MediaRetryNotification_ResultType, path string) *waMmsRetry.MediaRetryNotification {
		return &waMmsRetry.MediaRetryNotification{Result: r.Enum(), DirectPath: &path}
	}
	for name, c := range map[string]struct {
		reply   func(t *testing.T) *events.MediaRetry
		data    string
		forever bool
	}{
		"reenviado": {reply: func(t *testing.T) *events.MediaRetry {
			return answer(t, "m", key, notif(waMmsRetry.MediaRetryNotification_SUCCESS, "/novo"))
		}, data: "dados"},
		"cópia ilegível": {reply: func(t *testing.T) *events.MediaRetry {
			return answer(t, "m", key, notif(waMmsRetry.MediaRetryNotification_SUCCESS, "/ruim"))
		}, forever: true},
		"apagado no celular": {reply: func(t *testing.T) *events.MediaRetry {
			return answer(t, "m", key, notif(waMmsRetry.MediaRetryNotification_NOT_FOUND, ""))
		}, forever: true},
		"celular falhou": {reply: func(t *testing.T) *events.MediaRetry {
			return answer(t, "m", key, notif(waMmsRetry.MediaRetryNotification_GENERAL_ERROR, ""))
		}, forever: true},
		"indisponível": {reply: func(*testing.T) *events.MediaRetry {
			return &events.MediaRetry{MessageID: "m", Error: &events.MediaRetryError{Code: 2}}
		}, forever: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, f := newFake(t)
			f.broken = whatsmeow.ErrInvalidMediaEncSHA256
			f.files["/novo"] = []byte("dados")
			f.onReceipt = func(types.MessageID) {
				e := c.reply(t)
				w.handleEvent(e)
				w.handleEvent(e) // a repeated answer must not block
			}
			receive(w, person, "m", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/velho"), MediaKey: key}})
			m, err := w.Media(context.Background(), person, "m")
			if c.data != "" && (err != nil || string(m.Data) != c.data) {
				t.Fatalf("%+v %v", m, err)
			}
			if errors.Is(err, errGone) != c.forever {
				t.Errorf("definitivo deveria ser %v: %v", c.forever, err)
			}
			if len(w.reuploads) != 0 {
				t.Error("espera esquecida na memória")
			}
		})
	}

	w, f := newFake(t)
	f.broken, f.err = whatsmeow.DownloadHTTPError{Response: &http.Response{StatusCode: 410}}, errors.New("offline")
	receive(w, person, "m", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/x")}})
	if _, err := w.Media(context.Background(), person, "m"); err == nil || errors.Is(err, errGone) {
		t.Errorf("sem conexão deveria poder tentar depois: %v", err)
	}
	f.err = nil
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := w.Media(ctx, person, "m"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("celular mudo: %v", err)
	}
}

func TestArchivePending(t *testing.T) {
	w, f := newFake(t)
	audio := func(path string) *waE2E.Message {
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{DirectPath: &path}}
	}
	f.files["/ok"], f.broken = []byte("som"), errors.New("sem rede")
	receive(w, "1@g.us", "bom", audio("/ok"))
	receive(w, "1@g.us", "rede", audio("/x"))
	receive(w, "1@g.us", "foto", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{DirectPath: proto.String("/ok")}})
	receive(w, "1@g.us", "enorme", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{DirectPath: proto.String("/ok"), FileLength: proto.Uint64(1 << 40)}})
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	w.archivePending(stopped)
	w.RunArchive(stopped)
	w.RunTranscription(stopped)
	if refs, _ := w.db.PendingMedia(0); len(refs) != 4 {
		t.Fatalf("parado não deveria fazer nada: %d", len(refs))
	}
	w.archivePending(context.Background())
	refs, err := w.db.PendingMedia(0)
	if err != nil || len(refs) != 1 || refs[0].MsgID != "rede" {
		t.Errorf("só a queda de rede fica para depois: %+v %v", refs, err)
	}
	if files, _ := os.ReadDir(w.MediaDir); len(files) != 1 {
		t.Errorf("guardados: %v", files)
	}
}

func TestSendAndGroups(t *testing.T) {
	w, f := newFake(t)
	ctx := context.Background()
	if id, err := w.SendText(ctx, "+5511988887777", "oi", ""); err != nil || id != "S1" || f.sent[0] != person+" oi" {
		t.Fatalf("%q %v %v", id, err, f.sent)
	}
	if msgs, err := w.db.GetMessages(person, 0, 5); err != nil || len(msgs) != 1 || !msgs[0].FromMe {
		t.Errorf("a enviada não foi guardada: %+v %v", msgs, err)
	}
	if id, err := w.CreateGroup(ctx, "Praia", []string{"5511988887777"}); err != nil || id != "9@g.us" || !strings.Contains(f.sent[1], person) {
		t.Errorf("criar grupo: %q %v %v", id, err, f.sent)
	}
	got, err := w.UpdateGroup(ctx, "9@g.us", "add", []string{"1", "2"})
	if want := map[string]int{"1@s.whatsapp.net": 0, "2@s.whatsapp.net": 403}; err != nil || !maps.Equal(got, want) {
		t.Errorf("participantes: %v %v", got, err)
	}

	calls := len(f.sent)
	for name, run := range map[string]func() error{
		"destinatário vazio":  func() error { _, err := w.SendText(ctx, " ", "oi", ""); return err },
		"participante vazio":  func() error { _, err := w.CreateGroup(ctx, "x", []string{""}); return err },
		"não é grupo":         func() error { _, err := w.UpdateGroup(ctx, person, "add", []string{"1"}); return err },
		"grupo ilegível":      func() error { _, err := w.UpdateGroup(ctx, "a.b.c@g.us", "add", nil); return err },
		"ação desconhecida":   func() error { _, err := w.UpdateGroup(ctx, "9@g.us", "ban", []string{"1"}); return err },
		"participante errado": func() error { _, err := w.UpdateGroup(ctx, "9@g.us", "add", []string{""}); return err },
	} {
		if run() == nil {
			t.Errorf("%s: aceito", name)
		}
	}
	if len(f.sent) != calls {
		t.Error("pedido inválido chegou ao WhatsApp")
	}
	f.err = errors.New("offline")
	if _, err := w.SendText(ctx, "2", "oi", ""); err == nil {
		t.Error("falha de envio escondida")
	}
	if msgs, _ := w.db.GetMessages("2@s.whatsapp.net", 0, 5); len(msgs) != 0 {
		t.Error("mensagem que falhou foi guardada como enviada")
	}
	if _, err := w.CreateGroup(ctx, "x", []string{"1"}); err == nil {
		t.Error("falha ao criar escondida")
	}
	if _, err := w.UpdateGroup(ctx, "9@g.us", "add", []string{"1"}); err == nil {
		t.Error("falha ao mudar escondida")
	}
}

func TestConnectionEvents(t *testing.T) {
	w, f := newFake(t)
	f.groups = []*types.GroupInfo{{JID: types.NewJID("7", types.GroupServer), GroupName: types.GroupName{Name: "Futebol"}}}
	f.err = errors.New("offline")
	w.loadGroupNames()
	w.loadFavorites()
	if len(f.fetched) != 1 {
		t.Errorf("deveria parar na primeira falha: %v", f.fetched)
	}
	f.err = nil
	w.loadGroupNames()
	w.loadFavorites()
	w.loadFavorites() // known now: not asked again
	if len(f.fetched) != 4 {
		t.Errorf("coleções lidas: %v", f.fetched)
	}
	ctx := context.Background()
	if got := w.ChatName(ctx, "7@g.us"); got != "Futebol" {
		t.Errorf("nome do grupo: %q", got)
	}

	w.setQR("codigo")
	w.setConnected(true)
	if !w.Connected() || w.QR() != "" {
		t.Error("conectado ainda mostra o QR")
	}
	w.handleEvent(&events.GroupInfo{JID: types.NewJID("7", types.GroupServer), Name: &types.GroupName{Name: "Vôlei"}})
	w.handleEvent(&events.JoinedGroup{GroupInfo: types.GroupInfo{JID: types.NewJID("8", types.GroupServer), GroupName: types.GroupName{Name: "Xadrez"}}})
	if a, b := w.ChatName(ctx, "7@g.us"), w.ChatName(ctx, "8@g.us"); a != "Vôlei" || b != "Xadrez" {
		t.Errorf("nomes: %q %q", a, b)
	}
	w.handleEvent(&events.Disconnected{})
	if w.Connected() {
		t.Error("queda ignorada")
	}
	w.setConnected(true)
	w.handleEvent(&events.LoggedOut{})
	if w.Connected() || w.Phone() != "" {
		t.Error("desvinculado ainda conectado")
	}
}

func TestPairingOffline(t *testing.T) {
	w, _ := newFake(t)
	ctx := context.Background()
	for range 2 { // a failure must not block the next try
		if err := w.Start(ctx); err == nil {
			t.Fatal("conectou sem rede")
		}
	}
	w.setPairing(true)
	if err := w.StartPairing(ctx); err != nil {
		t.Errorf("já em andamento: %v", err)
	}
	w.setPairing(false)
	jid := types.NewJID("5511999999999", types.DefaultUserServer)
	w.client.Store.ID = &jid
	if w.Phone() != "5511999999999" {
		t.Error("número")
	}
	if w.Start(ctx) == nil || w.StartPairing(ctx) == nil {
		t.Error("conectou sem rede")
	}
	w.Disconnect()
}
