package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestNoteValidate(t *testing.T) {
	code := domain.CodeLink{Source: "kubernetes", Commit: "abc", File: "pkg/a.go", Line: 3}
	withCode := func(change func(*domain.CodeLink)) domain.NoteLink {
		c := code
		change(&c)
		return c
	}
	for name, tc := range map[string]struct {
		links []domain.NoteLink
		ok    bool
	}{
		"no links":                 {nil, true},
		"code":                     {[]domain.NoteLink{code}, true},
		"two versions of a line":   {[]domain.NoteLink{code, withCode(func(c *domain.CodeLink) { c.Commit = "def" })}, true},
		"same line twice":          {[]domain.NoteLink{code, code}, false},
		"goal and its subgoal":     {[]domain.NoteLink{domain.GoalLink{Goal: "g"}, domain.SubgoalLink{Goal: "g", Subgoal: "s"}}, true},
		"nil":                      {[]domain.NoteLink{nil}, false},
		"goal without ID":          {[]domain.NoteLink{domain.GoalLink{}}, false},
		"subgoal without ID":       {[]domain.NoteLink{domain.SubgoalLink{Goal: "g"}}, false},
		"step without trace":       {[]domain.NoteLink{domain.StepLink{Step: "s"}}, false},
		"code without commit":      {[]domain.NoteLink{withCode(func(c *domain.CodeLink) { c.Commit = "" })}, false},
		"code without line":        {[]domain.NoteLink{withCode(func(c *domain.CodeLink) { c.Line = 0 })}, false},
		"code outside the sources": {[]domain.NoteLink{withCode(func(c *domain.CodeLink) { c.File = "../a.go" })}, false},
		"code with absolute path":  {[]domain.NoteLink{withCode(func(c *domain.CodeLink) { c.File = "/a.go" })}, false},
		"code of the root":         {[]domain.NoteLink{withCode(func(c *domain.CodeLink) { c.File = "." })}, false},
	} {
		t.Run(name, func(t *testing.T) {
			err := domain.Note{Body: "a", Links: tc.links}.Validate()
			if tc.ok && err != nil {
				t.Errorf("Validate = %v, want nil", err)
			}
			if !tc.ok && !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want ErrInvalidArgument", err)
			}
		})
	}
}
