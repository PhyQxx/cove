package coveui

import (
	"cove/internal/agent"
	"cove/internal/components"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// botQuotaResumeContext identifies the bot turn a streaming run belongs to so
// a usage-limit failure can offer one automatic resume. Group replies carry a
// zero value and never offer one.
type botQuotaResumeContext struct {
	kind     botViewKind
	botID    string
	targetID string // Chat or worker ID the failed turn belonged to
	msgID    string
}

// botQuotaResume tracks one failed bot turn whose error means the account hit
// a usage limit that clears on its own. Like Thread.resumeOnQuota, the armed
// request lives only in memory and is never carried through a restart, a
// session switch, or another turn.
type botQuotaResume struct {
	kind      botViewKind
	botID     string
	targetID  string
	msgID     string
	provider  agent.Provider
	sessionID string // Session at failure time; the resume must still match it
	armed     bool
}

// runKeyID builds the bot run key suffix: chat runs are scoped per bot, while
// worker runs are keyed by the worker alone.
func (e *botQuotaResume) runKeyID() string {
	if e.kind == botViewChat {
		return e.botID + ":" + e.targetID
	}
	return e.targetID
}

// botQuotaResumeEligible reports whether a failed turn may offer a quota
// resume: only attended chat and worker turns for agents whose usage Cove can
// read, and only once a session exists to continue.
func botQuotaResumeEligible(kind botViewKind, provider agent.Provider, sessionID string) bool {
	if (kind != botViewChat && kind != botViewWorker) || sessionID == "" {
		return false
	}
	return agent.SupportsQuota(provider)
}

// trackBotQuotaLimited records a quota-limited bot failure so its transcript
// row can offer one automatic resume once the agent's usage recovers.
func (a *App) trackBotQuotaLimited(ctx botQuotaResumeContext, provider agent.Provider, sessionID string) {
	if !botQuotaResumeEligible(ctx.kind, provider, sessionID) {
		return
	}
	st := a.ensureBotsState()
	if st.quotaResumes == nil {
		st.quotaResumes = make(map[string]*botQuotaResume)
	}
	st.quotaResumes[ctx.msgID] = &botQuotaResume{
		kind:      ctx.kind,
		botID:     ctx.botID,
		targetID:  ctx.targetID,
		msgID:     ctx.msgID,
		provider:  provider,
		sessionID: sessionID,
	}
	// The per-agent preference resumes without asking; recovery still needs a
	// usage reading, so tracking turns on together with the armed request.
	if p := Provider(provider); a.quotaAutoResume(p) {
		st.quotaResumes[ctx.msgID].armed = true
		if a.quota.tracked[p] {
			a.refreshQuotaReading(p)
		} else {
			a.setAgentQuotaTracking(p, true)
		}
	}
	a.markBots()
}

// dropBotQuotaResumes discards pending resume offers for a target whose turn
// just started again: the failed turns are superseded.
func (st *botsUIState) dropBotQuotaResumes(kind botViewKind, botID, targetID string) {
	for msgID, e := range st.quotaResumes {
		if e.kind == kind && e.botID == botID && e.targetID == targetID {
			delete(st.quotaResumes, msgID)
		}
	}
}

// disarmBotQuotaResumes keeps failed rows' offers but stops waiting when the
// agent's usage can no longer be read.
func (a *App) disarmBotQuotaResumes(provider agent.Provider) {
	if st := a.bots; st != nil {
		for _, e := range st.quotaResumes {
			if e.provider == provider {
				e.armed = false
			}
		}
	}
}

// botQuotaWaiting reports whether any bot asked to resume once the agent's
// usage recovers, so the poller probes shortly after the exhausted window ends.
func (a *App) botQuotaWaiting(p Provider) bool {
	if st := a.bots; st != nil {
		for _, e := range st.quotaResumes {
			if e.armed && Provider(e.provider) == p {
				return true
			}
		}
	}
	return false
}

// toggleBotQuotaResume arms or cancels one automatic resume for a failed bot
// turn. Recovery is detected through the agent's usage reading, so tracking
// turns on together with the request.
func (a *App) toggleBotQuotaResume(msgID string) {
	st := a.ensureBotsState()
	e := st.quotaResumes[msgID]
	if e == nil {
		return
	}
	e.armed = !e.armed
	p := Provider(e.provider)
	if e.armed {
		if a.quota.tracked[p] {
			a.refreshQuotaReading(p)
		} else {
			a.setAgentQuotaTracking(p, true)
		}
	}
	a.markBots()
}

// resumeBotQuotaLimited re-runs each armed bot turn inside its original
// session once the agent's usage reading shows capacity again. Turns that a
// pause, a session switch, or a newer turn left stale are dropped instead.
func (a *App) resumeBotQuotaLimited(p Provider) {
	st := a.bots
	if st == nil || len(st.quotaResumes) == 0 || a.Runner == nil || st.mgr == nil {
		return
	}
	for msgID, e := range st.quotaResumes {
		if !e.armed || Provider(e.provider) != p {
			continue
		}
		bot := st.mgr.BotByID(e.botID)
		if bot == nil || bot.Paused || Provider(parseBotProvider(bot.Provider)) != p {
			delete(st.quotaResumes, msgID)
			continue
		}
		if st.runs.isRunning(a.botRunKey(e.kind, e.runKeyID())) {
			delete(st.quotaResumes, msgID)
			continue
		}
		session := ""
		if e.kind == botViewChat {
			for _, ch := range bot.Chats {
				if ch.ID == e.targetID {
					session = ch.SessionID
					break
				}
			}
		} else {
			for i := range bot.Workers {
				if bot.Workers[i].ID == e.targetID {
					session = bot.Workers[i].SessionID
					break
				}
			}
		}
		if session == "" || session != e.sessionID {
			delete(st.quotaResumes, msgID)
			continue
		}
		name := bot.Name
		kind, targetID := e.kind, e.targetID
		delete(st.quotaResumes, msgID)
		if kind == botViewChat {
			a.startBotChatTurn(bot, targetID, a.t("quota.continuePrompt"))
		} else {
			a.startBotWorkerTurn(bot, targetID, a.t("quota.continuePrompt"))
		}
		a.toast(a.tf("quota.recoveredToast", map[string]any{"title": name}))
	}
}

// renderBotQuotaResumeRow explains a usage-limit failure under its transcript
// row and offers one automatic resume once the agent's usage recovers.
func (a *App) renderBotQuotaResumeRow(pal components.Palette, msgID string) {
	st := a.ensureBotsState()
	e := st.quotaResumes[msgID]
	if e == nil {
		return
	}
	armed := e.armed
	icon, color, label := icons.alertCircle, pal.Warning, a.t("goal.usageLimited")
	name := "autoResume"
	if armed {
		icon, color, label = icons.refresh, pal.Link, a.t("quota.waiting")
		name = "cancelAutoResume"
	}
	buttonLabel := a.t("goal." + name)
	reset := a.quotaResetLabel(Provider(e.provider))
	ui.Row().Key("bot-quota-"+msgID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Icon(icon).Style(s.FontSize(14), s.TextColor(color), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(components.WeightMedium), s.TextColor(pal.Text), s.SingleLine(true), s.NoShrink(true))
		ui.Text(reset).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.TextColor(pal.TextSecondary))
		components.IconButton(pal, buttonLabel, icons.refresh, armed).Key("bot-quota-" + name + "-" + msgID).Tooltip(buttonLabel).OnClick(func() {
			a.toggleBotQuotaResume(msgID)
		})
	})
}
