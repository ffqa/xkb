package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xpier/xkb/internal/store"
)

func TestRSIStatusCounts(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "xkb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	exp, err := st.CreateExperience(ctx, &store.Experience{ProjectPath: "/p", Signature: "s", Fix: "f"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSkill(ctx, &store.Skill{ProjectPath: "/p", Name: "n", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RSI(ctx, st, nil, []string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "experience/candidate=1") || !strings.Contains(out.String(), "skill/candidate=1") {
		t.Fatalf("status: %s", out.String())
	}
	if err := st.SetExperienceStatus(ctx, exp.ID, store.LearningActive); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := RSI(ctx, st, nil, []string{"status"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "experience/active=1") {
		t.Fatalf("status: %s", out.String())
	}
}
