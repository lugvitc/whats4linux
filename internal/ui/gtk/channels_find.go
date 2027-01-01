package gtkui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type cachedSection struct {
	page model.ChannelPage
	at   time.Time
}

type channelSuggestion struct {
	item   model.ChannelSummary
	root   *gtk.Box
	avatar *Avatar
	button *gtk.Button
}

func (d *channelBrowser) releaseRows(rows *[]*channelSuggestion) {
	for _, r := range *rows {
		jobsOf(d.tab.avatars).remove(r.item.ID)
	}
	*rows = nil
}

func (d *channelBrowser) reloadPhoto(id string) {
	for _, rows := range [][]*channelSuggestion{d.homeRows, d.findRows} {
		for _, r := range rows {
			if r.item.ID == id {
				r.avatar.Reload()
			}
		}
	}
}

func (d *channelBrowser) follows(id string) bool {
	return slices.ContainsFunc(d.tab.all, func(c model.Chat) bool { return c.ID == id })
}

func (d *channelBrowser) syncFollowed() {
	chat, open := d.tab.h.OpenChat()
	if open && isChannelID(chat.ID) {
		v := d.tab.h.chat
		v.updateChannel(chat)
		v.refreshSubtitle()
	}
	for i, rows := range [][]*channelSuggestion{d.homeRows, d.findRows} {
		for _, r := range rows {
			on := d.follows(r.item.ID)
			setClass(&r.root.Widget, "selected", open && chat.ID == r.item.ID)
			r.root.SetVisible(!on || i != 0)
			if on {
				r.button.SetLabel(i18n.T("Following"))
			} else {
				r.button.SetLabel(i18n.T("Follow"))
			}
			r.button.SetSensitive(!d.busy[r.item.ID] && !r.item.CanPost)
			setClass(&r.button.Widget, "following", on)
		}
	}
}

func (d *channelBrowser) follow(item model.ChannelSummary) {
	if d.busy[item.ID] || item.CanPost {
		return
	}
	if !d.follows(item.ID) {
		d.setFollow(item, true)
		return
	}
	showConfirm(d.tab.h, confirmSpec{Title: i18n.Tf("Unfollow %s?", item.Name), Confirm: i18n.T("Unfollow"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
		if ok && !d.busy[item.ID] && d.follows(item.ID) {
			d.setFollow(item, false)
		}
	})
}

func (d *channelBrowser) setFollow(item model.ChannelSummary, on bool) {
	if d.busy == nil {
		d.busy = map[string]bool{}
	}
	d.busy[item.ID] = true
	d.syncFollowed()
	runInfoCall(d.tab.h, func(ctx context.Context) error { return d.svc.SetChannelFollowed(ctx, item, on) }, func(err error) {
		delete(d.busy, item.ID)
		if err != nil {
			d.tab.h.Toast(i18n.T("Couldn’t update this channel. Please try again."))
		} else {
			if on && !d.follows(item.ID) {
				d.tab.all = append(d.tab.all, channelChat(item))
			}
			if !on {
				d.tab.all = slices.DeleteFunc(d.tab.all, func(c model.Chat) bool { return c.ID == item.ID })
			}
			if d.tab.shown {
				d.tab.render()
				d.tab.load()
			}
		}
		d.syncFollowed()
		if p := hubOf(d.tab.h).panel; p != nil && p.chat.ID == item.ID {
			p.refresh()
		}
	})
}

func channelChat(c model.ChannelSummary) model.Chat {
	return model.Chat{ID: c.ID, Name: c.Name, Kind: model.ChatNewsletter, Channel: &c}
}

// channelFollowers is the follower count n, written as count.
func channelFollowers(n int, count string) string {
	return fmt.Sprintf(i18n.N("%s follower", "%s followers", n), count)
}

func channelFollowerCount(n int, region string) string {
	type unit struct {
		value int
		label string
	}
	units := []unit{{1_000_000_000, "B"}, {1_000_000, "M"}, {1_000, "K"}}
	if region == "IN" {
		units = []unit{{10_000_000, "Cr"}, {100_000, "L"}, {1_000, "K"}}
	}
	for _, u := range units {
		if n >= u.value {
			return channelFollowers(n, strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/float64(u.value)), ".0")+u.label)
		}
	}
	return channelFollowers(n, strconv.Itoa(n))
}

func (d *channelBrowser) appendSuggestion(box *gtk.Box, c model.ChannelSummary, home bool) {
	row := gtk.NewBox(gtk.OrientationHorizontal, 10)
	row.AddCSSClass("channel-suggestion")
	open := gtk.NewButton()
	open.AddCSSClass("channel-summary")
	open.SetHExpand(true)
	open.SetCursorFromName("pointer")
	line := gtk.NewBox(gtk.OrientationHorizontal, 16)
	jobsOf(d.tab.avatars).add(c.ID)
	avatar := NewAvatar(d.tab.avatars, c.ID, c.Name, rowAvatarSize)
	line.Append(avatar.Root)
	labels := gtk.NewBox(gtk.OrientationVertical, 4)
	labels.SetVAlign(gtk.AlignCenter)
	labels.SetHExpand(true)
	head := gtk.NewBox(gtk.OrientationHorizontal, 3)
	name := newRowLabel("chat-name")
	name.SetText(c.Name)
	name.SetHExpand(false)
	head.Append(name)
	if c.Verified {
		v := newIcon(channelVerified, 14, "channel-verified")
		setAccessibleLabel(v, i18n.T("Verified"))
		head.Append(v)
	}
	labels.Append(head)
	count := newRowLabel("chat-preview")
	count.SetText(channelFollowerCount(c.Followers, d.region))
	labels.Append(count)
	line.Append(labels)
	open.SetChild(line)
	open.ConnectClicked(func() { d.tab.h.SelectChatWith(d.tab.known(channelChat(c))) })
	row.Append(open)
	btn := gtk.NewButtonWithLabel(i18n.T("Follow"))
	btn.AddCSSClass("channel-follow")
	btn.SetVAlign(gtk.AlignCenter)
	btn.SetCursorFromName("pointer")
	btn.ConnectClicked(func() { d.follow(c) })
	row.Append(btn)
	box.Append(row)
	r := &channelSuggestion{item: c, root: row, avatar: avatar, button: btn}
	if home {
		d.homeRows = append(d.homeRows, r)
	} else {
		d.findRows = append(d.findRows, r)
	}
}

func (d *channelBrowser) loadSuggestions() {
	if d.session != nil {
		d.session()
	}
	d.releaseRows(&d.homeRows)
	clearChannelBox(d.suggest)
	if d.svc == nil {
		return
	}
	ctx, stop := context.WithCancel(ctxOf(d.tab.h.c))
	d.session = stop
	render := func(page model.ChannelPage) {
		if len(page.Items) > 0 {
			title := callsLabel(i18n.T("Find channels to follow"), "channel-suggest-title")
			d.suggest.Append(title)
			for _, c := range page.Items {
				if d.follows(c.ID) {
					continue
				}
				d.appendSuggestion(d.suggest, c, true)
				if len(d.homeRows) == 5 {
					break
				}
			}
			title.SetVisible(len(d.homeRows) > 0)
			d.syncFollowed()
		}
		b := tabButton(i18n.T("Explore channels"), d.explore)
		b.AddCSSClass("channel-explore")
		d.suggest.Append(b)
	}
	if time.Since(d.cachedAt) < 5*time.Minute {
		render(d.cached)
		return
	}
	q := model.ChannelQuery{Region: d.region, Limit: 10}
	post := hostPost(d.tab.h)
	go func() {
		page, err := d.request(ctx, q)
		post(func() {
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				d.cached, d.cachedAt = page, time.Now()
			}
			render(page)
		})
	}()
}

func (d *channelBrowser) request(ctx context.Context, q model.ChannelQuery) (model.ChannelPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return d.svc.DiscoverChannels(ctx, q)
}

func (d *channelBrowser) explore() {
	if d.svc == nil || !d.tab.shown {
		return
	}
	if !d.finding {
		d.homeSearch = d.tab.query
	}
	d.header(true)
	d.setSearch("")
	d.searchText, d.category, d.view, d.all = "", "", "", false
	showDrawerPage(d.pages, "find", "home")
	d.listingPage()
}

func (d *channelBrowser) goBack() {
	if d.all || d.searchText != "" {
		d.explore()
		return
	}
	d.stopListing()
	d.header(false)
	d.setSearch(d.homeSearch)
	d.tab.Filter(d.homeSearch)
	showDrawerPage(d.pages, "home", "home")
}

func (d *channelBrowser) search(query string) {
	text := strings.TrimSpace(query)
	if d.changing || text == d.searchText {
		return
	}
	d.searchText = text
	d.listingPage()
}

func (d *channelBrowser) stopListing() {
	if d.listing != nil {
		d.listing()
		d.listing = nil
	}
	d.releaseRows(&d.findRows)
	clearChannelBox(d.results)
}

func (d *channelBrowser) sortChips() {
	clearChannelBox(d.filters)
	d.filterBar.SetVisible(d.all && d.searchText == "")
	if !d.all || d.searchText != "" {
		return
	}
	for _, v := range []struct{ id, title string }{
		{"", i18n.T("Explore")}, {"TRENDING", i18n.T("Most active")}, {"POPULAR", i18n.T("Popular")}, {"NEW", i18n.T("New")},
	} {
		chip := gtk.NewButtonWithLabel(v.title)
		chip.AddCSSClass("folder-chip")
		setClass(&chip.Widget, "active", d.view == v.id)
		chip.ConnectClicked(func() {
			if d.view != v.id {
				d.view = v.id
				d.listingPage()
			}
		})
		d.filters.Append(chip)
	}
}

func channelSections() []struct{ id, title string } {
	return []struct{ id, title string }{
		{"", i18n.T("Explore channels")}, {"ENTERTAINMENT", i18n.T("Entertainment")}, {"SPORTS", i18n.T("Sports")}, {"NEWS", i18n.T("News")}, {"LIFESTYLE", i18n.T("Lifestyle")}, {"PEOPLE", i18n.T("People")}, {"BUSINESS", i18n.T("Business")}, {"ORGANIZATIONS", i18n.T("Organizations")},
	}
}

func (d *channelBrowser) listingPage() {
	d.stopListing()
	d.sortChips()
	ctx, stop := context.WithCancel(ctxOf(d.tab.h.c))
	d.listing = stop
	d.scroll.VAdjustment().SetValue(0)
	q := model.ChannelQuery{Category: d.category, View: d.view, Search: d.searchText, Region: d.region, Limit: 30}
	if d.all || q.Search != "" {
		d.fetchPage(ctx, q)
		return
	}
	// Category requests are sequential and stop as soon as the drawer closes.
	q.Limit = 4
	sections := channelSections()
	post := hostPost(d.tab.h)
	// Only the fixed sections of the current region are cached. Keep user
	// searches out of the cache and snapshot it before leaving the UI thread.
	if d.sections == nil {
		d.sections = map[string]cachedSection{}
	}
	cache := maps.Clone(d.sections)
	if time.Since(d.cachedAt) < 5*time.Minute {
		cache[""] = cachedSection{d.cached, d.cachedAt}
	}
	spinner := gtk.NewSpinner()
	spinner.Start()
	spinner.AddCSSClass("channel-spinner")
	d.results.Append(spinner)
	go func() {
		defer post(func() {
			if ctx.Err() == nil {
				d.results.Remove(spinner)
			}
		})
		found := false
		for _, section := range sections {
			if ctx.Err() != nil {
				return
			}
			entry := cache[section.id]
			page := entry.page
			if time.Since(entry.at) >= 5*time.Minute {
				q.Category = section.id
				var err error
				page, err = d.request(ctx, q)
				if err != nil {
					post(func() {
						if ctx.Err() == nil {
							d.directoryError()
						}
					})
					return
				}
				post(func() {
					if ctx.Err() == nil {
						d.sections[section.id] = cachedSection{page, time.Now()}
					}
				})
			}
			if len(page.Items) == 0 {
				continue
			}
			found = true
			post(func() {
				if ctx.Err() != nil {
					return
				}
				spinner.SetVisible(false)
				head := gtk.NewBox(gtk.OrientationHorizontal, 6)
				head.AddCSSClass("channel-section")
				label := callsLabel(section.title, "channel-section-title")
				label.SetHExpand(true)
				head.Append(label)
				more := gtk.NewButtonWithLabel(i18n.T("See all"))
				more.AddCSSClass("channel-link")
				more.ConnectClicked(func() { d.all = true; d.category = section.id; d.listingPage() })
				head.Append(more)
				d.results.Append(head)
				for _, c := range page.Items[:min(4, len(page.Items))] {
					d.appendSuggestion(d.results, c, false)
				}
				d.syncFollowed()
			})
		}
		if !found {
			post(func() {
				if ctx.Err() == nil {
					d.results.Append(tabStatusLabel(i18n.T("No channels found.")))
				}
			})
		}
	}()
}

func (d *channelBrowser) directoryError() {
	d.results.Append(tabStatusBox(tabStatusLabel(i18n.T("Could not load channels")), tabButton(i18n.T("Retry"), d.listingPage)))
}

func (d *channelBrowser) fetchPage(ctx context.Context, q model.ChannelQuery) {
	spinner := gtk.NewSpinner()
	spinner.Start()
	spinner.AddCSSClass("channel-spinner")
	d.results.Append(spinner)
	post := hostPost(d.tab.h)
	go func() {
		if q.Search != "" && q.Cursor == "" {
			select {
			case <-time.After(300 * time.Millisecond):
			case <-ctx.Done():
				return
			}
		}
		page, err := d.request(ctx, q)
		post(func() {
			if ctx.Err() != nil {
				return
			}
			d.results.Remove(spinner)
			if err != nil {
				d.directoryError()
				return
			}
			for _, c := range page.Items {
				d.appendSuggestion(d.results, c, false)
			}
			d.syncFollowed()
			if len(d.findRows) == 0 {
				d.results.Append(tabStatusLabel(i18n.T("No channels found.")))
			}
			if page.Next != "" && page.Next != q.Cursor {
				var more *gtk.Button
				more = tabButton(i18n.T("Show more"), func() { d.results.Remove(more); q.Cursor = page.Next; d.fetchPage(ctx, q) })
				d.results.Append(more)
			}
		})
	}()
}
