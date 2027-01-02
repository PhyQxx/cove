package coveui

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Only replace an unmodified directory basename. A UUID elsewhere in a
// project name, or a different user-supplied name, is significant.
var workspaceUUID = regexp.MustCompile("(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")

func (r Repo) hasUUIDBasename() bool {
	return len(r.Name) == 36 && workspaceUUID.MatchString(r.Name) && strings.EqualFold(filepath.Base(r.Path), r.Name)
}

// workspaceLabels returns display overrides keyed by repo ID. Derive them
// from the full list before filtering, so pinning, sorting and searching
// don't change a label. Never inspect transcripts or persist an alias.
func (a *App) workspaceLabels() map[string]string {
	type topic struct {
		seen     bool
		title    string
		provider Provider
	}
	var topics map[string]*topic
	for _, r := range a.Repos {
		if r.hasUUIDBasename() {
			if topics == nil {
				topics = make(map[string]*topic)
			}
			topics[r.ID] = &topic{}
		}
	}
	if len(topics) == 0 {
		return nil
	}
	for _, th := range a.Threads {
		if th == nil {
			continue
		}
		t := topics[th.RepoID]
		if t == nil {
			continue
		}
		// An agent can rename a session without invalidating the whole sidebar.
		trackRev(&th.sessionRev)
		title := strings.TrimSpace(th.displayTitle())
		if title == "" || workspaceUUID.MatchString(title) || (th.CustomTitle == "" && title == th.Branch) {
			title = ""
		}
		if !t.seen {
			t.seen, t.title, t.provider = true, title, th.Provider
			continue
		}
		if t.title != title {
			t.title = ""
		}
		if t.provider != th.Provider {
			t.provider = ""
		}
	}
	groups := make(map[string][]string)
	for id, t := range topics {
		label := truncateRunes(strings.Join(strings.Fields(t.title), " "), 24)
		if label == "" {
			label = a.t("app.menu.workspace")
			if t.provider != "" {
				label = providerDisplayName(t.provider) + " " + label
			}
		}
		groups[label] = append(groups[label], id)
	}
	labels := make(map[string]string, len(topics))
	for label, ids := range groups {
		slices.Sort(ids)
		for i, id := range ids {
			if len(ids) > 1 {
				labels[id] = fmt.Sprintf("%02d · %s", i+1, label)
			} else {
				labels[id] = label
			}
		}
	}
	return labels
}

func (a *App) workspaceName(repo Repo) string {
	if repo.hasUUIDBasename() {
		if label := a.workspaceLabels()[repo.ID]; label != "" {
			return label
		}
	}
	return repo.Name
}
