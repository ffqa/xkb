package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestExperienceLifecycle(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "xkb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	e, err := st.CreateExperience(ctx, &Experience{
		ProjectPath: "/p", Signature: "nil-map-write", Outcome: "failure",
		RootCause: "map not initialized", Fix: "make(map)", Tags: []string{"go", "panic"},
		Evidence: []string{"xkb-1"}, Confidence: 0.7,
	})
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != LearningCandidate || len(e.Tags) != 2 {
		t.Fatalf("experience: %+v", e)
	}
	dup, err := st.CreateExperience(ctx, &Experience{
		ProjectPath: "/p", Signature: "nil-map-write",
		Fix: "initialize before write", Evidence: []string{"xkb-2"}, Confidence: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dup.ID != e.ID || len(dup.Evidence) != 2 || dup.Confidence != 0.9 {
		t.Fatalf("dedupe: %+v", dup)
	}
	list, err := st.ListExperiences(ctx, LearningFilter{ProjectPath: "/p"})
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %+v", err, list)
	}

	for i := 0; i < 2; i++ {
		if err := st.RecordExperienceUse(ctx, e.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	promoted, _ := st.GetExperience(ctx, e.ID)
	if promoted.Status != LearningActive || promoted.Successes != 2 {
		t.Fatalf("promote: %+v", promoted)
	}
	rel, err := st.RelevantExperiences(ctx, "/p", []string{"go"}, 5)
	if err != nil || len(rel) != 1 {
		t.Fatalf("relevant: %v %+v", err, rel)
	}
	if rel, _ := st.RelevantExperiences(ctx, "/p", []string{"rust"}, 5); len(rel) != 0 {
		t.Fatalf("tag filter should drop: %+v", rel)
	}

	retire, _ := st.CreateExperience(ctx, &Experience{ProjectPath: "/p", Signature: "bad", Fix: "x"})
	for i := 0; i < 2; i++ {
		if err := st.RecordExperienceUse(ctx, retire.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := st.GetExperience(ctx, retire.ID)
	if got.Status != LearningRetired {
		t.Fatalf("retire: %+v", got)
	}
	if err := st.SetExperienceStatus(ctx, retire.ID, LearningActive); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteExperience(ctx, retire.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSkillLifecycleAndInjections(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "xkb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	k, err := st.CreateSkill(ctx, &Skill{
		ProjectPath: "/p", Name: "add-route", Trigger: "new HTTP route",
		Body: "register mux handler and test", Tags: []string{"http"}, Confidence: 0.6,
	})
	if err != nil {
		t.Fatal(err)
	}
	if k.Status != LearningCandidate || k.Version != 1 {
		t.Fatalf("skill: %+v", k)
	}
	dup, _ := st.CreateSkill(ctx, &Skill{ProjectPath: "/p", Name: "add-route", Body: "updated"})
	if dup.ID != k.ID || dup.Version != 2 {
		t.Fatalf("dedupe skill: %+v", dup)
	}
	for i := 0; i < 2; i++ {
		if err := st.RecordSkillUse(ctx, k.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	active, _ := st.GetSkill(ctx, k.ID)
	if active.Status != LearningActive {
		t.Fatalf("skill not promoted: %+v", active)
	}

	if err := st.RecordInjection(ctx, "xkb-1", "skill", k.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordInjection(ctx, "xkb-1", "skill", k.ID); err != nil {
		t.Fatal(err)
	}
	injs, _ := st.ListInjections(ctx, "xkb-1")
	if len(injs) != 1 || injs[0].RefID != k.ID {
		t.Fatalf("injections: %+v", injs)
	}
	if ok, _ := st.HasRetrospective(ctx, "xkb-1"); ok {
		t.Fatal("unexpected retrospective")
	}
	if err := st.RecordRetrospective(ctx, "xkb-1"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.HasRetrospective(ctx, "xkb-1"); !ok {
		t.Fatal("retrospective not recorded")
	}
	if _, err := st.CreateCard(ctx, &Card{ProjectPath: "/p", Title: "c"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DeleteCard(ctx, "xkb-001"); err != nil {
		t.Fatal(err)
	}
	if injs, _ := st.ListInjections(ctx, "xkb-1"); len(injs) != 1 {
		t.Fatalf("unrelated injections changed: %+v", injs)
	}
}

func TestTagSubstringMatching(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "xkb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	e, err := st.CreateExperience(ctx, &Experience{
		ProjectPath: "/p", Signature: "tui", Fix: "f", Tags: []string{"xkb/internal/tui/低"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetExperienceStatus(ctx, e.ID, LearningActive); err != nil {
		t.Fatal(err)
	}
	rel, err := st.RelevantExperiences(ctx, "/p", []string{"internal", "internal/tui"}, 5)
	if err != nil || len(rel) != 1 {
		t.Fatalf("relevant: %v %+v", err, rel)
	}
}
