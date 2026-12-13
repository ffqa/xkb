package rsi

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xpier/xkb/internal/config"
	"github.com/xpier/xkb/internal/reviewer"
	"github.com/xpier/xkb/internal/store"
)

func testManager(t *testing.T) (*Manager, *store.Store, *config.Config) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "xkb.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := &config.Config{RSIEnabled: true, RSIMaxExperiences: 3, RSIMaxSkills: 1, RSITokenBudget: 1500,
		SmallExecAgent: config.AgentModel{Agent: "opencode"}, LargeExecAgent: config.AgentModel{Agent: "devin", Model: "swe-2-high"}}
	rev := reviewer.New(0)
	m := New(st, nil, rev, cfg)
	m.Log = func(string, ...any) {}
	return m, st, cfg
}

func TestBuildPromptOnlyActiveAndBudgeted(t *testing.T) {
	m, st, cfg := testManager(t)
	ctx := context.Background()
	if _, err := st.CreateExperience(ctx, &store.Experience{ProjectPath: "/p", Signature: "candidate-only", Fix: "x", Tags: []string{"P2"}}); err != nil {
		t.Fatal(err)
	}
	active, _ := st.CreateExperience(ctx, &store.Experience{ProjectPath: "/p", Signature: "nil-map", RootCause: "map nil", Fix: "make map", Tags: []string{"internal"}})
	if err := st.SetExperienceStatus(ctx, active.ID, store.LearningActive); err != nil {
		t.Fatal(err)
	}
	skill, _ := st.CreateSkill(ctx, &store.Skill{ProjectPath: "/p", Name: "add-route", Trigger: "new route", Body: "register handler", Tags: []string{"internal"}})
	if err := st.SetSkillStatus(ctx, skill.ID, store.LearningActive); err != nil {
		t.Fatal(err)
	}
	card := &store.Card{ID: "xkb-1", ProjectPath: "/p", Priority: "P2", Size: "small", Touches: []string{"internal/"}}
	base := "BASE"
	prompt, refs := m.BuildPrompt(ctx, card, base)
	if !strings.HasPrefix(prompt, base) || !strings.Contains(prompt, "nil-map") || !strings.Contains(prompt, "add-route") {
		t.Fatalf("prompt: %s", prompt)
	}
	if strings.Contains(prompt, "candidate-only") {
		t.Fatalf("candidate leaked: %s", prompt)
	}
	if len(refs) != 2 || refs[0].RefID != active.ID || refs[1].RefID != skill.ID {
		t.Fatalf("refs: %+v", refs)
	}
	if got, _ := m.BuildPrompt(ctx, card, base); len(got) < len(base) {
		t.Fatal("prompt lost base")
	}
	cfg.RSITokenBudget = 20
	short, _ := m.BuildPrompt(ctx, card, base)
	if len([]rune(short)) > len(base)+80 {
		t.Fatalf("budget ignored: %q", short)
	}
}

func TestRetrospectWritesCandidatesOnce(t *testing.T) {
	m, st, _ := testManager(t)
	ctx := context.Background()
	card, err := st.CreateCard(ctx, &store.Card{ProjectPath: "/p", Title: "card", Status: store.StatusDone, XIssueRunID: 7, ExecAgent: "devin"})
	if err != nil {
		t.Fatal(err)
	}
	m.Reviewer.Exec = func(context.Context, string, []string, string, ...string) (string, error) {
		return `{"experiences":[{"signature":"nil-map","outcome":"failure","root_cause":"map nil","fix":"make map","tags":["internal"],"confidence":0.8}],"skills":[{"name":"add-route","trigger":"route","body":"register","confidence":0.7}]}`, nil
	}
	if err := m.Retrospect(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	exps, _ := st.ListExperiences(ctx, store.LearningFilter{})
	skills, _ := st.ListSkills(ctx, store.LearningFilter{})
	if len(exps) != 1 || exps[0].Status != store.LearningCandidate || len(exps[0].Evidence) != 2 {
		t.Fatalf("experiences: %+v", exps)
	}
	if len(skills) != 1 || skills[0].Status != store.LearningCandidate {
		t.Fatalf("skills: %+v", skills)
	}
	// Second pass is a no-op (retrospective marker).
	if err := m.Retrospect(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	if exps, _ := st.ListExperiences(ctx, store.LearningFilter{}); len(exps) != 1 {
		t.Fatalf("duplicate experiences: %+v", exps)
	}
}

func TestRetrospectRejectsInvalidJSON(t *testing.T) {
	m, st, _ := testManager(t)
	ctx := context.Background()
	card, _ := st.CreateCard(ctx, &store.Card{ProjectPath: "/p", Title: "card", Status: store.StatusBlocked})
	m.Reviewer.Exec = func(context.Context, string, []string, string, ...string) (string, error) {
		return "not json", nil
	}
	if err := m.Retrospect(ctx, card.ID); err == nil {
		t.Fatal("expected parse error")
	}
	if exps, _ := st.ListExperiences(ctx, store.LearningFilter{}); len(exps) != 0 {
		t.Fatalf("unexpected rows: %+v", exps)
	}
}

func TestRecordOutcomePromotes(t *testing.T) {
	m, st, _ := testManager(t)
	ctx := context.Background()
	e, _ := st.CreateExperience(ctx, &store.Experience{ProjectPath: "/p", Signature: "s", Fix: "f"})
	if err := st.RecordInjection(ctx, "xkb-1", "experience", e.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := m.RecordOutcome(ctx, "xkb-1", true); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := st.GetExperience(ctx, e.ID)
	if got.Status != store.LearningActive || got.Successes != 2 {
		t.Fatalf("outcome: %+v", got)
	}
}

func TestTeacherIsHeterogeneous(t *testing.T) {
	m, _, _ := testManager(t)
	if got := m.TeacherAgent("devin").Agent; got == "devin" {
		t.Fatalf("teacher for devin: %s", got)
	}
	if got := m.TeacherAgent("opencode").Agent; got != "devin" {
		t.Fatalf("teacher for opencode: %s", got)
	}
}

func TestRetrospectAcceptsArchived(t *testing.T) {
	m, st, _ := testManager(t)
	ctx := context.Background()
	card, err := st.CreateCard(ctx, &store.Card{ProjectPath: "/p", Title: "card", Status: store.StatusArchived})
	if err != nil {
		t.Fatal(err)
	}
	m.Reviewer.Exec = func(context.Context, string, []string, string, ...string) (string, error) {
		return `{"experiences":[{"signature":"s","outcome":"success","fix":"f","confidence":0.5}],"skills":[]}`, nil
	}
	if err := m.Retrospect(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	if exps, _ := st.ListExperiences(ctx, store.LearningFilter{}); len(exps) != 1 {
		t.Fatalf("experiences: %+v", exps)
	}
}
