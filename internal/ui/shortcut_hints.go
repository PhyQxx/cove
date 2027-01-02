package coveui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// Only use on built-in hints. The toolkit has no key names for backtick
// or backslash, so preserve the literal punctuation in those labels.
func desktopKeyLabel(label string) string {
	if ui.Cmd != ui.Ctrl {
		return label
	}
	return desktopKeys.Replace(label)
}

var desktopKeys = strings.NewReplacer("⌘↵", ui.ShortcutText(ui.Cmd, ui.KeyEnter), "⌘", "Ctrl+", "⌃", "Ctrl+")
