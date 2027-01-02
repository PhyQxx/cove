package coveui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// These rules run on user text only. Local names are display hints and never
// replace a saved, imported or agent-assigned title.
var (
	titleNoise     = regexp.MustCompile("(?ims)^\\s*>[^\\n]*|```.*?(?:```|\\z)|https?://\\S+|[a-z]:[\\\\/]\\S+|(?:^|\\s)/\\S+|<[^>\\n]+>|\\b[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\\b")
	titleSensitive = regexp.MustCompile(`(?i)(?:password|secret|api[_ -]?key|token|密码|密钥)\s*[:=：]|bearer\s+|sk-[a-z0-9_-]{10}`)
	titleShift     = regexp.MustCompile(`(?i)^(?:接下来|现在|另外)?[，, ]*(?:换个(?:话题|问题|任务)|新(?:话题|问题|任务|需求)|改为|转到|switch to\b|new (?:topic|task)\b)[\s，,:：]*`)
	titleFiller    = regexp.MustCompile(`(?i)^(?:请问|我想要?|能不能|能否|麻烦你?|帮我|帮忙|请你?|给我|please\b|can you\b|could you\b|[，, ])+`)
	titleVague     = regexp.MustCompile(`(?i)^(?:你好|在吗|收到|好的?|谢谢.*|对的?|行|可以|没问题|开始|继续.*|接着|测试|确认|明白了|为什么|怎么样|还有吗|这个.*|那个.*|再试试|hi|hello|yes|no|ok(?:ay)?|go on|continue|thanks?)$`)
	titleAction    = regexp.MustCompile(`(?i)^(?:修复|排查|检查|解决|优化|设计|开发|搭建|配置|安装|清理|导出|导入|迁移|生成|编写|分析|适配|改造|更新|升级|重构|添加|实现|创建|修改|部署|接入|总结|fix\b|add\b|implement\b|update\b|migrate\b|refactor\b)`)
)

func titleCandidate(text string) (string, bool) {
	// In a continuation draft only the new request is a candidate.
	for _, marker := range []string{"--- Request ---", "【本次要求】"} {
		if i := strings.LastIndex(text, marker); i >= 0 {
			text = text[i+len(marker):]
		}
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "/") {
		return "", false
	}
	if len(text) > 1500 {
		end := 1500
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	if titleSensitive.MatchString(text) {
		return "", false
	}
	text = strings.Trim(strings.Join(strings.Fields(titleNoise.ReplaceAllString(text, " ")), " "), " #*-!！?？。…，,")
	shift := titleShift.MatchString(text)
	text = titleFiller.ReplaceAllString(titleShift.ReplaceAllString(text, ""), "")
	if utf8.RuneCountInString(text) < 3 || titleVague.MatchString(text) {
		return "", false
	}
	return truncateRunes(text, 44), shift || titleAction.MatchString(text)
}

func (a *App) refreshLocalTitle(t *Thread) {
	if t == nil {
		return
	}
	old := t.localTitle
	t.localTitle = ""
	defer func() {
		if t.localTitle != old {
			bumpSig(t.sessionRev)
		}
	}()
	if !a.LocalTitles || t.IsDemo || t.ImportedDir != nil {
		return
	}
	// Recompute from the transcript so restoring or editing a session does not
	// require a separate title database. Bound the work per turn.
	prompts := make([]string, 0, 12)
	first := ""
	for _, m := range t.Messages {
		if m != nil && m.IsUser && m.HandoffFrom == "" && m.HandoffTo == "" && strings.TrimSpace(m.Text) != "" {
			first = m.Text
			break
		}
	}
	// On restore the first visible prompt may be a later turn. A matching
	// saved base still identifies a title originally derived from a prompt.
	if first == "" || (t.Title != "" && t.Title != t.localTitleBase && t.Title != t.Branch && t.Title != promptTitle(first)) {
		return
	}
	// The saved tail can start mid-conversation. Keep only the filtered
	// label of the original prompt, never the full request.
	if t.localTitleBase == "" || t.Title != t.localTitleBase {
		t.firstPromptLabel, _ = titleCandidate(first)
	}
	t.localTitleBase = t.Title
	t.localTitle = t.firstPromptLabel
	for i := len(t.Messages) - 1; i >= 0 && len(prompts) < cap(prompts); i-- {
		m := t.Messages[i]
		if m != nil && m.IsUser && m.HandoffFrom == "" && m.HandoffTo == "" && m.Text != "" {
			prompts = append(prompts, m.Text)
		}
	}
	for _, s := range slices.Backward(prompts) {
		if name, replace := titleCandidate(s); name != "" && (t.localTitle == "" || replace) {
			t.localTitle = name
		}
	}
}

func (t *Thread) creationTime() time.Time {
	if !t.createdAt.IsZero() {
		return t.createdAt
	}
	if len(t.Messages) > 0 && t.Messages[0] != nil && !t.Messages[0].CreatedAt.IsZero() {
		return t.Messages[0].CreatedAt
	}
	return t.StartedAt
}

// Number the entire workspace before searching, pinning or folding rows.
func (a *App) sidebarNumbers() map[*Thread]string {
	type key struct{ repo, title string }
	groups := map[key][]*Thread{}
	for _, th := range a.Threads {
		if th == nil {
			continue
		}
		// A rename can change the prefix on other rows in this workspace.
		trackRev(&th.sessionRev)
		if title := strings.ToLower(strings.TrimSpace(th.displayTitle())); title != "" {
			k := key{th.RepoID, title}
			groups[k] = append(groups[k], th)
		}
	}
	prefix := map[*Thread]string{}
	for _, threads := range groups {
		if len(threads) < 2 {
			continue
		}
		slices.SortFunc(threads, func(a, b *Thread) int {
			if n := a.creationTime().Compare(b.creationTime()); n != 0 {
				return n
			}
			return strings.Compare(a.ID, b.ID)
		})
		for i, th := range threads {
			prefix[th] = fmt.Sprintf("%02d · ", i+1)
		}
	}
	return prefix
}
