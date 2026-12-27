package model

import "context"

// ChannelSummary describes a public directory entry. Looking it up does not
// add a chat to the account.
type ChannelSummary struct {
	ID, Name, Description string
	Followers             int
	Verified, CanPost     bool
}

type ChannelQuery struct {
	Region, Category, View, Search, Cursor string
	Limit                                  int
}

type ChannelPage struct {
	Items []ChannelSummary
	Next  string
}

type ChannelService interface {
	DiscoverChannels(context.Context, ChannelQuery) (ChannelPage, error)
	SetChannelFollowed(context.Context, ChannelSummary, bool) error
	CreateChannel(ctx context.Context, name, description string, photo []byte) (Chat, error)
}
