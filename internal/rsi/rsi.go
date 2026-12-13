// Package rsi implements xkb's recursive self-improvement loop: a read-only
// Teacher distills card trajectories into experiences/skills, the store ranks
// them, and the scheduler injects active entries into the next prompt.
package rsi

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/xpier/xkb/internal/config"
	"github.com/xpier/xkb/internal/reviewer"
	"github.com/xpier/xkb/internal/store"
	"github.com/xpier/xkb/internal/xissue"
)

// Manager wires the Teacher, the learning store, and prompt injection.
type Manager struct {
	Store    *store.Store
	Client   *xissue.Client
	Reviewer *reviewer.Reviewer
	Config   *config.Config
	Log      func(format string, args ...any)

	mu       sync.Mutex
	retroing map[string]bool
}

// New builds a Manager; nil client disables run-event summaries.
func New(st *store.Store, client *xissue.Client, rev *reviewer.Reviewer, cfg *config.Config) *Manager {
	return &Manager{Store: st, Client: client, Reviewer: rev, Config: cfg, retroing: map[string]bool{}}
}

func (m *Manager) logf(format string, args ...any) {
	if m.Log != nil {
		m.Log(format, args...)
	} else {
		log.Printf("rsi: "+format, args...)
	}
}

func (m *Manager) enabled() bool {
	return m.Config != nil && m.Config.RSIEnabled
}

// TeacherAgent picks an agent different from the coder.
func (m *Manager) TeacherAgent(coderAgent string) config.AgentModel {
	if m.Config == nil {
		return config.AgentModel{Agent: "devin"}
	}
	teacher := m.Config.SmallExecAgent
	if strings.EqualFold(coderAgent, "devin") {
		teacher = m.Config.LargeExecAgent
	} else {
		teacher = m.Config.LargeExecAgent
	}
	if strings.EqualFold(teacher.Agent, coderAgent) {
		teacher = m.Config.SmallExecAgent
	}
	if strings.EqualFold(teacher.Agent, coderAgent) {
		// Configs collapsed to one agent: fall back to the documented pair.
		if strings.EqualFold(coderAgent, "devin") {
			teacher = config.AgentModel{Agent: "omp"}
		} else {
			teacher = config.AgentModel{Agent: "devin", Model: "swe-2-high"}
		}
	}
	return teacher
}

// StartRetro runs one retrospective in the background, deduplicated per card.
func (m *Manager) StartRetro(cardID string) {
	if m == nil || !m.enabled() || cardID == "" {
		return
	}
	m.mu.Lock()
	if m.retroing[cardID] {
		m.mu.Unlock()
		return
	}
	m.retroing[cardID] = true
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.retroing, cardID)
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := m.Retrospect(ctx, cardID); err != nil {
			m.logf("retrospect %s: %v", cardID, err)
		}
	}()
}

// Retrospect distills one finished card into candidate experiences/skills.
func (m *Manager) Retrospect(ctx context.Context, cardID string) error {
	if m == nil || !m.enabled() {
		return nil
	}
	card, err := m.Store.GetCard(ctx, cardID)
	if err != nil {
		return err
	}
	if card.Status != store.StatusDone && card.Status != store.StatusBlocked && card.Status != store.StatusArchived {
		return nil
	}
	if ok, _ := m.Store.HasRetrospective(ctx, card.ID); ok {
		return nil
	}
	reviews, err := m.Store.ListReviewRuns(ctx, card.ID)
	if err != nil {
		return err
	}
	events := m.eventSummary(ctx, card.XIssueRunID)
	teacher := m.TeacherAgent(card.ExecAgent)
	prompt := buildRetroPrompt(card, reviews, events)
	out, err := m.Reviewer.RunJSON(ctx, teacher, prompt)
	if err != nil {
		return err
	}
	added, err := m.storeCandidates(ctx, card, out)
	if err != nil {
		return err
	}
	if err := m.Store.RecordRetrospective(ctx, card.ID); err != nil {
		return err
	}
	m.logf("card %s retrospective: %d experience(s), %d skill(s)", card.ID, added[0], added[1])
	return nil
}

// storeCandidates validates the Teacher JSON and writes candidate rows.
func (m *Manager) storeCandidates(ctx context.Context, card *store.Card, out string) ([2]int, error) {
	var added [2]int
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	if start < 0 || end <= start {
		return added, fmt.Errorf("no JSON object in teacher output")
	}
	var parsed struct {
		Experiences []struct {
			Signature  string   `json:"signature"`
			Outcome    string   `json:"outcome"`
			RootCause  string   `json:"root_cause"`
			Fix        string   `json:"fix"`
			Tags       []string `json:"tags"`
			Confidence float64  `json:"confidence"`
		} `json:"experiences"`
		Skills []struct {
			Name       string   `json:"name"`
			Trigger    string   `json:"trigger"`
			Body       string   `json:"body"`
			Tags       []string `json:"tags"`
			Confidence float64  `json:"confidence"`
		} `json:"skills"`
	}
	if err := json.Unmarshal([]byte(out[start:end+1]), &parsed); err != nil {
		return added, fmt.Errorf("decode teacher JSON: %w", err)
	}
	maxExp, maxSkill := 3, 1
	if m.Config != nil {
		if m.Config.RSIMaxExperiences > 0 {
			maxExp = m.Config.RSIMaxExperiences
		}
		if m.Config.RSIMaxSkills > 0 {
			maxSkill = m.Config.RSIMaxSkills
		}
	}
	evidence := []string{card.ID}
	if card.XIssueRunID > 0 {
		evidence = append(evidence, fmt.Sprintf("run:%d", card.XIssueRunID))
	}
	for i, c := range parsed.Experiences {
		if i >= maxExp {
			break
		}
		if strings.TrimSpace(c.Signature) == "" {
			continue
		}
		outcome := strings.ToLower(c.Outcome)
		if outcome != "success" && outcome != "failure" {
			continue
		}
		if outcome == "failure" && (strings.TrimSpace(c.RootCause) == "" || strings.TrimSpace(c.Fix) == "") {
			continue
		}
		if _, err := m.Store.CreateExperience(ctx, &store.Experience{
			ProjectPath: card.ProjectPath, Signature: c.Signature, Outcome: outcome,
			RootCause: c.RootCause, Fix: c.Fix, Tags: c.Tags, Evidence: evidence,
			Confidence: clamp01(c.Confidence),
		}); err != nil {
			return added, err
		}
		added[0]++
	}
	for i, c := range parsed.Skills {
		if i >= maxSkill {
			break
		}
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Body) == "" {
			continue
		}
		if _, err := m.Store.CreateSkill(ctx, &store.Skill{
			ProjectPath: card.ProjectPath, Name: c.Name, Trigger: c.Trigger, Body: c.Body,
			Tags: c.Tags, Evidence: evidence, Confidence: clamp01(c.Confidence),
		}); err != nil {
			return added, err
		}
		added[1]++
	}
	return added, nil
}

func clamp01(v float64) float64 {
	if v <= 0 || v > 1 {
		return 0.5
	}
	return v
}

func buildRetroPrompt(card *store.Card, reviews []*store.ReviewRun, events string) string {
	var b strings.Builder
	b.WriteString("你是只读经验提炼官。禁止调用任何工具（read/grep/exec/edit/write 等），不要检查工作区，禁止修改文件。只根据给出的材料输出一个 JSON 对象，不要代码块或解释：\n")
	b.WriteString(`{"experiences":[{"signature":"可复用条件签名","outcome":"success|failure","root_cause":"","fix":"","tags":["项目/模块/优先级"],"confidence":0.6}],"skills":[{"name":"唯一短名","trigger":"何时使用","body":"具体步骤","tags":[],"confidence":0.5}]}`)
	b.WriteString("\n规则：只提炼跨任务可复用的内容；failure 必须有 root_cause 和 fix；不确定就不输出；每类最多 3 条/1 条。验证命令仅供参考，禁止执行。\n")
	fmt.Fprintf(&b, "卡片: %s %s\n目标: %s\n禁区: %s\n验收: %s\n状态: %s\n重试: %d\n最后错误: %s\n",
		card.ID, card.Title, card.Goal, card.OutOfScope, card.Acceptance, card.Status, card.RetryCount, card.LastError)
	b.WriteString("审查记录:\n")
	for _, rr := range reviews {
		fmt.Fprintf(&b, "- %s %s %s %s\n", rr.Stage, rr.Verdict, rr.Reviewer, rr.FindingsJSON)
	}
	if events != "" {
		b.WriteString("Agent 事件摘要:\n" + events + "\n")
	}
	return b.String()
}

func (m *Manager) eventSummary(ctx context.Context, runID int64) string {
	if m.Client == nil || runID == 0 {
		return ""
	}
	events, err := m.Client.RunEvents(ctx, runID)
	if err != nil {
		return ""
	}
	if len(events) > 30 {
		events = events[len(events)-30:]
	}
	var b strings.Builder
	for _, ev := range events {
		line := fmt.Sprintf("%s %s", ev.Type, summarize(ev.Data, 120))
		b.WriteString(line + "\n")
	}
	if s := b.String(); len(s) <= 1500 {
		return s
	}
	return b.String()[:1500]
}

func summarize(data json.RawMessage, n int) string {
	var m map[string]any
	if json.Unmarshal(data, &m) == nil {
		for _, key := range []string{"text", "message", "command", "title", "status"} {
			if v, ok := m[key].(string); ok && v != "" {
				v = strings.ReplaceAll(strings.ReplaceAll(v, "\n", " "), "\r", " ")
				if len([]rune(v)) > n {
					return string([]rune(v)[:n]) + "…"
				}
				return v
			}
		}
	}
	s := string(data)
	if len([]rune(s)) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}

// BuildPrompt appends relevant active experiences/skills to the base prompt
// within the configured character budget.
func (m *Manager) BuildPrompt(ctx context.Context, card *store.Card, base string) (string, []store.Injection) {
	if m == nil || !m.enabled() || card == nil {
		return base, nil
	}
	budget := 1500
	maxExp, maxSkill := 3, 1
	if m.Config != nil {
		if m.Config.RSITokenBudget > 0 {
			budget = m.Config.RSITokenBudget
		}
		if m.Config.RSIMaxExperiences > 0 {
			maxExp = m.Config.RSIMaxExperiences
		}
		if m.Config.RSIMaxSkills > 0 {
			maxSkill = m.Config.RSIMaxSkills
		}
	}
	tags := tagsFor(card)
	exps, err := m.Store.RelevantExperiences(ctx, card.ProjectPath, tags, maxExp)
	if err != nil {
		return base, nil
	}
	skills, err := m.Store.RelevantSkills(ctx, card.ProjectPath, tags, maxSkill)
	if err != nil {
		return base, nil
	}
	var b strings.Builder
	var refs []store.Injection
	used := 0
	if len(exps) > 0 {
		b.WriteString("\n[历史经验]（与卡片冲突时以卡片为准）\n")
		used += len(b.String())
	}
	for _, e := range exps {
		line := fmt.Sprintf("- 经验#%d: %s | 原因: %s | 修复: %s\n", e.ID, e.Signature, e.RootCause, e.Fix)
		if used+len([]rune(line)) > budget {
			break
		}
		b.WriteString(line)
		used += len([]rune(line))
		refs = append(refs, store.Injection{CardID: card.ID, Kind: "experience", RefID: e.ID})
	}
	if len(skills) > 0 {
		b.WriteString("[可复用技能]\n")
		used += 14
	}
	for _, k := range skills {
		line := fmt.Sprintf("- 技能#%d %s: 触发 %s\n  %s\n", k.ID, k.Name, k.Trigger, k.Body)
		if used+len([]rune(line)) > budget {
			break
		}
		b.WriteString(line)
		used += len([]rune(line))
		refs = append(refs, store.Injection{CardID: card.ID, Kind: "skill", RefID: k.ID})
	}
	if used == 0 {
		return base, nil
	}
	return base + b.String(), refs
}

func tagsFor(card *store.Card) []string {
	tags := []string{card.Priority, card.Size}
	for _, t := range card.Touches {
		t = strings.Trim(strings.TrimSpace(t), "/")
		if t == "" {
			continue
		}
		parts := strings.Split(t, "/")
		for i := 1; i <= len(parts); i++ {
			tags = append(tags, strings.Join(parts[:i], "/"))
		}
	}
	return tags
}

// RecordInjections persists the memories/skills used by a card.
func (m *Manager) RecordInjections(ctx context.Context, cardID string, refs []store.Injection) {
	if m == nil || !m.enabled() {
		return
	}
	for _, ref := range refs {
		if err := m.Store.RecordInjection(ctx, cardID, ref.Kind, ref.RefID); err != nil {
			m.logf("record injection %s/%d: %v", ref.Kind, ref.RefID, err)
		}
	}
}

// RecordOutcome updates stats for the memories/skills injected into a card.
func (m *Manager) RecordOutcome(ctx context.Context, cardID string, success bool) error {
	if m == nil || !m.enabled() {
		return nil
	}
	injs, err := m.Store.ListInjections(ctx, cardID)
	if err != nil {
		return err
	}
	for _, inj := range injs {
		switch inj.Kind {
		case "experience":
			err = m.Store.RecordExperienceUse(ctx, inj.RefID, success)
		case "skill":
			err = m.Store.RecordSkillUse(ctx, inj.RefID, success)
		}
		if err != nil {
			m.logf("record outcome %s#%d: %v", inj.Kind, inj.RefID, err)
		}
	}
	return nil
}
