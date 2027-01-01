package bots

import (
	"strings"
	"testing"
)

func TestWorkerReportInDispatchChat(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	b, err := mgr.CreateBot(CreateBotInput{Name: "Builder", Provider: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := mgr.CreateChat(b.ID, "Review")
	if err != nil {
		t.Fatal(err)
	}
	w, err := mgr.RegisterWorker(b.ID, BotWorker{ChatID: chat.ID})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mgr.AppendWorkerMessage(b.ID, w.ID, BotMessage{Kind: "assistant", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	update := func(text string, streaming bool) {
		t.Helper()
		err := mgr.UpdateWorkerMessage(b.ID, w.ID, msg.ID, func(m *BotMessage) {
			m.Text, m.Streaming = text, streaming
		}, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	update("Checking", true)
	for _, c := range mgr.BotByID(b.ID).Chats {
		for _, m := range c.Messages {
			if m.WorkerRef == w.ID {
				t.Fatal("reported before completion")
			}
		}
	}
	update("Done", false)
	update("Verified", false)
	other, err := NewManager(dir, NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, c := range other.BotByID(b.ID).Chats {
		for _, m := range c.Messages {
			if m.WorkerRef != w.ID {
				continue
			}
			count++
			if c.ID != chat.ID || !strings.Contains(m.Text, "Verified") {
				t.Fatalf("unexpected report %+v", m)
			}
		}
	}
	if count != 1 {
		t.Fatalf("got %d reports, want one", count)
	}
}
