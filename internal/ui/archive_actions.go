package coveui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"cove/internal/config"
)

// Keep the user's goal, recent exchange and samples of intermediate progress
// in chronological order. Never forward tools, credentials from runner state,
// automatic handoffs or a native resume ID as part of the draft.
func archiveExcerpt(messages []*Message, user, assistant string) string {
	var turns []*Message
	first, last := -1, -1
	for _, m := range messages {
		if m.autoHandoff || strings.TrimSpace(m.Text) == "" {
			continue
		}
		if m.IsUser {
			if first == -1 {
				first = len(turns)
			}
			last = len(turns)
		}
		turns = append(turns, m)
	}
	n := len(turns)
	if n == 0 {
		return ""
	}
	left := 16000
	chosen := make(map[int]string)
	take := func(i, limit int) {
		if i < 0 || chosen[i] != "" || left < 90 {
			return
		}
		role := assistant
		if turns[i].IsUser {
			role = user
		}
		text := handoffClip(strings.TrimSpace(turns[i].Text), min(limit, left-32))
		chosen[i] = "[" + role + "] " + text
		left -= utf8.RuneCountInString(chosen[i]) + 8
	}
	take(first, 2000)
	take(last, 2500)
	take(n-1, 3000)
	if n > 8 {
		for i := 1; i <= 6; i++ {
			take((n-1)*i/7, 600)
		}
	}
	for i := n - 1; i >= 0 && left >= 90; i-- {
		take(i, 1600)
	}
	var parts []string
	prev := -1
	for i := range turns {
		if text := chosen[i]; text != "" {
			if prev+1 != i {
				parts = append(parts, "[…]")
			}
			parts = append(parts, text)
			prev = i
		}
	}
	return strings.Join(parts, "\n\n")
}

func (a *App) continueArchive(t *Thread, provider Provider) {
	if a.threadByID(t.ID) != t || !a.canSelectAgent(provider) {
		return
	}
	excerpt := archiveExcerpt(t.Messages, a.t("chat.you"), providerDisplayName(t.Provider))
	if excerpt == "" {
		a.toast(a.t("inbox.noResults"))
		return
	}
	req := historyDraft{Provider: provider, SourceID: t.ID, Draft: a.tf("archive.context", map[string]any{"title": t.displayTitle()}) + "\n\n" + excerpt + "\n\n" + historyRequest + "\n"}
	dir := archiveDir(t)
	ctx := a.lifecycleContext()
	go func() {
		info := historyDirectory(dir)
		if ctx.Err() != nil {
			return
		}
		a.runOnUI(func() {
			if a.threadByID(t.ID) == t && a.archive.selected.Peek() == t.ID && a.archive.open.Peek() && archiveDir(t) == dir {
				a.openHistoryRequest(info, req)
				a.archive.open.Set(false)
				a.archive.selected.Set("")
			}
		})
	}()
}

type transcriptEntry struct {
	ID    string                 `json:"id"`
	User  bool                   `json:"user"`
	Text  string                 `json:"text"`
	Files []string               `json:"files,omitempty"`
	Tools []config.SavedToolItem `json:"tools,omitempty"`
}

type transcriptExport struct {
	ID        string                `json:"cove_id"`
	Title     string                `json:"title"`
	Agent     Provider              `json:"agent"`
	Session   string                `json:"session_id,omitempty"`
	Previous  []config.AgentSession `json:"previous_sessions,omitempty"`
	Directory string                `json:"directory,omitempty"`
	Source    string                `json:"source,omitempty"`
	Messages  []transcriptEntry     `json:"messages"`
}

// Snapshot all visible turns, including the portion before the persistence
// window. Leave live handles and binary attachments out of exported data.
func exportSnapshot(t *Thread) transcriptExport {
	out := transcriptExport{ID: t.ID, Title: t.displayTitle(), Agent: t.Provider, Session: t.SessionID, Previous: slices.Clone(t.PreviousSessions), Directory: archiveDir(t), Source: t.HandoffSource}
	for _, m := range t.Messages {
		msg := transcriptEntry{ID: m.ID, User: m.IsUser, Text: m.Text}
		for _, file := range m.Attachments {
			if file.Path != "" {
				msg.Files = append(msg.Files, file.Path)
			}
		}
		if m.Tools != nil {
			for _, tool := range m.Tools.Items {
				if tool == nil {
					continue
				}
				msg.Tools = append(msg.Tools, config.SavedToolItem{Label: tool.Label, Meta: tool.Meta, Detail: tool.Detail})
			}
		}
		out.Messages = append(out.Messages, msg)
	}
	return out
}

func (x transcriptExport) render(structured bool) ([]byte, error) {
	if structured {
		return json.MarshalIndent(x, "", "  ")
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n- Cove ID: %s\n- %s ID: %s\n", x.Title, x.ID, x.Agent, x.Session)
	for _, id := range x.Previous {
		fmt.Fprintf(&out, "- %s ID: %s\n", id.Provider, id.SessionID)
	}
	if x.Directory != "" {
		fmt.Fprintf(&out, "- %s\n", x.Directory)
	}
	for _, m := range x.Messages {
		role := string(x.Agent)
		if m.User {
			role = "User"
		}
		fmt.Fprintf(&out, "\n## %s\n\n%s\n", role, m.Text)
		for _, file := range m.Files {
			fmt.Fprintf(&out, "\n- %s\n", file)
		}
	}
	return []byte(out.String()), nil
}

func (a *App) exportArchive(t *Thread, structured bool) {
	if a.threadByID(t.ID) != t {
		return
	}
	title, prefs := a.t("file.saveTitle"), a.PrefsPath
	name := "cove-chat.md"
	if structured {
		name = "cove-chat.json"
	}
	data := exportSnapshot(t)
	go func() {
		dst, err := a.promptSaveFile(title, name)
		if err == nil && dst == "" {
			return
		}
		if err == nil {
			err = data.save(dst, prefs, structured)
		}
		a.postOnUI(func() {
			if err != nil {
				a.toast(a.t("archive.failed"))
			} else {
				a.toast(a.t("archive.saved"))
			}
		})
	}()
}

func (x transcriptExport) save(dst, prefs string, structured bool) error {
	data, err := x.render(structured)
	if err != nil {
		return err
	}
	if prefs != "" {
		dir, err := filepath.EvalSymlinks(filepath.Dir(dst))
		if err != nil {
			return err
		}
		root, err := filepath.EvalSymlinks(filepath.Dir(prefs))
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) {
			return os.ErrPermission
		}
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}
