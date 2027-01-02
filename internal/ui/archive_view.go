package coveui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// This effect is mounted with the local sidebar. Closing it releases the result
// list and cancels pending scans. Keep the search input mounted while typing.
func (a *App) refreshArchive() {
	b := &a.archive
	b.generation++
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	b.rows = nil
	if !b.open.Get() || b.selected.Get() != "" {
		return
	}
	a.sig.sidebarRev.Get()
	q, mode := strings.TrimSpace(b.query.Get()), b.mode.Get()
	snapshot := archiveSnapshot(a.Threads, mode, b.source.Get(), b.pinned.Get(), q != "")
	if q == "" {
		b.rows = archiveResults(context.Background(), snapshot, mode, "", b.folded)
		bumpSig(b.revision)
		return
	}
	ctx, cancel := context.WithCancel(a.lifecycleContext())
	b.cancel = cancel
	generation, folded := b.generation, maps.Clone(b.folded)
	bumpSig(b.revision)
	go func() {
		defer cancel()
		rows := archiveResults(ctx, snapshot, mode, q, folded)
		if ctx.Err() != nil {
			return
		}
		a.postOnUI(func() {
			if generation == b.generation {
				b.rows, b.cancel = rows, nil
				bumpSig(b.revision)
			}
		})
	}()
}

func (a *App) renderArchive(p components.Palette) {
	b := &a.archive
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		components.IconButton(p, a.t("sidebar.navBack"), icons.arrowLeft, false).Key("archive-back").OnClick(func() {
			if b.selected.Peek() != "" {
				b.selected.Set("")
				return
			}
			b.open.Set(false)
		})
		ui.Text(a.t("archive.title")).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextColor(p.Text), s.FontSize(14), s.FontWeight(components.WeightMedium))
		ui.Dynamic(func() {
			if id := b.selected.Get(); id != "" {
				a.sig.sidebarRev.Get()
				if th := a.threadByID(id); th != nil {
					key, icon := "sidebar.pinSession", icons.pin
					if th.HistoryPinned {
						key, icon = "sidebar.unpinSession", icons.unpin
					}
					label := a.tf(key, map[string]any{"title": th.displayTitle()})
					components.IconButton(p, label, icon, th.HistoryPinned).Key("archive-pin").Tooltip(label).OnClick(func() {
						th.HistoryPinned = !th.HistoryPinned
						if !th.IsDemo {
							a.savePreferences()
						}
						a.markSidebar()
					})
				}
			} else {
				label := a.t("sidebar.sectionPinned")
				components.IconButton(p, label, icons.pin, b.pinned.Get()).Key("archive-filter").Tooltip(label).OnClick(func() { b.pinned.Set(!b.pinned.Peek()) })
			}
		})
	})
	ui.DynamicOn(b.selected.Get, func(id string) {
		if id != "" {
			a.renderArchiveReader(p, id)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 12, 8, 12), s.Gap(8), s.NoShrink(true)).Children(func() {
			components.SearchInput(p, b.query, a.t("archive.search"), icons.search).Key("archive-query")
			components.Segmented(p, b.mode, true, a.t("archive.recent"), a.t("archive.imports"), a.t("archive.brief"))
			ui.Dynamic(func() {
				a.sig.sidebarRev.Get()
				selected := b.source.Get()
				names := map[string]bool{}
				for _, t := range a.Threads {
					if t != nil {
						names[providerDisplayName(t.Provider)] = true
					}
				}
				if len(names) < 2 && selected == "" {
					return
				}
				label := selected
				if label == "" {
					label = a.t("archive.allSources")
				}
				components.GhostButton(p, label+" ▾", nil, p.TextSecondary, selected != "").Key("archive-sources").OnClick(func() { b.choosing.Set(!b.choosing.Peek()) })
				if b.choosing.Get() {
					ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(120)).Children(func() {
						ui.Column().Style(s.Width(s.Fill)).Children(func() {
							for i, name := range append([]string{""}, slices.Sorted(maps.Keys(names))...) {
								title := name
								if name == "" {
									title = a.t("archive.allSources")
								}
								components.GhostButton(p, title, nil, p.Text, name == selected).Key(fmt.Sprintf("archive-source-%d", i)).OnClick(func() { b.source.Set(name); b.choosing.Set(false) })
							}
						})
					})
				}
			})
		})
		ui.List(func() []archiveRow {
			b.revision.Get()
			if len(b.rows) == 0 {
				label := "inbox.noResults"
				if b.cancel != nil {
					label = "mention.loading"
				}
				return []archiveRow{{key: "empty", label: a.t(label)}}
			}
			return b.rows
		}, func(row archiveRow) string { return row.key }, func(row archiveRow, _ ui.ListRow) {
			if row.key == "empty" {
				ui.Text(row.label).Style(s.Padding(12), s.FontSize(12), s.TextColor(p.TextMuted))
				return
			}
			ui.ButtonBase().Key("archive-"+row.key).Label(row.label).Tooltip(row.tip).Style(s.Width(s.Fill), s.Padding(7, 8, 7, 8+float32(row.depth)*10), s.Align(s.Center), s.Gap(6), s.Radius(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(p.SurfaceHover))).OnClick(func() {
				if row.id != "" {
					b.page.Set(row.page)
					b.selected.Set(row.id)
					return
				}
				b.folded[row.key] = !row.folded
				a.markSidebar()
			}).Children(func() {
				if row.id == "" {
					icon := icons.chevronD
					if row.folded {
						icon = icons.chevronR
					}
					ui.Icon(icon).Style(s.FontSize(11), s.TextColor(p.TextMuted))
					ui.Text(row.label).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontWeight(components.WeightMedium), s.FontSize(12), s.TextColor(p.TextSecondary))
					ui.Text(row.detail).Style(s.FontSize(11), s.TextColor(p.TextMuted), s.FontFeatures(components.TabularNums))
					return
				}
				if row.pinned {
					ui.Icon(icons.pin).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text(row.label).Style(s.Width(s.Fill), s.SingleLine(true), s.FontSize(13), s.TextColor(p.Text))
					if row.detail != "" {
						ui.Text(row.detail).Style(s.Width(s.Fill), s.SingleLine(true), s.FontSize(11), s.TextColor(p.TextMuted))
					}
				})
			})
		}).EstimatedRowHeight(36).Style(s.Width(s.Fill), s.Grow(1), s.Padding(0, 8, 10, 8)).Key("archive-list")
	})
}

func (a *App) renderArchiveReader(p components.Palette, id string) {
	b := &a.archive
	ui.Dynamic(func() {
		a.sig.sidebarRev.Get()
		th := a.threadByID(id)
		if th == nil {
			ui.Text(a.t("inbox.noResults")).Style(s.TextColor(p.TextMuted))
			return
		}
		n := len(th.Messages)
		at := max(0, min(b.page.Get(), n-1))
		raw := b.raw.Get()
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(0, 12, 8, 12), s.Gap(6)).Children(func() {
			ui.Text(th.displayTitle()).Tooltip(archiveDir(th)).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text), s.SingleLine(true), s.Width(s.Fill))
			if n > 0 {
				ui.Row().Style(s.Width(s.Fill), s.Gap(3), s.Align(s.Center)).Children(func() {
					components.IconButton(p, a.t("sidebar.navBack"), icons.chevronL, false).Key("archive-prev").Disabled(at == 0).OnClick(func() { b.page.Set(at - 1) })
					ui.Text(fmt.Sprintf("%d / %d", at+1, n)).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Grow(1), s.FontFeatures(components.TabularNums))
					components.IconButton(p, a.t("sidebar.navForward"), icons.chevronR, false).Key("archive-next").Disabled(at+1 == n).OnClick(func() { b.page.Set(at + 1) })
					label := "diff.source"
					if raw {
						label = "diff.preview"
					}
					components.IconButton(p, a.t(label), icons.fileCode, raw).Key("archive-raw").Tooltip(a.t(label)).OnClick(func() { b.raw.Set(!raw) })
				})
			}
			ui.ScrollView().Key(fmt.Sprintf("archive-content-%d-%t", at, raw)).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					if n > 0 {
						m := th.Messages[at]
						role := providerDisplayName(th.Provider)
						if m.IsUser {
							role = a.t("chat.you")
						}
						ui.Text(role).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.FontWeight(components.WeightMedium))
						ui.Dynamic(func() {
							text := m.ensureTextSig().Get()
							done := m.ensureDoneSig().Get()
							if raw {
								ui.Text(text).Style(s.Width(s.Fill), s.TextColor(p.Text), s.FontSize(13))
							} else {
								opts := &markdown.Options{Theme: a.UserMDOpts.Theme, OnLink: func(dest string) { a.openMarkdownLinkFrom(a.focusedPane(), th, dest) }}
								markdown.View(formatMarkdownLinks(text, archiveDir(th), !done), opts)
							}
						})
						for j, att := range m.Attachments {
							if att.Path == "" {
								continue
							}
							components.GhostButton(p, att.Name, icons.paperclip, p.TextSecondary, false).Key(fmt.Sprintf("archive-file-%d", j)).Tooltip(att.Path).OnClick(func() { a.revealLocalFile(att.Path) })
						}
					}
					components.Divider(p)
					a.renderArchiveActions(p, th)
				})
			})
			components.SecondaryButton(p, a.t("newWorktree.openChat"), icons.chatIcon).Key("archive-open").OnClick(func() { a.selectThread(id); b.open.Set(false); b.selected.Set(""); a.Sync() })
		})
	})
}

func (a *App) renderArchiveActions(p components.Palette, th *Thread) {
	copyValue := func(key, label, value string) {
		if value == "" {
			return
		}
		components.GhostButton(p, label, icons.copyIcon, p.TextSecondary, false).Key("archive-copy-" + key).Tooltip(value).OnClick(func() { a.writeClipboardText(value); a.toast(a.t("common.copied")) })
	}
	copyValue("id", "Cove ID", th.ID)
	copyValue("agent", providerDisplayName(th.Provider)+" ID", th.SessionID)
	for i, old := range th.PreviousSessions {
		if old.SessionID == th.SessionID && old.Provider == string(th.Provider) {
			continue
		}
		copyValue(fmt.Sprint(i), fmt.Sprintf("%s ID · %d", providerDisplayName(Provider(old.Provider)), i+1), old.SessionID)
	}
	copyValue("instructions", a.t("archive.copy"), a.tf("archive.instruction", map[string]any{"id": th.ID, "folder": archiveDir(th)}))
	ui.Text(a.t("archive.warning")).Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(p.TextMuted))
	ui.Row().Style(s.Wrap(true), s.Gap(5)).Children(func() {
		for _, format := range []string{"Markdown", "JSON"} {
			components.GhostButton(p, format, icons.download, p.TextSecondary, false).Key("archive-export-" + format).OnClick(func() { a.exportArchive(th, format == "JSON") })
		}
	})
	ui.Text(a.t("archive.continue")).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Width(s.Fill))
	for _, option := range a.selectableAgents() {
		provider := option.Provider
		if !a.canSelectAgent(provider) {
			continue
		}
		components.GhostButton(p, providerDisplayName(provider), icons.arrowRight, p.Text, false).Key("archive-draft-" + string(provider)).OnClick(func() { a.continueArchive(th, provider) })
	}
}
