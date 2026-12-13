package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Learning statuses.
const (
	LearningCandidate = "candidate"
	LearningActive    = "active"
	LearningRetired   = "retired"
)

// Experience is a reusable lesson distilled from a card trajectory.
type Experience struct {
	ID          int64     `json:"id"`
	ProjectPath string    `json:"projectPath"`
	Signature   string    `json:"signature"`
	Outcome     string    `json:"outcome"`
	RootCause   string    `json:"rootCause"`
	Fix         string    `json:"fix"`
	Tags        []string  `json:"tags"`
	Evidence    []string  `json:"evidence"`
	Confidence  float64   `json:"confidence"`
	Uses        int       `json:"uses"`
	Successes   int       `json:"successes"`
	Failures    int       `json:"failures"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Skill is a reusable procedure distilled from successful cards.
type Skill struct {
	ID          int64     `json:"id"`
	ProjectPath string    `json:"projectPath"`
	Name        string    `json:"name"`
	Trigger     string    `json:"trigger"`
	Body        string    `json:"body"`
	Tags        []string  `json:"tags"`
	Evidence    []string  `json:"evidence"`
	Confidence  float64   `json:"confidence"`
	Uses        int       `json:"uses"`
	Successes   int       `json:"successes"`
	Failures    int       `json:"failures"`
	Status      string    `json:"status"`
	Version     int       `json:"version"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// LearningFilter narrows memory/skill listings.
type LearningFilter struct {
	ProjectPath string
	Status      string
	Limit       int
}

// Injection records that a memory/skill was included in a card prompt.
type Injection struct {
	CardID string `json:"cardId"`
	Kind   string `json:"kind"`
	RefID  int64  `json:"refId"`
}

const experienceCols = `id, project_path, signature, outcome, root_cause, fix, tags_json, evidence_json,
 confidence, uses, successes, failures, status, created_at, updated_at`

func scanExperience(sc interface{ Scan(...any) error }) (*Experience, error) {
	var e Experience
	var tags, evidence, created, updated string
	if err := sc.Scan(&e.ID, &e.ProjectPath, &e.Signature, &e.Outcome, &e.RootCause, &e.Fix, &tags, &evidence,
		&e.Confidence, &e.Uses, &e.Successes, &e.Failures, &e.Status, &created, &updated); err != nil {
		return nil, err
	}
	e.Tags = parseList(tags)
	e.Evidence = parseList(evidence)
	e.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return &e, nil
}

// CreateExperience inserts or merges an experience by project+signature.
func (s *Store) CreateExperience(ctx context.Context, exp *Experience) (*Experience, error) {
	exp.ProjectPath = strings.TrimSpace(exp.ProjectPath)
	exp.Signature = strings.TrimSpace(exp.Signature)
	if exp.Signature == "" {
		return nil, fmt.Errorf("experience signature is required")
	}
	if exp.Outcome == "" {
		exp.Outcome = "success"
	}
	if exp.Status == "" {
		exp.Status = LearningCandidate
	}
	if exp.Confidence <= 0 || exp.Confidence > 1 {
		exp.Confidence = 0.5
	}
	existing, err := s.experienceBySignature(ctx, exp.ProjectPath, exp.Signature)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	t := now()
	if existing != nil {
		if exp.RootCause != "" {
			existing.RootCause = exp.RootCause
		}
		if exp.Fix != "" {
			existing.Fix = exp.Fix
		}
		existing.Tags = mergeUnique(existing.Tags, exp.Tags)
		existing.Evidence = mergeUnique(existing.Evidence, exp.Evidence)
		if exp.Confidence > existing.Confidence {
			existing.Confidence = exp.Confidence
		}
		existing.UpdatedAt = t
		_, err = s.db.ExecContext(ctx,
			`UPDATE experiences SET outcome=?, root_cause=?, fix=?, tags_json=?, evidence_json=?, confidence=?, updated_at=? WHERE id=?`,
			existing.Outcome, existing.RootCause, existing.Fix, jsonList(existing.Tags), jsonList(existing.Evidence),
			existing.Confidence, ts(t), existing.ID)
		if err != nil {
			return nil, err
		}
		return s.GetExperience(ctx, existing.ID)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO experiences(project_path, signature, outcome, root_cause, fix, tags_json, evidence_json, confidence, status, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		exp.ProjectPath, exp.Signature, exp.Outcome, exp.RootCause, exp.Fix,
		jsonList(exp.Tags), jsonList(exp.Evidence), exp.Confidence, exp.Status, ts(t), ts(t))
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetExperience(ctx, id)
}

func (s *Store) experienceBySignature(ctx context.Context, project, signature string) (*Experience, error) {
	return scanExperience(s.db.QueryRowContext(ctx,
		`SELECT `+experienceCols+` FROM experiences WHERE project_path=? AND signature=?`, project, signature))
}

// GetExperience loads one experience.
func (s *Store) GetExperience(ctx context.Context, id int64) (*Experience, error) {
	e, err := scanExperience(s.db.QueryRowContext(ctx, `SELECT `+experienceCols+` FROM experiences WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("experience %d not found", id)
	}
	return e, err
}

// ListExperiences lists experiences, newest first.
func (s *Store) ListExperiences(ctx context.Context, filter LearningFilter) ([]*Experience, error) {
	query := `SELECT ` + experienceCols + ` FROM experiences`
	var where []string
	var args []any
	if filter.ProjectPath != "" {
		where = append(where, "project_path=?")
		args = append(args, filter.ProjectPath)
	}
	if filter.Status != "" {
		where = append(where, "status=?")
		args = append(args, filter.Status)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC"
	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Experience{}
	for rows.Next() {
		e, err := scanExperience(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetExperienceStatus changes candidate/active/retired.
func (s *Store) SetExperienceStatus(ctx context.Context, id int64, status string) error {
	if !validLearningStatus(status) {
		return fmt.Errorf("invalid learning status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE experiences SET status=?, updated_at=? WHERE id=?`, status, ts(now()), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("experience %d not found", id)
	}
	return nil
}

// DeleteExperience removes one experience.
func (s *Store) DeleteExperience(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM experiences WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("experience %d not found", id)
	}
	return nil
}

// RecordExperienceUse updates stats and promotes/retires at the thresholds.
func (s *Store) RecordExperienceUse(ctx context.Context, id int64, success bool) error {
	col := "failures"
	if success {
		col = "successes"
	}
	t := ts(now())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE experiences SET uses=uses+1, `+col+`=`+col+`+1, updated_at=? WHERE id=?`, t, id); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE experiences SET status=? WHERE id=? AND failures>=2 AND status!=?`,
		LearningRetired, id, LearningRetired); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE experiences SET status=? WHERE id=? AND status=? AND successes>=2 AND failures<2`,
		LearningActive, id, LearningCandidate)
	return err
}

// RelevantExperiences returns active entries for a project (or global), ranked.
func (s *Store) RelevantExperiences(ctx context.Context, project string, tags []string, limit int) ([]*Experience, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+experienceCols+` FROM experiences
		 WHERE status=? AND (project_path=? OR project_path='')
		 ORDER BY successes DESC, confidence DESC, updated_at DESC LIMIT ?`,
		LearningActive, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Experience{}
	for rows.Next() {
		e, err := scanExperience(rows)
		if err != nil {
			return nil, err
		}
		if len(tags) == 0 || overlaps(tags, e.Tags) {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

const skillCols = `id, project_path, name, trigger, body, tags_json, evidence_json,
 confidence, uses, successes, failures, status, version, created_at, updated_at`

func scanSkill(sc interface{ Scan(...any) error }) (*Skill, error) {
	var k Skill
	var tags, evidence, created, updated string
	if err := sc.Scan(&k.ID, &k.ProjectPath, &k.Name, &k.Trigger, &k.Body, &tags, &evidence,
		&k.Confidence, &k.Uses, &k.Successes, &k.Failures, &k.Status, &k.Version, &created, &updated); err != nil {
		return nil, err
	}
	k.Tags = parseList(tags)
	k.Evidence = parseList(evidence)
	k.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	k.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return &k, nil
}

// CreateSkill inserts or merges a skill by project+name.
func (s *Store) CreateSkill(ctx context.Context, skill *Skill) (*Skill, error) {
	skill.ProjectPath = strings.TrimSpace(skill.ProjectPath)
	skill.Name = strings.TrimSpace(skill.Name)
	if skill.Name == "" || strings.TrimSpace(skill.Body) == "" {
		return nil, fmt.Errorf("skill name and body are required")
	}
	if skill.Status == "" {
		skill.Status = LearningCandidate
	}
	if skill.Confidence <= 0 || skill.Confidence > 1 {
		skill.Confidence = 0.5
	}
	existing, err := s.skillByName(ctx, skill.ProjectPath, skill.Name)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	t := now()
	if existing != nil {
		if skill.Trigger != "" {
			existing.Trigger = skill.Trigger
		}
		if skill.Body != "" {
			existing.Body = skill.Body
		}
		existing.Tags = mergeUnique(existing.Tags, skill.Tags)
		existing.Evidence = mergeUnique(existing.Evidence, skill.Evidence)
		if skill.Confidence > existing.Confidence {
			existing.Confidence = skill.Confidence
		}
		existing.Version++
		existing.UpdatedAt = t
		_, err = s.db.ExecContext(ctx,
			`UPDATE skills SET trigger=?, body=?, tags_json=?, evidence_json=?, confidence=?, version=?, updated_at=? WHERE id=?`,
			existing.Trigger, existing.Body, jsonList(existing.Tags), jsonList(existing.Evidence),
			existing.Confidence, existing.Version, ts(t), existing.ID)
		if err != nil {
			return nil, err
		}
		return s.GetSkill(ctx, existing.ID)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO skills(project_path, name, trigger, body, tags_json, evidence_json, confidence, status, version, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		skill.ProjectPath, skill.Name, skill.Trigger, skill.Body,
		jsonList(skill.Tags), jsonList(skill.Evidence), skill.Confidence, skill.Status, 1, ts(t), ts(t))
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetSkill(ctx, id)
}

func (s *Store) skillByName(ctx context.Context, project, name string) (*Skill, error) {
	return scanSkill(s.db.QueryRowContext(ctx,
		`SELECT `+skillCols+` FROM skills WHERE project_path=? AND name=?`, project, name))
}

// GetSkill loads one skill.
func (s *Store) GetSkill(ctx context.Context, id int64) (*Skill, error) {
	k, err := scanSkill(s.db.QueryRowContext(ctx, `SELECT `+skillCols+` FROM skills WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("skill %d not found", id)
	}
	return k, err
}

// ListSkills lists skills, newest first.
func (s *Store) ListSkills(ctx context.Context, filter LearningFilter) ([]*Skill, error) {
	query := `SELECT ` + skillCols + ` FROM skills`
	var where []string
	var args []any
	if filter.ProjectPath != "" {
		where = append(where, "project_path=?")
		args = append(args, filter.ProjectPath)
	}
	if filter.Status != "" {
		where = append(where, "status=?")
		args = append(args, filter.Status)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC"
	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", filter.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Skill{}
	for rows.Next() {
		k, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// SetSkillStatus changes candidate/active/retired.
func (s *Store) SetSkillStatus(ctx context.Context, id int64, status string) error {
	if !validLearningStatus(status) {
		return fmt.Errorf("invalid learning status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE skills SET status=?, updated_at=? WHERE id=?`, status, ts(now()), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill %d not found", id)
	}
	return nil
}

// DeleteSkill removes one skill.
func (s *Store) DeleteSkill(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM skills WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("skill %d not found", id)
	}
	return nil
}

// RecordSkillUse updates stats and promotes/retires at the thresholds.
func (s *Store) RecordSkillUse(ctx context.Context, id int64, success bool) error {
	col := "failures"
	if success {
		col = "successes"
	}
	t := ts(now())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE skills SET uses=uses+1, `+col+`=`+col+`+1, updated_at=? WHERE id=?`, t, id); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE skills SET status=? WHERE id=? AND failures>=2 AND status!=?`,
		LearningRetired, id, LearningRetired); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE skills SET status=? WHERE id=? AND status=? AND successes>=2 AND failures<2`,
		LearningActive, id, LearningCandidate)
	return err
}

// RelevantSkills returns active skills for a project (or global), ranked.
func (s *Store) RelevantSkills(ctx context.Context, project string, tags []string, limit int) ([]*Skill, error) {
	if limit <= 0 {
		limit = 3
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+skillCols+` FROM skills
		 WHERE status=? AND (project_path=? OR project_path='')
		 ORDER BY successes DESC, confidence DESC, updated_at DESC LIMIT ?`,
		LearningActive, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Skill{}
	for rows.Next() {
		k, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		if len(tags) == 0 || overlaps(tags, k.Tags) {
			out = append(out, k)
		}
	}
	return out, rows.Err()
}

// HasRetrospective reports whether a card was already analysed.
func (s *Store) HasRetrospective(ctx context.Context, cardID string) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM retrospectives WHERE card_id=?`, cardID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// RecordRetrospective marks a card as analysed.
func (s *Store) RecordRetrospective(ctx context.Context, cardID string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO retrospectives(card_id, created_at) VALUES(?,?)`, cardID, ts(now()))
	return err
}

// RecordInjection records one memory/skill used in a card prompt.
func (s *Store) RecordInjection(ctx context.Context, cardID, kind string, refID int64) error {
	if cardID == "" || refID == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO card_injections(card_id, kind, ref_id, created_at) VALUES(?,?,?,?)`,
		cardID, kind, refID, ts(now()))
	return err
}

// ListInjections returns the memories/skills injected for a card.
func (s *Store) ListInjections(ctx context.Context, cardID string) ([]Injection, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT card_id, kind, ref_id FROM card_injections WHERE card_id=? ORDER BY kind, ref_id`, cardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Injection{}
	for rows.Next() {
		var inj Injection
		if err := rows.Scan(&inj.CardID, &inj.Kind, &inj.RefID); err != nil {
			return nil, err
		}
		out = append(out, inj)
	}
	return out, rows.Err()
}

func validLearningStatus(status string) bool {
	switch status {
	case LearningCandidate, LearningActive, LearningRetired:
		return true
	}
	return false
}

func mergeUnique(a, b []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range append(append([]string{}, a...), b...) {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// overlaps matches tags exactly or by substring: Teacher tags like
// "xkb/internal/tui/低" should match a card's "internal" path tag.
func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if relatedTag(x, y) {
				return true
			}
		}
	}
	return false
}

func relatedTag(x, y string) bool {
	x = strings.ToLower(strings.TrimSpace(x))
	y = strings.ToLower(strings.TrimSpace(y))
	if x == "" || y == "" {
		return false
	}
	if x == y {
		return true
	}
	if len(x) < 3 || len(y) < 3 {
		return false
	}
	return strings.Contains(x, y) || strings.Contains(y, x)
}
