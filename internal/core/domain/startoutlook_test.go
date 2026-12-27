package domain_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestOutlookBuild(t *testing.T) {
	ref := func(r string) domain.PlannedReference {
		return domain.PlannedReference{Spec: domain.SourceSpec{Location: "k8s", Ref: r}, Known: true}
	}
	built := func(r string, edit domain.EditVersionID, phase domain.BuildPhase) domain.LastBuild {
		return domain.LastBuild{Phase: phase, Source: &domain.BuildSource{Resolved: domain.ResolvedSource{Spec: ref(r).Spec, Commit: strings.Repeat("c", 40)}, Edit: edit}}
	}
	hash := strings.Repeat("a1", 20)
	tree := domain.PlannedReference{Spec: domain.SourceSpec{Location: "/src", WorkingTree: true}, Known: true}
	for _, c := range []struct {
		name    string
		planned domain.PlannedReference
		last    domain.LastBuild
		want    domain.BuildOutlook
		reason  domain.BuildReason
	}{
		{"never built", ref("v1.36.0"), domain.LastBuild{Phase: domain.BuildNone}, domain.BuildNeeded, domain.BuildReasonFirst},
		{"never built and undecided", domain.PlannedReference{}, domain.LastBuild{}, domain.BuildNeeded, domain.BuildReasonFirst},
		{"decided by a dependency", domain.PlannedReference{}, built("v3.6.8", "", domain.BuildSucceeded), domain.BuildUndecided, domain.BuildReasonFollows},
		{"working tree", tree, built("v1.36.0", "", domain.BuildSucceeded), domain.BuildNeeded, domain.BuildReasonWorkingTree},
		{"another version", ref("v1.35.0"), built("v1.36.0", "", domain.BuildSucceeded), domain.BuildNeeded, domain.BuildReasonChanged},
		{"edited", ref("v1.36.0"), built("v1.36.0", "e1", domain.BuildSucceeded), domain.BuildNeeded, domain.BuildReasonEdited},
		{"failed", ref("v1.36.0"), built("v1.36.0", "", domain.BuildFailed), domain.BuildNeeded, domain.BuildReasonFailed},
		{"the commit of the tag", ref("cccccccccccccccccccccccccccccccccccccccc"), built("v1.36.0", "", domain.BuildSucceeded), domain.BuildReused, domain.BuildReasonSame},
		{"the edited commit", ref("cccccccccccccccccccccccccccccccccccccccc"), built("v1.36.0", "e1", domain.BuildSucceeded), domain.BuildNeeded, domain.BuildReasonEdited},
		{"another commit", ref(hash), built("v1.36.0", "", domain.BuildSucceeded), domain.BuildNeeded, domain.BuildReasonChanged},
		{"from a tag to a branch", ref("release-1.36"), built("v1.36.0", "", domain.BuildSucceeded), domain.BuildUndecided, domain.BuildReasonMoving},
		{"after a working tree", ref("v1.36.0"), domain.LastBuild{Phase: domain.BuildSucceeded, Source: &domain.BuildSource{
			Resolved: domain.ResolvedSource{Spec: tree.Spec, Commit: "c", WorkTree: "/src"}}}, domain.BuildNeeded, domain.BuildReasonChanged},
		{"branch", ref("master"), built("master", "", domain.BuildSucceeded), domain.BuildUndecided, domain.BuildReasonMoving},
		{"same tag", ref("v1.36.0"), built("v1.36.0", "", domain.BuildSucceeded), domain.BuildReused, domain.BuildReasonSame},
	} {
		if got, reason := domain.OutlookBuild(c.planned, c.last); got != c.want || reason != c.reason {
			t.Errorf("%s: OutlookBuild = %q (%q), want %q (%q)", c.name, got, reason, c.want, c.reason)
		}
	}
}

func TestCompareData(t *testing.T) {
	writer := func(ref string) domain.DataWriter {
		return domain.DataWriter{Source: "kubernetes", Ref: ref, Commit: "commit of " + ref}
	}
	planned := func(ref string) domain.PlannedReference {
		return domain.PlannedReference{Spec: domain.SourceSpec{Ref: ref}, Known: true}
	}
	for _, c := range []struct {
		name    string
		writers []string
		planned domain.PlannedReference
		newest  string
		want    domain.DataOrder
	}{
		{"same", []string{"v1.36.0"}, planned("v1.36.0"), "v1.36.0", domain.DataNotOlder},
		{"another patch", []string{"v1.36.1"}, planned("v1.36.0"), "v1.36.1", domain.DataNotOlder},
		{"newer", []string{"v1.35.0"}, planned("v1.36.0"), "v1.35.0", domain.DataNotOlder},
		{"older than one of the writers", []string{"v1.36.0", "v1.35.0"}, planned("v1.35.0"), "v1.36.0", domain.DataOlder},
		{"older even if another writer is a branch", []string{"v1.36.0", "master"}, planned("v1.35.0"), "v1.36.0", domain.DataOlder},
		{"written by a branch", []string{"v1.35.0", "master"}, planned("v1.36.0"), "master", domain.DataOrderUnknown},
		{"written by a branch before", []string{"master", "v1.36.0"}, planned("v1.36.0"), "master", domain.DataOrderUnknown},
		{"open with a branch", []string{"v1.36.0"}, planned("master"), "v1.36.0", domain.DataOrderUnknown},
		{"not decided yet", []string{"v1.36.0"}, domain.PlannedReference{}, "v1.36.0", domain.DataOrderUnknown},
	} {
		var writers []domain.DataWriter
		for _, ref := range c.writers {
			writers = append(writers, writer(ref))
		}
		if newest, got := domain.CompareData(writers, c.planned); got != c.want || newest.Ref != c.newest {
			t.Errorf("%s: CompareData = %q (newest %q), want %q (%q)", c.name, got, newest.Ref, c.want, c.newest)
		}
	}
}

// コミットが動かない参照先は、リリースのタグと、省略していないコミットのハッシュだけ。testdata/fixedrefs.json は、画面の判定
// （ui/src/pages/overview/kubernetesVersion.ts の isFixedRef）のテストも読む。
func TestSourceSpecFixed(t *testing.T) {
	data, err := os.ReadFile("testdata/fixedrefs.json")
	if err != nil {
		t.Fatal(err)
	}
	var refs []struct {
		Ref   string `json:"ref"`
		Fixed bool   `json:"fixed"`
	}
	if err := json.Unmarshal(data, &refs); err != nil || len(refs) == 0 {
		t.Fatalf("fixedrefs.json: %d refs, %v", len(refs), err)
	}
	for _, c := range refs {
		if got := (domain.SourceSpec{Ref: c.Ref}).Fixed(); got != c.Fixed {
			t.Errorf("%q.Fixed() = %v, want %v", c.Ref, got, c.Fixed)
		}
		if (domain.SourceSpec{Ref: c.Ref, WorkingTree: true}).Fixed() {
			t.Errorf("the working tree of %q is fixed, want not", c.Ref)
		}
	}
}
