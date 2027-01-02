package coveui

import (
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) renderHistorySummary(p components.Palette, pane *ChatPane, tab *ChatTab) {
	h := tab.history
	prefix := "history-summary-" + pane.ID + "-" + tab.ID + "-"
	model := h.model
	busy := tab.summarizingHistory()
	if h.follow && !busy && h.result == "" {
		a.syncBlankAgent(tab)
		model = summaryModel{tab.NewProvider, tab.NewModelID}
		if model.model == "" {
			model.model = a.defaultModelIDFor(model.provider)
		}
	}
	direct := !h.follow && model.provider == ""
	supported := summaryProvider(model.provider) && a.canSelectAgent(model.provider)
	change := func(m summaryModel, follow bool) {
		h.model, h.follow, h.picking, h.status = m, follow, false, ""
		a.markChat()
	}
	ui.Column().Key(prefix+"panel").Style(s.Width(s.Fill), s.Padding(13, 15), s.Gap(9), s.Radius(components.RadiusPanel),
		s.Background(p.Surface), s.BorderColor(p.Border), s.BorderWidth(1)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.sparkles).Style(s.FontSize(14), s.TextColor(p.TextSecondary))
			ui.Text(a.t("history.summary.title")).Style(s.FontSize(13), s.FontWeight(components.WeightMedium), s.TextColor(p.Text))
			ui.Box().Style(s.Grow(1))
			switch {
			case busy:
				components.SecondaryButton(p, a.t("common.cancel"), nil).Key(prefix + "cancel").OnClick(func() {
					tab.cancelHistorySummary()
					a.markChat()
				})
			case h.result != "":
				key := prefix + "restore"
				label := a.t("history.summary.restore")
				if a.isConfirmArmed(key) {
					label = a.t("history.summary.overwrite")
				}
				components.SecondaryButton(p, label, icons.refresh).Key(key).OnClick(func() {
					before, suffix := historyParts(tab.ensureNewPromptSig().Peek())
					if before == "" {
						h.status = "history.summary.edited"
						a.markChat()
						return
					}
					if before != h.result && !a.isConfirmArmed(key) {
						a.armConfirm(key)
						return
					}
					tab.replaceHistory(h.original + suffix)
					h.original, h.result, h.status = "", "", ""
					a.clearConfirm(key)
				})
			case !direct && !h.picking:
				components.SecondaryButton(p, a.t("history.summary.generate"), nil).Key(prefix + "generate").Disabled(!supported || h.picking).OnClick(func() {
					a.startHistorySummary(tab, model)
				})
			}
		})
		if !busy && h.result == "" {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
				components.GhostButton(p, a.t("history.summary.direct"), nil, p.TextSecondary, direct && !h.picking).Key(prefix + "direct").OnClick(func() { change(summaryModel{}, false) })
				components.GhostButton(p, a.t("history.summary.follow"), nil, p.TextSecondary, h.follow && !h.picking).Key(prefix + "follow").OnClick(func() { change(summaryModel{}, true) })
				components.GhostButton(p, a.t("history.summary.choose")+" ▾", nil, p.TextSecondary, h.picking || !h.follow && !direct).Key(prefix + "choose").OnClick(func() {
					h.picking = !h.picking
					a.markChat()
				})
			})
			if h.picking {
				a.renderSummaryChoices(p, prefix, func(m summaryModel) { change(m, false) })
				return
			}
		}
		hint := h.status
		label := ""
		if !direct {
			name, _ := a.modelDisplayLabel(model.provider, model.model, "")
			label = providerDisplayName(model.provider) + " · " + name + " · "
		}
		switch {
		case busy:
			hint = "history.summary.busy"
		case hint != "":
		case direct:
			hint = "history.summary.noModel"
		case !supported:
			hint = "history.summary.unsupported"
		default:
			hint = "history.summary.external"
		}
		color := p.TextSecondary
		if hint == "history.summary.failed" || hint == "history.summary.edited" || hint == "history.summary.unsupported" {
			color = p.Warning
		}
		ui.Text(label+a.t(hint)).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(color))
	})
}

func (a *App) renderSummaryChoices(p components.Palette, prefix string, selectModel func(summaryModel)) {
	ui.ScrollView().Key(prefix+"choices").Style(s.Width(s.Fill), s.MaxHeight(150)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			count := 0
			for _, option := range a.selectableAgents() {
				provider := option.Provider
				if !summaryProvider(provider) {
					continue
				}
				for _, m := range a.modelsForProvider(provider) {
					if m.ID == "" {
						continue
					}
					name, _ := a.modelChoiceLabel(m)
					label := providerDisplayName(provider) + " · " + name
					components.GhostButton(p, label, nil, p.TextSecondary, false).Key(prefix + string(provider) + "-" + m.ID).OnClick(func() {
						selectModel(summaryModel{provider, m.ID})
					})
					count++
				}
			}
			if count == 0 {
				ui.Text(a.t("history.summary.unsupported")).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(p.TextSecondary))
			}
		})
	})
}
