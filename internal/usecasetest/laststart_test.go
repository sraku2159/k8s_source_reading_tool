package usecasetest_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// refsOf は、コンポーネントごとの参照先を返す。
func refsOf(list []usecase.ComponentSource) map[domain.ComponentName]string {
	out := map[domain.ComponentName]string{}
	for _, s := range list {
		out[s.Component] = s.Source.Build.Resolved.Spec.Ref
	}
	return out
}

// TestLastStartedSurvivesTheBackend は、バックエンドを作り直しても、最後に起動したソースが分かることを確かめる。いま使える
// ビルドを表す Sources は、読み戻す（Restore）まで空。
func TestLastStartedSurvivesTheBackend(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	ctx := testContext(t)
	h.config.SaveLastStarted = func(last usecase.LastStart) error {
		h.config.LastStarted = last
		return nil
	}
	h.restartBackend()
	if got := h.cluster.LastStarted(); len(got.Sources) != 0 || got.Launch != "" {
		t.Errorf("LastStarted before the first start = %+v, want none", got)
	}
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	h.restartBackend()
	if got := h.cluster.Sources(); len(got) != 0 {
		t.Errorf("Sources of the new backend = %+v, want none", got)
	}
	if got := refsOf(h.cluster.LastStarted().Sources); got[kcm] != "v1.37.0" || got[etcd] != "v3.6.9" {
		t.Errorf("LastStarted of the new backend = %v, want v1.37.0 and its etcd", got)
	}
	if got := h.cluster.LastStarted().Launch; got != domain.LaunchFitted {
		t.Errorf("launch mode of the new backend = %q, want %q", got, domain.LaunchFitted)
	}
	if _, err := h.start(ctx, tag("v1.36.0")); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(h.cluster.LastStarted().Sources); got[kcm] != "v1.36.0" {
		t.Errorf("LastStarted after another start = %v, want v1.36.0", got)
	}
}

// TestStartContinuesWithoutSavingTheLastStart は、最後の起動を残せなくても起動は続け、残せなかったことを知らせることを確かめる。
func TestStartContinuesWithoutSavingTheLastStart(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	h.config.SaveLastStarted = func(usecase.LastStart) error { return errors.New("the disk is full") }
	h.restartBackend()
	if _, err := h.start(testContext(t), tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	if got := refsOf(h.cluster.LastStarted().Sources); got[kcm] != "v1.37.0" {
		t.Errorf("LastStarted = %v, want v1.37.0", got)
	}
	if !slices.ContainsFunc(h.progress(), func(p usecase.ProgressEvent) bool {
		return p.Step == usecase.StepRememberStart && p.Status == usecase.StatusFailed && strings.Contains(p.Error, "the disk is full")
	}) {
		t.Errorf("progress = %+v, want a failed %s", h.progress(), usecase.StepRememberStart)
	}
}
