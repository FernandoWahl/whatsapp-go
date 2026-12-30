// Package wa wraps whatsmeow: it connects to WhatsApp (QR pairing on first
// run), mirrors incoming/outgoing text messages into the store for search,
// and exposes the few actions the MCP tools need (send, create group).
package wa

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"github.com/FernandoWahl/whatsapp-go/internal/store"
)

type WA struct {
	container *sqlstore.Container
	client    *whatsmeow.Client // guarded by mu; use cli()
	db        *store.DB

	// MediaDir is where files are archived; empty keeps none. Set before Start.
	MediaDir string

	// TranscriberURL is the transcriber service; empty means none. Set before Start.
	TranscriberURL string

	mu        sync.RWMutex
	qr        string // latest QR code, empty once paired/connected
	connected bool
	pairing   bool // a QR pairing session is currently active
	syncPct   int  // last history-sync progress reported by WhatsApp
	syncAt    time.Time
	reuploads map[string][]chan *events.MediaRetry // by message id

	downloads chan struct{} // limits simultaneous downloads

	fake whatsApp // stands in for the client in tests; nil otherwise
}

// whatsApp is the part of the client that needs the account's connection.
type whatsApp interface {
	Download(ctx context.Context, msg whatsmeow.DownloadableMessage) ([]byte, error)
	SendMediaRetryReceipt(ctx context.Context, message *types.MessageInfo, mediaKey []byte) error
	Upload(ctx context.Context, data []byte, kind whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
	SendMessage(ctx context.Context, to types.JID, message *waE2E.Message, extra ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error)
	CreateGroup(ctx context.Context, req whatsmeow.ReqCreateGroup) (*types.GroupInfo, error)
	UpdateGroupParticipants(ctx context.Context, group types.JID, participants []types.JID, change whatsmeow.ParticipantChange) ([]types.GroupParticipant, error)
	GetJoinedGroups(ctx context.Context) ([]*types.GroupInfo, error)
	GetGroupInfo(ctx context.Context, group types.JID) (*types.GroupInfo, error)
	GetUserInfo(ctx context.Context, people []types.JID) (map[types.JID]types.UserInfo, error)
	GetBusinessProfile(ctx context.Context, person types.JID) (*types.BusinessProfile, error)
	GetProfilePictureInfo(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error)
	FetchAppState(ctx context.Context, name appstate.WAPatchName, fullSync, onlyIfNotSynced bool) error
}

// New builds the client, sharing the app's SQLite DB for the whatsmeow session.
func New(db *store.DB) (*WA, error) {
	// Ask for a year of history when pairing; the default is about three months.
	waStore.DeviceProps.RequireFullSync = proto.Bool(true)
	waStore.DeviceProps.HistorySyncConfig.FullSyncDaysLimit = proto.Uint32(365)

	ctx := context.Background()
	container := sqlstore.NewWithDB(db.DB, "sqlite3", waLog.Noop)
	if err := container.Upgrade(ctx); err != nil {
		return nil, fmt.Errorf("whatsmeow upgrade: %w", err)
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("get device: %w", err)
	}
	w := &WA{container: container, db: db, reuploads: map[string][]chan *events.MediaRetry{}, downloads: make(chan struct{}, 3)}
	w.client = w.newClient(device)
	return w, nil
}

func (w *WA) newClient(device *waStore.Device) *whatsmeow.Client {
	c := whatsmeow.NewClient(device, waLog.Stdout("WA", "INFO", true))
	c.SetMediaHTTPClient(&http.Client{Transport: cappedMedia{http.DefaultTransport.(*http.Transport).Clone()}})
	c.EmitAppStateEventsOnFullSync = true // favorites only arrive as app state
	c.AddEventHandler(w.handleEvent)
	return c
}

func (w *WA) cli() *whatsmeow.Client {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.client
}

func (w *WA) remote() whatsApp {
	if w.fake != nil {
		return w.fake
	}
	return w.cli()
}

// renewDevice replaces a deleted device: whatsmeow never lets one be reused,
// whether it was unlinked here or from the phone.
func (w *WA) renewDevice() {
	old := w.cli()
	if !old.Store.Deleted {
		return
	}
	old.Disconnect()
	c := w.newClient(w.container.NewDevice())
	w.mu.Lock()
	w.client = c
	w.mu.Unlock()
}

// Start connects at boot: a paired device just connects; an unpaired one
// begins a QR pairing session.
func (w *WA) Start(ctx context.Context) error {
	if w.Paired() {
		return w.cli().Connect()
	}
	return w.StartPairing(ctx)
}

// StartPairing (re)starts a QR pairing session if the device is not paired and
// none is already running. Safe to call repeatedly (e.g. each time the pairing
// page is opened), which is how a fresh code is obtained after one expires.
func (w *WA) StartPairing(ctx context.Context) error {
	if w.Paired() {
		if !w.cli().IsConnected() {
			return w.cli().Connect()
		}
		return nil
	}
	w.mu.Lock()
	if w.pairing {
		w.mu.Unlock()
		return nil
	}
	w.pairing = true
	w.mu.Unlock()

	w.renewDevice()
	// A QR channel can only be requested before connecting.
	if w.cli().IsConnected() {
		w.cli().Disconnect()
	}
	qrChan, err := w.cli().GetQRChannel(ctx)
	if err != nil {
		w.setPairing(false)
		return err
	}
	if err := w.cli().Connect(); err != nil {
		w.setPairing(false)
		return err
	}
	go func() {
		for evt := range qrChan {
			if evt.Event == "code" {
				w.setQR(evt.Code)
				log.Print("QR de pareamento disponível")
			} else {
				w.setQR("") // success/timeout/error: no code to show
			}
		}
		w.setPairing(false) // channel closed: allow a later restart
	}()
	return nil
}

func (w *WA) setPairing(v bool) {
	w.mu.Lock()
	w.pairing = v
	w.mu.Unlock()
}

// Unpair unlinks the current WhatsApp account so StartPairing can run again.
// Stored messages are kept. If WhatsApp cannot be told (offline), the local
// session is still removed and the phone keeps listing the old device.
func (w *WA) Unpair(ctx context.Context) error {
	c := w.cli()
	if c.Store.ID != nil {
		if err := c.Logout(ctx); err != nil {
			log.Printf("desvincular no WhatsApp: %v", err)
			c.Disconnect()
			if err := c.Store.Delete(ctx); err != nil {
				return fmt.Errorf("apagar sessão local: %w", err)
			}
		}
	}
	if err := w.db.SetConfig(favoritesConfig, ""); err != nil { // the next account has its own
		log.Printf("limpar favoritos: %v", err)
	}
	w.mu.Lock()
	w.qr, w.connected = "", false
	w.mu.Unlock()
	return nil
}

func (w *WA) Disconnect() { w.cli().Disconnect() }

// Paired reports whether a WhatsApp account is linked to this device.
func (w *WA) Paired() bool { return w.cli().Store.ID != nil }

// Connected reports whether the socket is currently up.
func (w *WA) Connected() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.connected
}

// QR returns the current pairing code, or "" when none is pending.
func (w *WA) QR() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.qr
}

func (w *WA) setQR(code string) {
	w.mu.Lock()
	w.qr = code
	w.mu.Unlock()
}

func (w *WA) setConnected(v bool) {
	w.mu.Lock()
	w.connected = v
	if v {
		w.qr = ""
	}
	w.mu.Unlock()
}

func (w *WA) handleEvent(evt any) {
	switch v := evt.(type) {
	case *events.Message:
		id, content := w.editOf(v) // needs the chat address as received
		v.Info.Chat = w.storedChat(v.Info.Chat)
		if content != nil {
			w.applyEdit(v.Info, id, content)
			return
		}
		// The type is checked for presence because deletion is its zero value.
		if p := v.Message.GetProtocolMessage(); p != nil && p.Type != nil && p.GetType() == waE2E.ProtocolMessage_REVOKE {
			w.applyDelete(v.Info, p.GetKey().GetID())
			return
		}
		w.storeMessage(v)
	case *events.MediaRetry:
		w.handleReupload(v)
	case *events.HistorySync:
		w.mu.Lock()
		w.syncPct, w.syncAt = int(v.Data.GetProgress()), time.Now()
		w.mu.Unlock()
		w.storeHistory(v.Data)
	case *events.Connected:
		w.setConnected(true)
		go func() { // both wait for replies, which would block this handler
			w.loadGroupNames()
			w.loadFavorites()
		}()
	case *events.AppState:
		if act := v.GetFavoritesAction(); act != nil {
			jids := []string{}
			for _, f := range act.GetFavorites() {
				jids = append(jids, f.GetID())
			}
			w.saveFavorites(jids)
		}
	case *events.GroupInfo:
		if v.Name != nil {
			w.saveName(v.JID.String(), v.Name.Name)
		}
	case *events.JoinedGroup:
		w.saveName(v.JID.String(), v.GroupInfo.Name)
	case *events.Disconnected:
		w.setConnected(false)
	case *events.LoggedOut:
		w.setConnected(false)
	}
}

func (w *WA) storeMessage(v *events.Message) {
	text := textOf(v.Message)
	if text == "" {
		return
	}
	replyTo, replyFrom, replyText := replyOf(v.Message)
	w.save(store.Message{
		ReplyTo: replyTo, ReplyFrom: replyFrom, ReplyText: replyText,
		ChatJID:   v.Info.Chat.String(),
		MsgID:     v.Info.ID,
		SenderJID: v.Info.Sender.String(),
		PushName:  v.Info.PushName,
		FromMe:    v.Info.IsFromMe,
		Timestamp: v.Info.Timestamp.Unix(),
		Text:      text,
	})
	w.saveMedia(v.Info.Chat.String(), v.Info.ID, v.Message)
}

// editOf returns the id of the message that v edits and its new content, which
// is nil when v is not an edit. WhatsApp sends edits both plain and encrypted.
func (w *WA) editOf(v *events.Message) (id string, content *waE2E.Message) {
	m := v.Message
	if enc := m.GetSecretEncryptedMessage(); enc.GetSecretEncType() == waE2E.SecretEncryptedMessage_MESSAGE_EDIT {
		dec, err := w.cli().DecryptSecretEncryptedMessage(context.Background(), v)
		if err != nil {
			log.Printf("abrir edição de mensagem: %v", err)
			return "", nil
		}
		m = (&events.Message{RawMessage: dec}).UnwrapRaw().Message
		id, content = enc.GetTargetMessageKey().GetID(), m
	}
	if p := m.GetProtocolMessage(); p.GetType() == waE2E.ProtocolMessage_MESSAGE_EDIT {
		id, content = p.GetKey().GetID(), p.GetEditedMessage()
	}
	return id, content
}

// applyEdit replaces the text of a stored message. The id comes from the
// sender, so only the author of the original may change it.
func (w *WA) applyEdit(info types.MessageInfo, id string, content *waE2E.Message) {
	text := textOf(content)
	if text == "" {
		return
	}
	chat := info.Chat.String()
	ok, err := w.wrote(info, id)
	if err == nil && !ok {
		log.Print("edição ignorada: não veio do autor da mensagem")
		return
	}
	if err == nil {
		err = w.db.EditMessage(chat, id, text)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("gravar edição: %v", err)
	}
}

// applyDelete marks a message as deleted, when asked by its author or by a
// group administrator, which WhatsApp's servers check.
func (w *WA) applyDelete(info types.MessageInfo, id string) {
	ok, err := w.wrote(info, id)
	if err == nil && !ok && (!info.IsGroup || info.Edit != types.EditAttributeAdminRevoke) {
		log.Print("exclusão ignorada: não veio do autor nem de um administrador")
		return
	}
	if err == nil {
		err = w.db.MarkDeleted(info.Chat.String(), id)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("marcar mensagem apagada: %v", err)
	}
}

// wrote reports whether the sender in info is the author of a stored message.
func (w *WA) wrote(info types.MessageInfo, id string) (bool, error) {
	m, err := w.db.GetMessage(info.Chat.String(), id)
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	return m.FromMe == info.IsFromMe &&
		(m.FromMe || w.sameChat(ctx, m.SenderJID) == w.sameChat(ctx, info.Sender.String())), nil
}

// storeHistory mirrors the backlog WhatsApp delivers on pairing (and on some
// reconnects) into the message store.
func (w *WA) storeHistory(hs *waHistorySync.HistorySync) {
	skipped := 0
	chats := map[types.JID]types.JID{} // the address each chat is stored under
	for _, conv := range hs.GetConversations() {
		w.saveName(conv.GetID(), conv.GetName())
		for _, hm := range conv.GetMessages() {
			wmi := hm.GetMessage()
			if wmi == nil {
				continue
			}
			// Parsing also unwraps disappearing and view-once messages.
			evt, err := w.cli().ParseWebMessage(types.EmptyJID, wmi)
			if err != nil {
				skipped++
				continue
			}
			chat, ok := chats[evt.Info.Chat]
			if !ok {
				chat = w.storedChat(evt.Info.Chat)
				chats[evt.Info.Chat] = chat
			}
			evt.Info.Chat = chat
			w.storeMessage(evt)
		}
	}
	if skipped > 0 {
		log.Printf("histórico: %d mensagens ilegíveis ignoradas", skipped)
	}
}

func (w *WA) save(m store.Message) {
	if err := w.db.SaveMessage(m); err != nil {
		log.Printf("gravar mensagem: %v", err)
	}
}

func (w *WA) saveName(jid, name string) {
	if jid == "" || name == "" {
		return
	}
	if err := w.db.SetChatName(jid, name); err != nil {
		log.Printf("gravar nome de conversa: %v", err)
	}
}

func (w *WA) loadGroupNames() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	groups, err := w.remote().GetJoinedGroups(ctx)
	if err != nil {
		log.Printf("listar grupos: %v", err)
		return
	}
	communities := []string{}
	for _, g := range groups {
		w.saveName(g.JID.String(), g.GroupName.Name)
		if g.IsParent || g.IsDefaultSubGroup {
			communities = append(communities, g.JID.String())
		}
	}
	b, err := json.Marshal(communities)
	if err == nil {
		err = w.db.SetConfig(communitiesConfig, string(b))
	}
	if err != nil {
		log.Printf("gravar comunidades: %v", err)
	}
}

// communitiesConfig is the config key holding, as a JSON list of JIDs, the
// communities and their announcement groups. The other groups of a community
// are ordinary ones.
const communitiesConfig = "communities"

func (w *WA) communities() (jids []string, err error) {
	v, _, err := w.db.GetConfig(communitiesConfig)
	if err != nil || v == "" {
		return nil, err
	}
	return jids, json.Unmarshal([]byte(v), &jids)
}

// favoritesConfig is the config key holding the favorite chats as a JSON list
// of JIDs; empty means they were never fetched.
const favoritesConfig = "favorites"

func (w *WA) saveFavorites(jids []string) {
	b, err := json.Marshal(jids)
	if err == nil {
		err = w.db.SetConfig(favoritesConfig, string(b))
	}
	if err != nil {
		log.Printf("gravar favoritos: %v", err)
		return
	}
	log.Printf("favoritos do WhatsApp: %d", len(jids))
}

// loadFavorites asks WhatsApp for the favorites once per pairing; later changes
// arrive by themselves. Which collection holds them is up to WhatsApp, so it
// reads the three general ones.
func (w *WA) loadFavorites() {
	if v, _, err := w.db.GetConfig(favoritesConfig); err != nil || v != "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, name := range []appstate.WAPatchName{appstate.WAPatchRegularHigh, appstate.WAPatchRegularLow, appstate.WAPatchRegular} {
		if err := w.remote().FetchAppState(ctx, name, true, false); err != nil {
			log.Printf("buscar favoritos (%s): %v", name, err) // tried again on the next connection
			return
		}
	}
	if v, _, err := w.db.GetConfig(favoritesConfig); err == nil && v == "" {
		w.saveFavorites([]string{})
	}
}

// favorites returns the favorite chats in WhatsApp's order.
func (w *WA) favorites() ([]string, error) {
	v, _, err := w.db.GetConfig(favoritesConfig)
	if err != nil || v == "" {
		return nil, err
	}
	var jids []string
	return jids, json.Unmarshal([]byte(v), &jids)
}

// sameChat maps the two addresses a person can have (hidden id and number) to
// one, so favorites match stored chats whichever of them each one uses.
func (w *WA) sameChat(ctx context.Context, jid string) string {
	id, err := types.ParseJID(jid)
	if err != nil {
		return jid
	}
	if st := w.cli().Store; st.ID != nil && id.Server == types.HiddenUserServer {
		if pn, err := st.LIDs.GetPNForLID(ctx, id.ToNonAD()); err == nil && !pn.IsEmpty() {
			id = pn
		}
	}
	return id.ToNonAD().String()
}

// Syncing returns the history-sync progress (0-99) while one is running.
func (w *WA) Syncing() (pct int, active bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.syncPct, w.syncPct < 100 && time.Since(w.syncAt) < 2*time.Minute
}

// Phone returns the linked number (digits only), or "" when not paired.
func (w *WA) Phone() string {
	if id := w.cli().Store.ID; id != nil {
		return id.User
	}
	return ""
}

// ChatName returns the best display name known for a chat or sender: the
// address-book name, the group subject, the contact's own name or the number.
func (w *WA) ChatName(ctx context.Context, jid string) string {
	id, err := types.ParseJID(jid)
	if err != nil {
		return jid
	}
	id = id.ToNonAD()
	if id == types.StatusBroadcastJID {
		return "Status"
	}
	known := []types.JID{id}
	if st := w.cli().Store; st.ID != nil && (id.Server == types.DefaultUserServer || id.Server == types.HiddenUserServer) {
		if id.Server == types.HiddenUserServer {
			if pn, err := st.LIDs.GetPNForLID(ctx, id); err == nil && !pn.IsEmpty() {
				known = append(known, pn)
				id = pn
			}
		}
		var own string // name the contact chose, used only without a saved one
		for _, k := range known {
			c, err := st.Contacts.GetContact(ctx, k)
			if err != nil || !c.Found {
				continue
			}
			if c.FullName != "" {
				return c.FullName
			}
			own = cmp.Or(own, c.BusinessName, c.PushName)
		}
		if own != "" {
			return own
		}
	}
	for _, k := range known {
		if name, err := w.db.ChatName(k.String()); err == nil && name != "" {
			return name
		}
	}
	if id.Server == types.DefaultUserServer {
		return "+" + id.User
	}
	return id.User
}

// Chat is a stored conversation with its display name.
type Chat struct {
	store.Chat
	Name     string
	Favorite bool
}

// FindChats lists up to limit conversations, most recent first, whose name has
// every word of q or whose number contains it. An empty q matches all. Named chats
// and favorites are included even without stored messages, after the others;
// onlyFavorites leaves out everything else, and waiting all but the people and
// groups whose last message is not the owner's. Status updates, channels, communities
// and the chats in exclude are never listed.
func (w *WA) FindChats(ctx context.Context, q string, onlyFavorites, waiting bool, limit int, exclude ...string) ([]Chat, error) {
	chats, err := w.db.ListChats(10000)
	if err != nil {
		return nil, err
	}
	favs, err := w.favorites()
	if err != nil {
		return nil, err
	}
	hidden, err := w.communities()
	if err != nil {
		return nil, err
	}
	hidden = append(hidden, exclude...)
	favorite := map[string]bool{}
	for _, f := range favs {
		favorite[w.sameChat(ctx, f)] = true
	}
	stored := map[string]bool{}
	for _, c := range chats {
		stored[w.sameChat(ctx, c.ChatJID)] = true
	}
	named, err := w.db.NamedChats()
	if err != nil {
		return nil, err
	}
	for _, jid := range append(favs, named...) {
		if k := w.sameChat(ctx, jid); !stored[k] {
			stored[k] = true
			chats = append(chats, store.Chat{ChatJID: jid})
		}
	}
	words := strings.Fields(fold(q))
	digits := ""
	if !strings.ContainsFunc(q, unicode.IsLetter) {
		digits = strings.Map(func(r rune) rune {
			if r < '0' || r > '9' {
				return -1
			}
			return r
		}, q)
	}
	var out []Chat
	for _, c := range chats {
		if len(out) == limit {
			break
		}
		fav := favorite[w.sameChat(ctx, c.ChatJID)]
		if onlyFavorites && !fav || waiting && !c.Waiting || !isChat(c.ChatJID) || slices.Contains(hidden, c.ChatJID) {
			continue
		}
		name := w.ChatName(ctx, c.ChatJID)
		folded := fold(name)
		missing := slices.ContainsFunc(words, func(s string) bool { return !strings.Contains(folded, s) })
		if missing && (digits == "" || !strings.Contains(c.ChatJID, digits)) {
			continue
		}
		out = append(out, Chat{c, name, fav})
	}
	return out, nil
}

// isChat is false for status updates and channels.
func isChat(jid string) bool {
	id, err := types.ParseJID(jid)
	return err == nil && (id.Server == types.DefaultUserServer || id.Server == types.HiddenUserServer || id.Server == types.GroupServer)
}

var accents = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e",
	"í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ü", "u", "ç", "c")

// fold makes names comparable regardless of case and Portuguese accents.
func fold(s string) string { return accents.Replace(strings.ToLower(s)) }

// textOf returns what to store for a message: its text or, for media, a label
// plus the caption. It is empty for reactions, edits and other control messages.
func textOf(m *waE2E.Message) string {
	label := func(kind string, details ...string) string {
		return strings.TrimSpace("[" + kind + "] " + strings.TrimSpace(strings.Join(details, " ")))
	}
	switch {
	case m.GetConversation() != "":
		return m.GetConversation()
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetText()
	case m.GetImageMessage() != nil:
		return label("foto", m.GetImageMessage().GetCaption())
	case m.GetVideoMessage() != nil:
		return label("vídeo", m.GetVideoMessage().GetCaption())
	case m.GetPtvMessage() != nil:
		return label("vídeo")
	case m.GetAudioMessage() != nil:
		return label("áudio")
	case m.GetDocumentMessage() != nil:
		return label("documento", m.GetDocumentMessage().GetFileName(), m.GetDocumentMessage().GetCaption())
	case m.GetStickerMessage() != nil:
		return label("figurinha")
	case m.GetLocationMessage() != nil:
		return label("localização", m.GetLocationMessage().GetName())
	case m.GetLiveLocationMessage() != nil:
		return label("localização")
	case m.GetContactMessage() != nil:
		return label("contato", m.GetContactMessage().GetDisplayName())
	}
	for _, p := range []*waE2E.PollCreationMessage{m.GetPollCreationMessage(), m.GetPollCreationMessageV2(), m.GetPollCreationMessageV3()} {
		if p != nil {
			return label("enquete", p.GetName())
		}
	}
	return ""
}

const maxQuoteRunes = 300

// replyOf returns the id, author and text of the message that m quotes.
func replyOf(m *waE2E.Message) (id, from, text string) {
	for _, part := range []interface{ GetContextInfo() *waE2E.ContextInfo }{
		m.GetExtendedTextMessage(), m.GetImageMessage(), m.GetVideoMessage(), m.GetPtvMessage(), m.GetAudioMessage(),
		m.GetDocumentMessage(), m.GetStickerMessage(), m.GetLocationMessage(), m.GetContactMessage(),
	} {
		if c := part.GetContextInfo(); c.GetStanzaID() != "" {
			quoted := (&events.Message{RawMessage: c.GetQuotedMessage()}).UnwrapRaw().Message
			r := []rune(textOf(quoted))
			return c.GetStanzaID(), c.GetParticipant(), string(r[:min(len(r), maxQuoteRunes)])
		}
	}
	return "", "", ""
}

// SendText sends a text message to a JID or bare phone number, quoting the
// stored message replyTo unless it is empty. Returns the message ID.
func (w *WA) SendText(ctx context.Context, to, text, replyTo string) (string, error) {
	jid, err := parseJID(to)
	if err != nil {
		return "", err
	}
	msg := &waE2E.Message{Conversation: proto.String(text)}
	if replyTo != "" {
		quote, err := w.quote(jid, replyTo)
		if err != nil {
			return "", err
		}
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: quote}}
	}
	return w.send(ctx, jid, msg, "")
}

// send delivers and stores a message under id, or a new one when it is empty.
func (w *WA) send(ctx context.Context, jid types.JID, msg *waE2E.Message, id string) (string, error) {
	resp, err := w.remote().SendMessage(ctx, jid, msg, whatsmeow.SendRequestExtra{ID: id})
	if err != nil {
		return "", err
	}
	w.saveSent(jid, resp, msg)
	return resp.ID, nil
}

// answerable returns a stored message that can be quoted or reacted to.
func (w *WA) answerable(chat types.JID, id string) (store.Message, error) {
	m, err := w.db.GetMessage(w.storedChat(chat).String(), id)
	if errors.Is(err, sql.ErrNoRows) {
		return m, errors.New("mensagem não encontrada nesta conversa")
	}
	if err == nil && m.Deleted {
		return m, errors.New("a mensagem foi apagada")
	}
	return m, err
}

func (w *WA) quote(chat types.JID, id string) (*waE2E.ContextInfo, error) {
	m, err := w.answerable(chat, id)
	if err != nil {
		return nil, err
	}
	quoted := &waE2E.Message{Conversation: proto.String(m.Text)}
	if m.Media != "" { // the text has our own label and transcript, not to be sent
		ref, err := w.db.GetMedia(m.ChatJID, id)
		if err != nil {
			return nil, err
		}
		quoted = &waE2E.Message{}
		if err := proto.Unmarshal(ref.Proto, quoted); err != nil {
			return nil, err
		}
	}
	author, err := types.ParseJID(m.SenderJID)
	if err != nil {
		return nil, err
	}
	return &waE2E.ContextInfo{StanzaID: proto.String(id), Participant: proto.String(author.ToNonAD().String()), QuotedMessage: quoted}, nil
}

// React puts an emoji on a stored message, replacing the owner's previous one.
// An empty emoji removes it.
func (w *WA) React(ctx context.Context, chat, id, emoji string) error {
	jid, err := parseJID(chat)
	if err != nil {
		return err
	}
	m, err := w.answerable(jid, id)
	if err != nil {
		return err
	}
	key := &waCommon.MessageKey{RemoteJID: proto.String(jid.String()), FromMe: proto.Bool(m.FromMe), ID: proto.String(id)}
	if jid.Server == types.GroupServer && !m.FromMe {
		author, err := types.ParseJID(m.SenderJID)
		if err != nil {
			return err
		}
		key.Participant = proto.String(author.ToNonAD().String())
	}
	_, err = w.remote().SendMessage(ctx, jid, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key: key, Text: proto.String(emoji), SenderTimestampMS: proto.Int64(time.Now().UnixMilli()),
	}})
	return err
}

// storedChat returns the address a person's conversation is already stored
// under. WhatsApp may use either their number or a hidden id, and mixing them
// would split the conversation in two.
func (w *WA) storedChat(jid types.JID) types.JID {
	st := w.cli().Store
	if st.ID == nil {
		return jid
	}
	ctx := context.Background()
	var other types.JID
	var err error
	switch jid.Server {
	case types.DefaultUserServer:
		other, err = st.LIDs.GetLIDForPN(ctx, jid.ToNonAD())
	case types.HiddenUserServer:
		other, err = st.LIDs.GetPNForLID(ctx, jid.ToNonAD())
	default:
		return jid
	}
	if err != nil || other.IsEmpty() {
		return jid
	}
	if ok, err := w.db.HasChat(jid.String()); err != nil || ok {
		return jid
	}
	if ok, err := w.db.HasChat(other.String()); err == nil && ok {
		return other
	}
	return jid
}

// saveSent stores a message sent from here: WhatsApp echoes messages only to
// the account's other devices.
func (w *WA) saveSent(chat types.JID, resp whatsmeow.SendResponse, m *waE2E.Message) {
	replyTo, replyFrom, replyText := replyOf(m)
	w.save(store.Message{
		ReplyTo: replyTo, ReplyFrom: replyFrom, ReplyText: replyText,
		ChatJID: w.storedChat(chat).String(), MsgID: resp.ID, SenderJID: resp.Sender.ToNonAD().String(),
		FromMe: true, Timestamp: resp.Timestamp.Unix(), Text: textOf(m),
	})
}

// CreateGroup creates a group with the given name and participants (JIDs or
// bare phone numbers). Returns the new group JID.
func (w *WA) CreateGroup(ctx context.Context, name string, participants []string) (string, error) {
	jids := make([]types.JID, 0, len(participants))
	for _, p := range participants {
		j, err := parseJID(p)
		if err != nil {
			return "", err
		}
		jids = append(jids, j)
	}
	info, err := w.remote().CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name: name, Participants: jids})
	if err != nil {
		return "", err
	}
	return info.JID.String(), nil
}

// UpdateGroup applies action (add, remove, promote or demote) to participants
// of a group and reports, per participant, the error code WhatsApp gave (0 = ok).
func (w *WA) UpdateGroup(ctx context.Context, group, action string, participants []string) (map[string]int, error) {
	gid, err := types.ParseJID(group)
	if err != nil {
		return nil, err
	}
	if gid.Server != types.GroupServer {
		return nil, fmt.Errorf("%q não é um grupo", group)
	}
	change := whatsmeow.ParticipantChange(action)
	switch change {
	case whatsmeow.ParticipantChangeAdd, whatsmeow.ParticipantChangeRemove,
		whatsmeow.ParticipantChangePromote, whatsmeow.ParticipantChangeDemote:
	default:
		return nil, fmt.Errorf("ação inválida: %q", action)
	}
	jids := make([]types.JID, 0, len(participants))
	for _, p := range participants {
		j, err := parseJID(p)
		if err != nil {
			return nil, err
		}
		jids = append(jids, j)
	}
	res, err := w.remote().UpdateGroupParticipants(ctx, gid, jids, change)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(res))
	for _, p := range res {
		out[p.JID.String()] = p.Error
	}
	return out, nil
}

func parseJID(s string) (types.JID, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return types.JID{}, fmt.Errorf("destinatário vazio")
	}
	if !strings.ContainsRune(s, '@') {
		// bare phone number (digits only) -> personal user JID
		return types.NewJID(strings.TrimPrefix(s, "+"), types.DefaultUserServer), nil
	}
	return types.ParseJID(s)
}
