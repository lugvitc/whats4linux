package store

import (
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Hidden reports whether m is left out of everything user-visible: a row
// of a message type that could not be converted (KindUnsupported), stored
// without its payload, so it carries nothing to show. Older builds stored
// many such rows; the rows are kept (nothing is deleted) and only reads
// skip them. A revoked one is not hidden: it shows as deleted.
func Hidden(m model.Message) bool {
	return m.Kind == model.KindUnsupported && !m.Deleted
}

// visibleRow is the SQL condition that the messages row aliased a is not
// Hidden.
func visibleRow(a string) string {
	return fmt.Sprintf("(%[1]s.kind <> %[2]d OR COALESCE(%[1]s.deleted, 0) <> 0)", a, int(model.KindUnsupported))
}
