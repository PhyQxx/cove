package coveui

import (
	"cove/internal/agent"
	"cove/internal/bots"
	"os"
	"path/filepath"
	"testing"
)

func TestBotsTaskBoardNavigation(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			a, tt := newHeadlessApp(theme == "dark", "zh-Hans")
			defer a.Close()
			a.DisableLiveTerminal()
			m, err := bots.NewManager(t.TempDir(), bots.NewMemorySecretStore())
			if err != nil {
				t.Fatal(err)
			}
			a.InitBotsManager(m)
			var ids []string
			for _, name := range []string{"星允助手", "全局巡检", "收工审查"} {
				b, err := m.CreateBot(bots.CreateBotInput{Name: name, Provider: "codex"})
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, b.ID)
			}
			g, err := m.CreateGroup("星允产品", ids[:2], "mention")
			if err != nil {
				t.Fatal(err)
			}
			a.setActivePage("bots")
			a.openBotGroup(g.ID)
			tt.Frame()
			click := func(label string) {
				t.Helper()
				if err := tt.Click(a.t("bots.board." + label)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			key := a.botRunKey(botViewGroup, g.ID+":"+ids[0])
			runID := a.bots.runs.setTask(key, nil, "核对快速回答的模型支持")
			a.bots.runs.setPlan(key, runID, []agent.PlanStep{{Status: "done"}, {Status: "in_progress"}})
			a.bots.runs.setActivity(key, "go test ./...")
			a.markBots()
			click("title")
			if a.bots.boardScope != "group" || !tt.HasText("核对快速回答的模型支持") {
				t.Fatalf("group board: %q", tt.Texts())
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "bots-board-"+theme+".png"), tt.Image())
			}
			click("global")
			if a.bots.boardScope != "global" {
				t.Fatal("missing global board")
			}
			click("title")
			if a.bots.boardScope != "bot" {
				t.Fatal("missing bot board")
			}
			click("chat")
			if a.bots.boardScope != "" {
				t.Fatal("did not return to chat")
			}
		})
	}
}
