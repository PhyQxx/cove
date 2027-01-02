package coveui

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	archiveRecent = iota
	archiveImported
	archiveBrief
)

type archiveBrowser struct {
	open, pinned, raw       *ui.Signal[bool]
	mode                    *ui.Signal[int]
	query, selected, source *ui.Signal[string]
	choosing                *ui.Signal[bool]
	page, revision          *ui.Signal[int]
	folded                  map[string]bool
	cancel                  context.CancelFunc
	generation              int
	rows                    []archiveRow
}

func (b *archiveBrowser) init() {
	b.open, b.pinned, b.raw = ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	b.mode, b.page, b.revision = ui.NewSignal(archiveImported), ui.NewSignal(0), ui.NewSignal(0)
	b.query, b.selected = ui.NewSignal(""), ui.NewSignal("")
	b.source, b.choosing = ui.NewSignal(""), ui.NewSignal(false)
	b.folded = make(map[string]bool)
}

type archiveMessage struct {
	text string
	user bool
}
type archiveItem struct {
	id, title, source, dir, ids string
	activity                    time.Time
	pinned                      bool
	messages                    []archiveMessage
}

type archiveRow struct {
	key, id, label, detail, tip string
	depth, page                 int
	folded, pinned              bool
}

func archiveDir(t *Thread) string {
	if t.ImportedDir != nil {
		return *t.ImportedDir
	}
	return t.WorktreePath
}

// Copy only immutable fields for background search. Never walk tool payloads,
// read a transcript from disk or retain a live thread in a worker.
func archiveSnapshot(threads []*Thread, mode int, source string, pinned, search bool) []archiveItem {
	var out []archiveItem
	for _, t := range threads {
		if t == nil || source != "" && providerDisplayName(t.Provider) != source || pinned && !t.HistoryPinned || mode == archiveImported && t.ImportedDir == nil || mode == archiveRecent && t.ImportedDir != nil && !t.HistoryPinned {
			continue
		}
		x := archiveItem{id: t.ID, title: t.displayTitle(), source: providerDisplayName(t.Provider), dir: archiveDir(t), ids: t.ID + "\n" + t.SessionID, pinned: t.HistoryPinned, activity: t.activityTime()}
		for _, prev := range t.PreviousSessions {
			x.ids += "\n" + prev.SessionID
		}
		if n := len(t.Messages); n > 0 {
			// An import timestamp can be much later than the last conversation.
			at := t.Messages[n-1].CreatedAt
			if !at.IsZero() && (t.ImportedDir != nil || at.After(x.activity)) {
				x.activity = at
			}
		}
		if search {
			x.messages = make([]archiveMessage, 0, len(t.Messages))
			for _, m := range t.Messages {
				x.messages = append(x.messages, archiveMessage{m.Text, m.IsUser})
			}
		}
		out = append(out, x)
	}
	return out
}

type archiveMatch struct {
	item                                                    archiveItem
	exactID, exactTitle, titleHits, together, user, matches int
	at                                                      int
	snippet                                                 string
}

func archiveHit(ctx context.Context, x archiveItem, query string, terms []string) (archiveMatch, bool) {
	hit := archiveMatch{item: x}
	if query == "" {
		return hit, true
	}
	title := strings.ToLower(x.title)
	ids := strings.ToLower(x.ids)
	if slices.Contains(strings.Split(ids, "\n"), query) {
		hit.exactID = 1
	}
	if title == query {
		hit.exactTitle = 1
	}
	metadata := strings.ToLower(x.source+"\n"+x.dir) + "\n" + ids
	found := make([]bool, len(terms))
	for i, term := range terms {
		if strings.Contains(title, term) {
			hit.titleHits++
			found[i] = true
		} else {
			found[i] = strings.Contains(metadata, term)
		}
	}
	for i, m := range x.messages {
		if ctx.Err() != nil {
			return hit, false
		}
		lower := strings.ToLower(m.text)
		count, first := 0, len(lower)
		for j, term := range terms {
			if pos := strings.Index(lower, term); pos >= 0 {
				found[j] = true
				count++
				first = min(first, pos)
			}
		}
		if count == 0 {
			continue
		}
		hit.matches++
		if count > hit.together || count == hit.together && m.user && hit.user == 0 {
			hit.together, hit.at, hit.user = count, i, 0
			if m.user {
				hit.user = 1
			}
			// Folding can change UTF-8 byte lengths. Map by rune index.
			source := []rune(m.text)
			offset := len([]rune(lower[:first]))
			start, end := max(0, offset-16), min(len(source), offset+56)
			hit.snippet = strings.Join(strings.Fields(string(source[start:end])), " ")
		}
	}
	return hit, !slices.Contains(found, false)
}

func archiveResults(ctx context.Context, items []archiveItem, mode int, query string, folded map[string]bool) []archiveRow {
	query = strings.TrimSpace(strings.ToLower(query))
	terms := strings.Fields(query)
	var hits []archiveMatch
	for _, x := range items {
		if ctx.Err() != nil {
			return nil
		}
		if hit, ok := archiveHit(ctx, x, query, terms); ok {
			hits = append(hits, hit)
		}
	}
	slices.SortStableFunc(hits, func(a, b archiveMatch) int {
		if query == "" && a.item.pinned != b.item.pinned {
			if a.item.pinned {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.exactID, a.exactID), cmp.Compare(b.exactTitle, a.exactTitle), cmp.Compare(b.titleHits, a.titleHits), cmp.Compare(b.together, a.together), cmp.Compare(b.user, a.user), cmp.Compare(b.matches, a.matches), b.item.activity.Compare(a.item.activity), strings.Compare(a.item.id, b.item.id))
	})
	var rows []archiveRow
	add := func(h archiveMatch, depth int) {
		x := h.item
		detail := h.snippet
		if detail == "" && mode != archiveImported {
			detail = strings.TrimSpace(x.source + "  " + filepath.Base(x.dir))
			if x.dir == "" {
				detail = x.source
			}
		}
		rows = append(rows, archiveRow{key: "item-" + x.id, id: x.id, label: x.title, tip: strings.TrimSpace(x.title + "\n" + x.dir), depth: depth, detail: detail, page: h.at, pinned: x.pinned})
	}
	if mode != archiveImported || query != "" {
		for _, h := range hits {
			add(h, 0)
		}
		return rows
	}
	// Preserve the first descendant's pin and activity order at each level.
	var group func([]archiveMatch, int, string)
	group = func(list []archiveMatch, depth int, prefix string) {
		var order []string
		groups := make(map[string][]archiveMatch)
		for _, h := range list {
			k := h.item.source
			if depth == 1 {
				k = h.item.dir
			}
			if len(groups[k]) == 0 {
				order = append(order, k)
			}
			groups[k] = append(groups[k], h)
		}
		for _, name := range order {
			kids := groups[name]
			if depth == 1 && (name == "" || len(kids) == 1) {
				for _, h := range kids {
					add(h, 1)
				}
				continue
			}
			key := fmt.Sprintf("%s%d/%s", prefix, len(name), name)
			label := name
			if depth == 1 {
				label = filepath.Base(name)
			}
			rows = append(rows, archiveRow{key: key, label: label, tip: name, detail: fmt.Sprint(len(kids)), depth: depth, folded: folded[key]})
			if folded[key] {
				continue
			}
			if depth == 0 {
				group(kids, 1, key+"/")
			} else {
				for _, h := range kids {
					add(h, 2)
				}
			}
		}
	}
	group(hits, 0, "group-")
	return rows
}
