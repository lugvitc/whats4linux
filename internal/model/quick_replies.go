package model

import "context"

// QuickReply is a WhatsApp Business quick reply ("/shortcut" template)
// synced via WhatsApp app state (WAPatchRegular).
type QuickReply struct {
	Shortcut string
	Message  string
	Keywords []string
	Count    int32
}

// QuickReplyService reads and mutates the account's WhatsApp Business quick
// replies. Optional interface asserted on Backend; mutating methods perform
// network I/O and must never be called on the GTK main thread.
type QuickReplyService interface {
	QuickReplies() []QuickReply
	SaveQuickReply(ctx context.Context, qr QuickReply) error
	DeleteQuickReply(ctx context.Context, shortcut string) error
}

// ChatFolderEditor mutates the account's WhatsApp Lists (labels) and list
// memberships via WhatsApp app state (WAPatchRegular). Optional interface
// asserted on Backend; never call on the GTK main thread.
type ChatFolderEditor interface {
	CreateChatFolder(ctx context.Context, name string) (ChatFolder, error)
	RenameChatFolder(ctx context.Context, id, name string) error
	DeleteChatFolder(ctx context.Context, id string) error
	SetChatFolderMember(ctx context.Context, folderID, chatID string, member bool) error
}
