package model

import (
	"context"
	"time"
)

// ChannelSummary describes a public directory entry. Looking it up does not
// add a chat to the account.
type ChannelSummary struct {
	ID, Name, Description string
	Followers             int
	Verified, CanPost     bool
	Owner, HasPhoto       bool
	CreatedAt             time.Time
	Link, Reactions       string
	// Complete distinguishes an actual zero count from an omitted field on
	// a subscription-list entry.
	Complete bool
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

// ChannelManager loads details separately from the sparse subscriptions list.
type ChannelManager interface {
	ChannelDetails(context.Context, string) (ChannelSummary, error)
	UpdateChannel(context.Context, string, ChannelEdit) error
}

type ChannelEdit struct {
	Name, Description *string
	Photo             []byte
	Reactions         string
}
