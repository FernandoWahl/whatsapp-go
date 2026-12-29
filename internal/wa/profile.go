package wa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

const maxPhotoBytes = 5 << 20

// Profile is what WhatsApp shows about a person or group. Fields that do not
// apply, or that the person hides, are left empty.
type Profile struct {
	JID, Name string
	Group     bool
	About     string // of a person, or the description of a group

	Phone    string
	Business *types.BusinessProfile

	Owner   string
	Created time.Time
	Members []Member // administrators first

	Photo     []byte
	PhotoNote string // why there is no photo
}

// Member is a participant of a group.
type Member struct {
	JID, Name, Phone string
	Admin            bool
}

// Profile asks WhatsApp about a person or group, given a JID or phone number.
func (w *WA) Profile(ctx context.Context, who string) (*Profile, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	jid, err := parseJID(who)
	if err != nil {
		return nil, err
	}
	jid = jid.ToNonAD()
	p := &Profile{JID: jid.String()}
	community := false
	switch jid.Server {
	case types.GroupServer:
		community, err = w.groupProfile(ctx, jid, p)
	case types.DefaultUserServer, types.HiddenUserServer:
		err = w.personProfile(ctx, jid, p)
	default:
		err = errors.New("só pessoas e grupos têm perfil")
	}
	if err != nil {
		return nil, err
	}
	p.Name = w.ChatName(ctx, p.JID)
	p.Photo, err = w.photo(ctx, jid, community)
	switch {
	case errors.Is(err, whatsmeow.ErrProfilePictureNotSet):
		p.PhotoNote = "sem foto"
	case errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized):
		p.PhotoNote = "foto oculta para você"
	case err != nil:
		log.Printf("foto de perfil: %v", err)
		p.PhotoNote = "não foi possível baixar a foto"
	}
	return p, nil
}

func (w *WA) personProfile(ctx context.Context, jid types.JID, p *Profile) error {
	if pn, err := types.ParseJID(w.sameChat(ctx, jid.String())); err == nil {
		jid = pn
	}
	if jid.Server == types.DefaultUserServer {
		p.Phone = "+" + jid.User
	}
	infos, err := w.remote().GetUserInfo(ctx, []types.JID{jid})
	if err != nil {
		return fmt.Errorf("consultar o contato: %w", err)
	}
	info := infos[jid]
	p.About = info.Status
	if info.VerifiedName != nil { // only businesses have one
		if p.Business, err = w.remote().GetBusinessProfile(ctx, jid); err != nil {
			log.Printf("perfil comercial: %v", err)
		}
	}
	return nil
}

func (w *WA) groupProfile(ctx context.Context, jid types.JID, p *Profile) (community bool, err error) {
	g, err := w.remote().GetGroupInfo(ctx, jid)
	if err != nil {
		return false, fmt.Errorf("consultar o grupo: %w", err)
	}
	w.saveName(p.JID, g.Name)
	p.Group, p.About, p.Created = true, g.Topic, g.GroupCreated
	if owner := g.OwnerPN; !owner.IsEmpty() {
		p.Owner = w.ChatName(ctx, owner.String())
	} else if !g.OwnerJID.IsEmpty() {
		p.Owner = w.ChatName(ctx, g.OwnerJID.String())
	}
	for _, m := range g.Participants {
		out := Member{JID: m.JID.String(), Name: w.ChatName(ctx, m.JID.String()), Admin: m.IsAdmin || m.IsSuperAdmin}
		if pn, err := types.ParseJID(w.sameChat(ctx, m.JID.String())); m.PhoneNumber.IsEmpty() && err == nil {
			m.PhoneNumber = pn
		}
		if m.PhoneNumber.Server == types.DefaultUserServer {
			out.Phone = "+" + m.PhoneNumber.User
		}
		p.Members = append(p.Members, out)
	}
	slices.SortStableFunc(p.Members, func(a, b Member) int {
		switch {
		case a.Admin == b.Admin:
			return 0
		case a.Admin:
			return -1
		}
		return 1
	})
	return g.IsParent, nil
}

func (w *WA) photo(ctx context.Context, jid types.JID, community bool) ([]byte, error) {
	info, err := w.remote().GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{IsCommunity: community})
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, whatsmeow.ErrProfilePictureNotSet
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("servidor de fotos: %s", resp.Status)
	}
	b, err := io.ReadAll(http.MaxBytesReader(nil, resp.Body, maxPhotoBytes))
	if err != nil {
		return nil, err // not the part read so far
	}
	return b, nil
}
