package backend

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var _ model.ChatFolderEditor = (*Backend)(nil)

type folderKey struct{}
type chatLabel struct {
	name  string
	kind  waSyncAction.LabelEditAction_ListType
	order int32
	chats map[string]bool
}
type chatFolders struct {
	mu               sync.Mutex
	loaded, fetching bool
	labels, snapshot map[string]*chatLabel
	favorites        map[string]bool
	order            map[string]int32
}

func (b *Backend) folders() *chatFolders {
	return sessionValue(b.cur(), folderKey{}, func() *chatFolders { return &chatFolders{labels: map[string]*chatLabel{}} })
}

// hasFolderName reports whether a custom list with name already exists,
// comparing case-insensitively.
func (s *chatFolders) hasFolderName(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.labels {
		if l.kind == waSyncAction.LabelEditAction_CUSTOM && strings.EqualFold(l.name, name) {
			return true
		}
	}
	return false
}

// hasFolderNameExcept is hasFolderName, ignoring the list with id.
func (s *chatFolders) hasFolderNameExcept(id, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, l := range s.labels {
		if k != id && l.kind == waSyncAction.LabelEditAction_CUSTOM && strings.EqualFold(l.name, name) {
			return true
		}
	}
	return false
}

// Regular contains list definitions and associations. The existing regular_high
// sync delivers FavoritesAction. Fetch the former just once per linked session.
func (b *Backend) loadChatFolders() {
	client, err := b.loggedIn()
	if err != nil {
		return
	}
	state := b.folders()
	state.mu.Lock()
	if state.loaded || state.fetching {
		state.mu.Unlock()
		return
	}
	state.fetching = true
	state.mu.Unlock()
	err = client.FetchAppState(b.ctx, appstate.WAPatchRegular, true, false)
	state.mu.Lock()
	state.fetching = false
	state.mu.Unlock()
	if err != nil {
		b.log.Warnf("chat lists: %v", err)
	}
}

func (b *Backend) folderAction(ev *events.AppState) {
	if ev.SyncActionValue == nil {
		return
	}
	if a := ev.GetFavoritesAction(); a != nil {
		ids := make(map[string]bool)
		for _, f := range a.GetFavorites() {
			if j, err := types.ParseJID(f.GetID()); err == nil && !j.IsEmpty() {
				ids[b.canon(j).String()] = true
			}
		}
		s := b.folders()
		s.mu.Lock()
		s.favorites = ids
		s.mu.Unlock()
	} else if a := ev.GetLabelReorderingAction(); a != nil {
		order := make(map[string]int32)
		for i, id := range a.GetSortedLabelIDs() {
			order[strconv.Itoa(int(id))] = int32(i)
		}
		s := b.folders()
		s.mu.Lock()
		s.order = order
		s.mu.Unlock()
	} else {
		return
	}
	b.publish(model.Event{Type: model.EventChatFolders})
}

// Full sync may deliver associations before the label name. Stage the entire
// set and replace the previous snapshot only when WhatsApp finishes the sync.
func (b *Backend) folderEvent(event any) {
	s := b.folders()
	var id, jid string
	var full, labeled bool
	var edit *waSyncAction.LabelEditAction
	switch e := event.(type) {
	case *events.LabelEdit:
		if e.Action == nil {
			return
		}
		id, full, edit = e.LabelID, e.FromFullSync, e.Action
	case *events.LabelAssociationChat:
		if e.Action == nil || e.JID.IsEmpty() {
			return
		}
		id, full, jid, labeled = e.LabelID, e.FromFullSync, b.canon(e.JID).String(), e.Action.GetLabeled()
	case *events.AppStateSyncComplete:
		if e.Name != appstate.WAPatchRegular {
			return
		}
		s.mu.Lock()
		s.labels, s.snapshot, s.loaded = s.snapshot, nil, true
		if s.labels == nil {
			s.labels = make(map[string]*chatLabel)
		}
		s.mu.Unlock()
		b.publish(model.Event{Type: model.EventChatFolders})
		return
	}
	if id == "" {
		return
	}
	s.mu.Lock()
	labels := s.labels
	if full {
		if s.snapshot == nil {
			s.snapshot = make(map[string]*chatLabel)
		}
		labels = s.snapshot
	}
	l := labels[id]
	if l == nil {
		l = &chatLabel{chats: map[string]bool{}}
		labels[id] = l
	}
	switch {
	case edit != nil && edit.GetDeleted():
		delete(labels, id)
	case edit != nil:
		l.name, l.kind, l.order = strings.TrimSpace(edit.GetName()), edit.GetType(), edit.GetOrderIndex()
	case labeled:
		l.chats[jid] = true
	default:
		delete(l.chats, jid)
	}
	s.mu.Unlock()
	if !full {
		b.publish(model.Event{Type: model.EventChatFolders})
	}
}

// ChatFolders returns an independent snapshot. No I/O on the GTK thread.
func (b *Backend) ChatFolders() model.ChatFolders {
	overrides := b.chatOptions("favourite")
	s := b.folders()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := model.ChatFolders{Favorites: maps.Clone(s.favorites)}
	order := func(id string) int32 {
		if n, ok := s.order[id]; ok {
			return n
		}
		if l := s.labels[id]; l != nil {
			return l.order
		}
		return 0
	}
	for id, l := range s.labels {
		switch l.kind {
		case waSyncAction.LabelEditAction_FAVORITES:
			if out.Favorites == nil {
				out.Favorites = maps.Clone(l.chats)
			}
		case waSyncAction.LabelEditAction_CUSTOM:
			if l.name != "" {
				out.Custom = append(out.Custom, model.ChatFolder{ID: id, Name: l.name, Chats: maps.Clone(l.chats)})
			}
		}
	}
	for id, value := range overrides {
		if on, ok := value.(bool); ok {
			if on {
				if out.Favorites == nil {
					out.Favorites = map[string]bool{}
				}
				out.Favorites[id] = true
			} else {
				delete(out.Favorites, id)
			}
		}
	}
	slices.SortFunc(out.Custom, func(a, b model.ChatFolder) int {
		return cmp.Or(cmp.Compare(order(a.ID), order(b.ID)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// CreateChatFolder creates a new WhatsApp custom list (label) and syncs it
// over app state (WAPatchRegular). A duplicate name (trimmed, case-folded)
// is rejected so two lists cannot look identical in the UI.
func (b *Backend) CreateChatFolder(ctx context.Context, name string) (model.ChatFolder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.ChatFolder{}, fmt.Errorf("%w: list name is required", model.ErrInvalid)
	}
	if b.folders().hasFolderName(name) {
		return model.ChatFolder{}, fmt.Errorf("%w: a list named %q already exists", model.ErrInvalid, name)
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.ChatFolder{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.ChatFolder{}, err
	}

	s := b.folders()
	s.mu.Lock()
	nextID := 1
	for id := range s.labels {
		if n, err := strconv.Atoi(id); err == nil && n >= nextID {
			nextID = n + 1
		}
	}
	// nextID is already max+1, but skip any id already present so a
	// non-numeric id can never cause a collision with a live label.
	for {
		if _, taken := s.labels[strconv.Itoa(nextID)]; !taken {
			break
		}
		nextID++
	}
	id := strconv.Itoa(nextID)
	s.mu.Unlock()

	patch := appstate.BuildLabelEdit(id, name, 0, false)
	if err := client.SendAppState(ctx, patch); err != nil {
		return model.ChatFolder{}, markOffline(err)
	}
	s.mu.Lock()
	s.labels[id] = &chatLabel{
		name:  name,
		kind:  waSyncAction.LabelEditAction_CUSTOM,
		order: int32(nextID),
		chats: map[string]bool{},
	}
	s.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return model.ChatFolder{ID: id, Name: name, Chats: map[string]bool{}}, nil
}

// RenameChatFolder updates the name of an existing custom list (label).
func (b *Backend) RenameChatFolder(ctx context.Context, id, name string) error {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	if id == "" || name == "" {
		return fmt.Errorf("%w: list id and name are required", model.ErrInvalid)
	}
	s := b.folders()
	s.mu.Lock()
	l := s.labels[id]
	if l == nil {
		s.mu.Unlock()
		return fmt.Errorf("%w: no list with id %q", model.ErrNotFound, id)
	}
	if l.kind != waSyncAction.LabelEditAction_CUSTOM {
		s.mu.Unlock()
		return fmt.Errorf("%w: list %q is not a custom list", model.ErrInvalid, id)
	}
	if strings.EqualFold(l.name, name) {
		s.mu.Unlock()
		return nil // no-op rename
	}
	s.mu.Unlock()
	if b.folders().hasFolderNameExcept(id, name) {
		return fmt.Errorf("%w: a list named %q already exists", model.ErrInvalid, name)
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}

	if err := client.SendAppState(ctx, appstate.BuildLabelEdit(id, name, 0, false)); err != nil {
		return markOffline(err)
	}
	s = b.folders()
	s.mu.Lock()
	if l := s.labels[id]; l != nil {
		l.name = name
	}
	s.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}

// DeleteChatFolder removes a custom list (label) and syncs the deletion.
func (b *Backend) DeleteChatFolder(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: list id is required", model.ErrInvalid)
	}
	s := b.folders()
	s.mu.Lock()
	l := s.labels[id]
	if l == nil {
		s.mu.Unlock()
		return fmt.Errorf("%w: no list with id %q", model.ErrNotFound, id)
	}
	if l.kind != waSyncAction.LabelEditAction_CUSTOM {
		s.mu.Unlock()
		return fmt.Errorf("%w: list %q is not a custom list", model.ErrInvalid, id)
	}
	oldName := l.name
	s.mu.Unlock()
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}

	if err := client.SendAppState(ctx, appstate.BuildLabelEdit(id, oldName, 0, true)); err != nil {
		return markOffline(err)
	}
	s.mu.Lock()
	delete(s.labels, id)
	s.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}

// SetChatFolderMember adds or removes chatID from list folderID and syncs it.
func (b *Backend) SetChatFolderMember(ctx context.Context, folderID, chatID string, member bool) error {
	folderID = strings.TrimSpace(folderID)
	chatID = strings.TrimSpace(chatID)
	if folderID == "" || chatID == "" {
		return model.ErrInvalid
	}
	jid, err := types.ParseJID(chatID)
	if err != nil {
		return fmt.Errorf("%w: invalid chat JID", model.ErrInvalid)
	}
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}

	if err := client.SendAppState(ctx, appstate.BuildLabelChat(jid, folderID, member)); err != nil {
		return markOffline(err)
	}
	canon := b.canon(jid).String()
	s := b.folders()
	s.mu.Lock()
	if l := s.labels[folderID]; l != nil {
		if l.chats == nil {
			l.chats = map[string]bool{}
		}
		if member {
			l.chats[canon] = true
		} else {
			delete(l.chats, canon)
		}
	}
	s.mu.Unlock()
	b.publish(model.Event{Type: model.EventChatFolders})
	return nil
}
