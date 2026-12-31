package coveui

import (
	"slices"
	"strconv"
	"strings"

	"cove/internal/bots"
	"cove/internal/components"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) boardButton(p components.Palette, scope, id string) {
	label := a.t("bots.board.title")
	if scope == "global" {
		label = a.t("bots.board.global")
	}
	components.SecondaryButton(p, label, nil).Key("open-board-" + scope + id).OnClick(func() {
		st := a.ensureBotsState()
		st.boardScope, st.boardID = scope, id
		a.markBots()
	})
}

func (a *App) renderBotsTaskBoard(p components.Palette, m *bots.Manager) {
	st := a.ensureBotsState()
	scope, id := st.boardScope, st.boardID
	ui.ScrollView().Key("board-scroll-"+scope+id).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(16)).Children(func() {
		ui.Dynamic(func() {
			a.sig.botsRev.Get()
			group := m.GroupByID(id)
			title := a.t("bots.board.global")
			if scope == "group" && group != nil {
				title = "# " + group.Name + " · " + a.t("bots.board.title")
			}
			if scope == "bot" {
				if b := m.BotByID(id); b != nil {
					title = b.Name + " · " + a.t("bots.board.title")
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Padding(0, 0, 16, 0)).Children(func() {
				ui.Text(title).Style(s.FontSize(16), s.TextColor(p.Text))
				components.SecondaryButton(p, a.t("bots.board.chat"), nil).Key("board-return").OnClick(func() {
					if scope == "group" {
						a.openBotGroup(id)
					} else if scope == "bot" {
						chat := ""
						if st.activeBotID == id {
							chat = st.activeChat
						}
						a.openBotChat(id, chat)
					} else {
						st.boardScope = ""
						a.markBots()
					}
				})
			})
			for _, b := range m.Bots() {
				if scope == "bot" && b.ID != id || scope == "group" && (group == nil || !slices.Contains(group.MemberBotIDs, b.ID)) {
					continue
				}
				ui.Column().Key("board-member-"+b.ID).Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.BorderSubtle)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						a.renderBotAvatar(p, b.Avatar, 24, nil)
						ui.Text(b.Name).Style(s.FontSize(14), s.TextColor(p.Text))
						components.Badge(p.SurfaceMuted, p.TextSecondary, b.Provider)
						if scope != "bot" {
							a.boardButton(p, "bot", b.ID)
						}
					})
					tasks := a.botBoardTasks(b, m, scope, id)
					count := len(tasks)
					if scope == "global" && count > 1 && !st.boardExpanded[b.ID] {
						tasks = tasks[:1]
					}
					for index, task := range tasks {
						if scope == "bot" && task.originLabel != "" && (index == 0 || tasks[index-1].originID != task.originID) {
							ui.Text(task.originLabel).Key("board-origin-"+task.originID).Style(s.FontSize(12), s.TextColor(p.TextSecondary), s.Padding(8, 0, 0, 0))
						}
						a.renderBotBoardTask(p, task)
					}
					if scope == "global" && count > 1 {
						label := "+" + strconv.Itoa(count-1)
						if st.boardExpanded[b.ID] {
							label = a.t("bots.worklog.collapse")
						}
						components.SecondaryButton(p, label, nil).Key("board-expand-" + b.ID).OnClick(func() {
							if st.boardExpanded == nil {
								st.boardExpanded = map[string]bool{}
							}
							st.boardExpanded[b.ID] = !st.boardExpanded[b.ID]
							a.markBots()
						})
					}
					for _, it := range b.Items {
						if it.Status != bots.ItemNeedsYou {
							continue
						}
						if scope == "group" && !slices.ContainsFunc(group.Messages, func(msg bots.BotMessage) bool { return msg.ItemRef == it.ID }) {
							continue
						}
						count++
						ui.Column().Key("board-item-" + it.ID).Children(func() {
							if st.boardDecision == nil {
								st.boardDecision = map[string]*ui.Signal[string]{}
							}
							draft := st.boardDecision[it.ID]
							if draft == nil {
								draft = ui.NewSignal("")
								st.boardDecision[it.ID] = draft
							}
							a.renderBotItemCardWithDraft(p, b, it, draft)
						})
					}
					if count == 0 {
						ui.Text(a.t("bots.board.empty")).Style(s.FontSize(12), s.TextColor(p.TextMuted))
					}
				})
			}
		})
	})
}

type botBoardTask struct {
	originID, originLabel string
	key, title, status    string
	act                   botRunActivity
	live                  bool
	open                  func()
}

func (a *App) renderBotBoardTask(p components.Palette, task botBoardTask) {
	components.Inset(p).Key("board-task-" + task.key).Style(s.Padding(10, 12)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(task.title).Style(s.MinWidth(0), s.Grow(1), s.SingleLine(true), s.FontSize(13), s.TextColor(p.Text))
			components.SecondaryButton(p, a.t("bots.board.chat"), nil).Key("board-link-" + task.key).OnClick(task.open)
		})
		if task.live {
			a.renderBotRunningSub(p, task.act)
			if task.act.total > 0 {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(a.tf("chat.planProgress", map[string]any{"done": task.act.done, "total": task.act.total})).Style(s.FontSize(11), s.TextColor(p.TextSecondary))
					ui.Box().Style(s.Width(100), s.Height(3), s.Radius(3), s.Background(p.Border)).Children(func() {
						if task.act.done > 0 {
							ui.Box().Style(s.Width(100*float32(task.act.done)/float32(task.act.total)), s.Height(3), s.Background(p.Success))
						}
					})
				})
			}
		} else {
			ui.Text(task.status).Style(s.FontSize(12), s.TextColor(p.TextSecondary))
		}
	})
}

func (a *App) botBoardTasks(b *bots.Bot, m *bots.Manager, scope, id string) []botBoardTask {
	var tasks []botBoardTask
	var originID, originLabel string
	row := func(key, title, status string, act botRunActivity, live bool, open func()) {
		if live && strings.TrimSpace(act.title) != "" {
			title = strings.TrimSpace(act.title)
		}
		tasks = append(tasks, botBoardTask{key: key, title: title, status: status, act: act, live: live, open: open, originID: originID, originLabel: originLabel})
	}
	queued := func(key string, open func()) {
		for _, q := range a.botQueue(key) {
			row(key+":"+q.ID, q.Text, a.t("settings.agents.updateQueued"), botRunActivity{}, false, open)
		}
	}
	for _, g := range m.Groups() {
		if scope == "group" && g.ID != id || !slices.Contains(g.MemberBotIDs, b.ID) {
			continue
		}
		originID, originLabel = "grp:"+g.ID, "# "+g.Name
		key := a.botRunKey(botViewGroup, g.ID+":"+b.ID)
		for _, q := range a.botQueue(a.botRunKey(botViewGroup, g.ID)) {
			if slices.ContainsFunc(m.ResolveGroupResponders(g.ID, q.Text), func(bot *bots.Bot) bool { return bot.ID == b.ID }) {
				row(key+":"+q.ID, q.Text, a.t("settings.agents.updateQueued"), botRunActivity{}, false, func() { a.openBotGroup(g.ID) })
			}
		}
		if a.isBotRunActive(key) {
			act, _ := a.botRunActivitySnapshot(key)
			row(key, "# "+g.Name, "", act, true, func() { a.openBotGroup(g.ID) })
		}
	}
	if scope != "group" {
		chatNames := map[string]string{}
		for _, ch := range b.Chats {
			originID, originLabel = ch.ID, a.botChatTitleLabel(ch.Title)
			chatNames[ch.ID] = originLabel
			key := a.botRunKey(botViewChat, b.ID+":"+ch.ID)
			queued(key, func() { a.openBotChat(b.ID, ch.ID) })
			if a.isBotRunActive(key) {
				act, _ := a.botRunActivitySnapshot(key)
				title := a.botChatTitleLabel(ch.Title)
				for i := len(ch.Messages) - 1; i >= 0; i-- {
					msg := ch.Messages[i]
					if msg.Kind == "user" && strings.TrimSpace(msg.Text) != "" {
						title = msg.Text
						break
					}
				}
				row(key, title, "", act, true, func() { a.openBotChat(b.ID, ch.ID) })
			}
		}
		for _, w := range b.Workers {
			if w.Status == "superseded" {
				continue
			}
			originID, originLabel = w.ChatID, chatNames[w.ChatID]
			key := a.botRunKey(botViewWorker, w.ID)
			queued(key, func() { a.openBotWorker(b.ID, w.ID) })
			act, _ := a.botRunActivitySnapshot(key)
			status := map[string]string{"queued": "settings.agents.updateQueued", "running": "status.running", "waiting": "status.waiting", "ready": "status.ready", "error": "chat.toolFailed"}[w.Status]
			label := w.Status
			if status != "" {
				label = a.t(status)
			}
			row(key, a.botWorkerRowLabel(w), label, act, a.isBotRunActive(key), func() { a.openBotWorker(b.ID, w.ID) })
		}
	}
	slices.SortStableFunc(tasks, func(x, y botBoardTask) int {
		if scope == "bot" && x.originID != y.originID {
			return strings.Compare(x.originID, y.originID)
		}
		if x.live == y.live {
			return 0
		}
		if x.live {
			return -1
		}
		return 1
	})
	return tasks
}
