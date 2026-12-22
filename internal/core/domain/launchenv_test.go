package domain_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const needsArch = `without ETCD_UNSUPPORTED_ARCH=arm64 set`

func etcdDefinition(env ...domain.Candidate[domain.LaunchEnv]) domain.ComponentDefinition {
	return domain.ComponentDefinition{Name: "etcd", Source: "etcd", Builder: "go", BuildTarget: "etcd", Args: []string{"--gone=1"}, Env: env}
}

func archCandidate() domain.Candidate[domain.LaunchEnv] {
	return domain.Candidate[domain.LaunchEnv]{
		ID:    "arch",
		When:  []domain.Condition{{Fact: domain.FactHelpOutput, Op: domain.OpContains, Value: needsArch}},
		Value: domain.LaunchEnv{Vars: map[string]string{"ETCD_UNSUPPORTED_ARCH": "arm64", "A": "{{name}}"}, Reason: "対応していない CPU で動かすため"},
	}
}

func TestFitEnv(t *testing.T) {
	def := etcdDefinition(archCandidate())
	if got, want := domain.EnvFitKeys(def), []domain.FactKey{domain.FactHelpOutput}; !slices.Equal(got, want) {
		t.Errorf("EnvFitKeys = %q, want %q", got, want)
	}
	vars := []string{"A={{name}}", "ETCD_UNSUPPORTED_ARCH=arm64"}
	for _, c := range []struct {
		name  string
		facts func(*domain.Facts)
		want  domain.ArgFit
		env   []string
	}{
		{name: "needed", facts: func(f *domain.Facts) { f.Set(domain.FactHelpOutput, "etcd on unsupported platform "+needsArch) },
			want: domain.ArgFit{Adjustments: []domain.ArgAdjustment{
				{Action: domain.EnvSet, Arg: vars[0], Reason: "対応していない CPU で動かすため"},
				{Action: domain.EnvSet, Arg: vars[1], Reason: "対応していない CPU で動かすため"},
			}}, env: vars},
		{name: "not needed", facts: func(f *domain.Facts) { f.Set(domain.FactHelpOutput, "Usage:") }},
		{name: "unknown", facts: func(f *domain.Facts) { f.SetUnknown(domain.FactHelpOutput, "the binary does not run") },
			want: domain.ArgFit{Undecided: []domain.UndecidedArgs{{Action: domain.EnvNotSet, Args: vars, Reason: "the binary does not run"}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var facts domain.Facts
			c.facts(&facts)
			got := domain.FitEnv(def, facts)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("FitEnv = %+v, want %+v", got, c.want)
			}
			changes := got.Changes()
			if !slices.Equal(changes.Env, c.env) || len(changes.Add) != 0 || len(changes.Remove) != 0 {
				t.Errorf("Changes = %+v, want only the environment %q", changes, c.env)
			}
		})
	}
}

func TestArgFitJoin(t *testing.T) {
	env := domain.ArgFit{Adjustments: []domain.ArgAdjustment{{Action: domain.EnvSet, Arg: "A=1"}}}
	args := domain.ArgFit{
		Adjustments: []domain.ArgAdjustment{{Action: domain.ArgRemoved, Arg: "--gone=1"}},
		Undecided:   []domain.UndecidedArgs{{Action: domain.ArgKept, Args: []string{"--v=2"}, Reason: "r"}},
	}
	want := domain.ArgFit{Adjustments: []domain.ArgAdjustment{env.Adjustments[0], args.Adjustments[0]}, Undecided: args.Undecided}
	if got := env.Join(args); !reflect.DeepEqual(got, want) {
		t.Errorf("Join = %+v, want %+v", got, want)
	}
	if got := env.Join(args).Changes(); !slices.Equal(got.Env, []string{"A=1"}) || !slices.Equal(got.Remove, []string{"gone"}) {
		t.Errorf("Changes = %+v", got)
	}
}

func TestDefinitionValidatesEnv(t *testing.T) {
	if err := domain.ValidateCatalog([]domain.ComponentDefinition{etcdDefinition(archCandidate())}); err != nil {
		t.Errorf("ValidateCatalog = %v", err)
	}
	for name, change := range map[string]func(*domain.Candidate[domain.LaunchEnv]){
		"no variables":       func(c *domain.Candidate[domain.LaunchEnv]) { c.Value.Vars = nil },
		"no reason":          func(c *domain.Candidate[domain.LaunchEnv]) { c.Value.Reason = "" },
		"malformed name":     func(c *domain.Candidate[domain.LaunchEnv]) { c.Value.Vars = map[string]string{"A B": "1"} },
		"dynamic linker":     func(c *domain.Candidate[domain.LaunchEnv]) { c.Value.Vars = map[string]string{"LD_PRELOAD": "/x.so"} },
		"no id":              func(c *domain.Candidate[domain.LaunchEnv]) { c.ID = "" },
		"flag condition":     func(c *domain.Candidate[domain.LaunchEnv]) { c.When[0].Fact = "flag:--name" },
		"accepted condition": func(c *domain.Candidate[domain.LaunchEnv]) { c.When[0].Fact = "flag-accepted:--name" },
		"cluster condition":  func(c *domain.Candidate[domain.LaunchEnv]) { c.When[0].Fact = "api:v1" },
	} {
		c := archCandidate()
		change(&c)
		if err := domain.ValidateCatalog([]domain.ComponentDefinition{etcdDefinition(c)}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: ValidateCatalog = %v, want ErrInvalidArgument", name, err)
		}
	}
}
