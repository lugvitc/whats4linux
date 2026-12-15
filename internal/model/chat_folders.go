package model

// ChatFolders is a read-only snapshot of the account's WhatsApp lists.
// Keys are canonical chat IDs, including group IDs.
type ChatFolders struct {
	Favorites map[string]bool
	Custom    []ChatFolder
}

type ChatFolder struct {
	ID, Name string
	Chats    map[string]bool
}
