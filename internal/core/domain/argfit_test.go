package domain_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestFitArgs(t *testing.T) {
	def := domain.ComponentDefinition{
		Args: []string{"--secure-port=6443", "--issuer=https://x", "positional"},
		ExtraArgs: []domain.Candidate[domain.ExtraArgs]{{
			ID:    "etcd3",
			When:  []domain.Condition{{Fact: "flag:--storage-backend", Op: domain.OpContains, Value: "'etcd2' (default)"}},
			Value: domain.ExtraArgs{Args: []string{"--storage-backend=etcd3"}, Reason: "etcd v3 の API で保存するため"},
		}},
	}
	if want := []domain.FactKey{"flag-accepted:--secure-port", "flag-accepted:--issuer", "flag:--storage-backend"}; !slices.Equal(domain.ArgFitKeys(def), want) {
		t.Errorf("ArgFitKeys = %q, want %q", domain.ArgFitKeys(def), want)
	}
	facts := func(set func(*domain.Facts)) domain.Facts {
		var f domain.Facts
		f.Set("flag-accepted:--secure-port", "")
		f.Set("flag-accepted:--issuer", "")
		f.Set("flag:--storage-backend", "Options: 'etcd3' (default)")
		set(&f)
		return f
	}
	added := domain.ArgAdjustment{Action: domain.ArgAdded, Arg: "--storage-backend=etcd3", Reason: "etcd v3 の API で保存するため"}
	removed := domain.ArgAdjustment{Action: domain.ArgRemoved, Arg: "--issuer=https://x"}
	for _, c := range []struct {
		name  string
		facts domain.Facts
		want  domain.ArgFit
		args  []string
	}{
		{name: "the binary takes everything", facts: facts(func(*domain.Facts) {}), args: def.Args},
		{
			name: "an old binary",
			facts: facts(func(f *domain.Facts) {
				f.SetAbsent("flag-accepted:--issuer")
				f.Set("flag:--storage-backend", "Options: 'etcd2' (default), 'etcd3'")
			}),
			want: domain.ArgFit{Adjustments: []domain.ArgAdjustment{removed, added}},
			args: []string{"--secure-port=6443", "positional", "--storage-backend=etcd3"},
		},
		{
			name: "the flag of the condition does not exist",
			facts: facts(func(f *domain.Facts) {
				f.SetAbsent("flag:--storage-backend")
			}),
			args: def.Args,
		},
		{
			name: "nothing could be checked",
			facts: facts(func(f *domain.Facts) {
				for _, k := range domain.ArgFitKeys(def) {
					f.SetUnknown(k, "the binary does not run")
				}
			}),
			want: domain.ArgFit{Undecided: []domain.UndecidedArgs{
				{Action: domain.ArgKept, Args: []string{"--secure-port=6443", "--issuer=https://x"}, Reason: "the binary does not run"},
				{Action: domain.ArgNotAdded, Args: []string{"--storage-backend=etcd3"}, Reason: "the binary does not run"},
			}},
			args: def.Args,
		},
		{
			name: "every flag has its own error with a cause",
			facts: facts(func(f *domain.Facts) {
				f.SetUnknownError("flag-accepted:--secure-port", &domain.UnknownError{Cause: domain.UnknownTimedOut, Err: errors.New("--secure-port= --help did not finish")})
				f.SetUnknownError("flag:--storage-backend", fmt.Errorf("flag facts: %w", &domain.UnknownError{Cause: domain.UnknownNotBuilt, Err: errors.New("not built yet")}))
			}),
			want: domain.ArgFit{Undecided: []domain.UndecidedArgs{
				{Action: domain.ArgKept, Args: []string{"--secure-port=6443"}, Reason: "--secure-port= --help did not finish", Cause: domain.UnknownTimedOut},
				{Action: domain.ArgNotAdded, Args: []string{"--storage-backend=etcd3"}, Reason: "flag facts: not built yet", Cause: domain.UnknownNotBuilt},
			}},
			args: def.Args,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := domain.FitArgs(def, c.facts)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("FitArgs = %+v, want %+v", got, c.want)
			}
			if args := got.Changes().Apply(def.Args); !slices.Equal(args, c.args) {
				t.Errorf("arguments = %q, want %q", args, c.args)
			}
		})
	}
}

func TestStartSpecLaunchMode(t *testing.T) {
	mixed := domain.SourcePins{Components: map[domain.ComponentName]domain.SourceSpec{"kube-scheduler": {Ref: "v1.35.0"}}}
	for _, c := range []struct {
		spec domain.StartSpec
		want domain.LaunchMode
	}{
		{domain.StartSpec{}, domain.LaunchFitted},
		{domain.StartSpec{Pins: mixed}, domain.LaunchAsDefined},
		{domain.StartSpec{Pins: mixed, Launch: domain.LaunchFitted}, domain.LaunchFitted},
		{domain.StartSpec{Launch: domain.LaunchAsDefined}, domain.LaunchAsDefined},
	} {
		if got := c.spec.LaunchMode(); got != c.want {
			t.Errorf("LaunchMode(%+v) = %q, want %q", c.spec, got, c.want)
		}
	}
}
