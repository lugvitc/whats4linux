package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
)

// idChunk bounds the number of IDs bound per batch read.
const idChunk = 500

// requireMessage returns a wrapped ErrMessageNotFound unless (chatJID, id)
// is stored. Writes to message-scoped tables call it first so a missing
// parent is reported as a sentinel rather than a foreign key failure.
func requireMessage(tx *sql.Tx, chatJID, id string) error {
	ok, err := exists(tx, chatJID, id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("store: %s/%s: %w", chatJID, id, ErrMessageNotFound)
	}
	return nil
}

// inChunks calls fn with consecutive slices of ids of at most idChunk items.
func inChunks(ids []string, fn func(chunk []any, marks string) error) error {
	for start := 0; start < len(ids); start += idChunk {
		part := ids[start:min(start+idChunk, len(ids))]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		if err := fn(args, placeholders(len(part))); err != nil {
			return err
		}
	}
	return nil
}

// ErrCorruptRow reports a stored value that cannot be used safely, such as
// a cache file name that is not a plain base name.
var ErrCorruptRow = errors.New("store: corrupt row")

// safeName rejects cache file names read from the database that are not a
// plain base name inside their directory ("", ".", "..", or containing a
// path separator), so a corrupt row can never reach outside the cache dir.
func safeName(name string) error {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return fmt.Errorf("%w: unsafe file name %q", ErrCorruptRow, name)
	}
	return nil
}

// nullBytes stores an empty slice as NULL.
func nullBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// nullString stores "" as NULL.
func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
