package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func kube(minor int) domain.KubeVersion { return domain.KubeVersion{Major: 1, Minor: minor} }

var proxyRule = domain.SkewRule{Component: "kube-proxy", Reference: "kube-apiserver", Limits: []domain.SkewLimit{
	{Below: kube(25), MaxOlder: 2}, {MaxNewer: 1, MaxOlder: 3},
}}

func TestSkewPolicyCheck(t *testing.T) {
	at := func(v domain.KubeVersion) domain.ComponentVersion { return domain.ComponentVersion{Version: v} }
	unread := func(source string) domain.ComponentVersion {
		return domain.ComponentVersion{Source: source, Unknown: "unreadable"}
	}
	for name, tt := range map[string]struct {
		component, reference domain.ComponentVersion
		want                 domain.SkewState
		limit                domain.SkewLimit
	}{
		"same":                         {at(kube(36)), at(kube(36)), domain.SkewWithin, domain.SkewLimit{MaxNewer: 1, MaxOlder: 3}},
		"newest allowed":               {at(kube(37)), at(kube(36)), domain.SkewWithin, domain.SkewLimit{MaxNewer: 1, MaxOlder: 3}},
		"too new":                      {at(kube(38)), at(kube(36)), domain.SkewTooNew, domain.SkewLimit{MaxNewer: 1, MaxOlder: 3}},
		"oldest allowed":               {at(kube(25)), at(kube(28)), domain.SkewWithin, domain.SkewLimit{MaxNewer: 1, MaxOlder: 3}},
		"too old":                      {at(kube(25)), at(kube(29)), domain.SkewTooOld, domain.SkewLimit{MaxNewer: 1, MaxOlder: 3}},
		"limit of an old component":    {at(kube(24)), at(kube(26)), domain.SkewWithin, domain.SkewLimit{Below: kube(25), MaxOlder: 2}},
		"too old for an old component": {at(kube(24)), at(kube(27)), domain.SkewTooOld, domain.SkewLimit{Below: kube(25), MaxOlder: 2}},
		"another major version":        {at(domain.KubeVersion{Major: 2}), at(kube(36)), domain.SkewTooNew, domain.SkewLimit{MaxNewer: 1, MaxOlder: 3}},
		"unread component":             {unread("a"), at(kube(36)), domain.SkewUnknown, domain.SkewLimit{}},
		"unread reference":             {at(kube(36)), unread("a"), domain.SkewUnknown, domain.SkewLimit{}},
		"both unread, other sources":   {unread("a"), unread("b"), domain.SkewUnknown, domain.SkewLimit{}},
		"both unread, same source":     {unread("a"), unread("a"), domain.SkewWithin, domain.SkewLimit{}},
		"both unread, no source":       {unread(""), unread(""), domain.SkewUnknown, domain.SkewLimit{}},
	} {
		got := domain.SkewPolicy{proxyRule}.Check(map[domain.ComponentName]domain.ComponentVersion{
			"kube-proxy": tt.component, "kube-apiserver": tt.reference, "etcd": unread("e"),
		})
		want := domain.SkewResult{
			Component: "kube-proxy", Reference: "kube-apiserver", ComponentVersion: tt.component, ReferenceVersion: tt.reference,
			State: tt.want, Limit: tt.limit,
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: Check = %+v, want %+v", name, got, want)
		}
	}
	// クラスタにないコンポーネントの組は返さない。
	if got := (domain.SkewPolicy{proxyRule}).Check(map[domain.ComponentName]domain.ComponentVersion{"kube-proxy": at(kube(36))}); len(got) != 0 {
		t.Errorf("Check without the reference = %+v, want none", got)
	}
}

func TestSkewPolicyValidate(t *testing.T) {
	rule := func(limits ...domain.SkewLimit) domain.SkewPolicy {
		return domain.SkewPolicy{{Component: "a", Reference: "b", Limits: limits}}
	}
	if err := (domain.SkewPolicy{proxyRule}).Validate(); err != nil {
		t.Errorf("Validate = %v, want nil", err)
	}
	for name, p := range map[string]domain.SkewPolicy{
		"no rule":             {},
		"no component":        {{Reference: "b", Limits: []domain.SkewLimit{{}}}},
		"no reference":        {{Component: "a", Limits: []domain.SkewLimit{{}}}},
		"itself":              {{Component: "a", Reference: "a", Limits: []domain.SkewLimit{{}}}},
		"no limit":            rule(),
		"negative":            rule(domain.SkewLimit{MaxOlder: -1}),
		"last limit is below": rule(domain.SkewLimit{Below: kube(25)}),
		"unreachable limit":   rule(domain.SkewLimit{}, domain.SkewLimit{}),
		"below out of order":  rule(domain.SkewLimit{Below: kube(25)}, domain.SkewLimit{Below: kube(24)}, domain.SkewLimit{}),
		"duplicate":           {proxyRule, proxyRule},
	} {
		if err := p.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: Validate = %v, want ErrInvalidArgument", name, err)
		}
	}
}

func TestKubeVersionOfTag(t *testing.T) {
	for ref, want := range map[string]domain.KubeVersion{
		"v1.36.0": kube(36), "v1.8.15": kube(8), "v1.36.0-rc.1": kube(36), "v1.37.0-alpha.0": kube(37),
		"1.36.0": {}, "v1.36": {}, "release-1.36": {}, "master": {}, "v1.36.0-dirty": {}, "v01.36.0": {}, "": {},
	} {
		got, ok := domain.KubeVersionOfTag(ref)
		if got != want || ok != (want != domain.KubeVersion{}) {
			t.Errorf("KubeVersionOfTag(%q) = %v, %v, want %v", ref, got, ok, want)
		}
	}
}
