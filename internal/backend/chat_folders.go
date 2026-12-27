package backend

import (
	"cmp"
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
		return s.labels[id].order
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
