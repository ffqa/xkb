package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/xpier/xkb/internal/store"
)

// Memory implements `xkb memory list|approve|retire|delete`.
func Memory(ctx context.Context, st *store.Store, args []string, out io.Writer) error {
	return learningCmd(ctx, st, "memory", args, out)
}

// Skill implements `xkb skill list|approve|retire|delete`.
func Skill(ctx context.Context, st *store.Store, args []string, out io.Writer) error {
	return learningCmd(ctx, st, "skill", args, out)
}

func learningCmd(ctx context.Context, st *store.Store, kind string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: xkb %s list|approve|retire|delete ...", kind)
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet(kind+" list", flag.ContinueOnError)
		fs.SetOutput(out)
		status := fs.String("status", "", "candidate|active|retired")
		project := fs.String("project", "", "filter by project path")
		asJSON := fs.Bool("json", false, "JSON output")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		filter := store.LearningFilter{ProjectPath: *project, Status: *status}
		if kind == "memory" {
			items, err := st.ListExperiences(ctx, filter)
			if err != nil {
				return err
			}
			if *asJSON {
				return printJSON(out, items)
			}
			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tSTATUS\tUSES\tOK\tFAIL\tCONF\tSIGNATURE")
			for _, e := range items {
				fmt.Fprintf(w, "%d\t%s\t%d\t%d\t%d\t%.2f\t%s\n", e.ID, e.Status, e.Uses, e.Successes, e.Failures, e.Confidence, e.Signature)
			}
			return w.Flush()
		}
		items, err := st.ListSkills(ctx, filter)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(out, items)
		}
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tSTATUS\tUSES\tOK\tFAIL\tCONF\tNAME")
		for _, k := range items {
			fmt.Fprintf(w, "%d\t%s\t%d\t%d\t%d\t%.2f\t%s\n", k.ID, k.Status, k.Uses, k.Successes, k.Failures, k.Confidence, k.Name)
		}
		return w.Flush()
	case "approve", "retire", "delete":
		if len(args) != 2 {
			return fmt.Errorf("usage: xkb %s %s <id>", kind, args[0])
		}
		id, err := strconv.ParseInt(strings.TrimSpace(args[1]), 10, 64)
		if err != nil {
			return fmt.Errorf("invalid id %q", args[1])
		}
		if kind == "memory" {
			switch args[0] {
			case "approve":
				return st.SetExperienceStatus(ctx, id, store.LearningActive)
			case "retire":
				return st.SetExperienceStatus(ctx, id, store.LearningRetired)
			default:
				return st.DeleteExperience(ctx, id)
			}
		}
		switch args[0] {
		case "approve":
			return st.SetSkillStatus(ctx, id, store.LearningActive)
		case "retire":
			return st.SetSkillStatus(ctx, id, store.LearningRetired)
		default:
			return st.DeleteSkill(ctx, id)
		}
	default:
		return fmt.Errorf("unknown %s command %q", kind, args[0])
	}
}
