package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// alteredFetcher は、解決と取り出しの結果を変える port.SourceFetcher。nil の関数は変えない。
type alteredFetcher struct {
	port.SourceFetcher
	resolved func(domain.ResolvedSource) (domain.ResolvedSource, error)
	fetch    func(domain.ResolvedSource) error
}

func (f alteredFetcher) Resolve(ctx context.Context, spec domain.SourceSpec) (domain.ResolvedSource, error) {
	src, err := f.SourceFetcher.Resolve(ctx, spec)
	if err == nil && f.resolved != nil {
		return f.resolved(src)
	}
	return src, err
}

func (f alteredFetcher) Fetch(ctx context.Context, src domain.ResolvedSource, destination string) error {
	if f.fetch != nil {
		return f.fetch(src)
	}
	return f.SourceFetcher.Fetch(ctx, src, destination)
}

// TestStartThatCannotPrepareTheSources は、ソースの用意がどの手順で失敗しても、何もビルドも起動もせず、失敗した手順までの
// 進み具合だけを順に配信することを確かめる。
func TestStartThatCannotPrepareTheSources(t *testing.T) {
	const started, failed, succeeded = usecase.StatusStarted, usecase.StatusFailed, usecase.StatusSucceeded
	// 手順と対象。<work> は ClusterConfig.WorkDir。
	const (
		resolve    = string(usecase.StepResolveSource) + " kubernetes: " + upstream + "@v1.36.0"
		fetch      = string(usecase.StepFetchSource) + " kubernetes: " + commit136
		goVersion  = string(usecase.StepGoVersion) + " <work>/source/kubernetes/" + commit136
		dependency = string(usecase.StepReadDependency) + " etcd: etcd of kubernetes"
	)
	for _, tt := range []struct {
		name   string
		breaks func(cfg *usecase.ClusterConfig)
		// want は、返すエラー。nil なら、エラーの文に text を含むことを確かめる。
		want  error
		text  string
		steps []string
	}{
		{
			name: "the files cannot be fetched",
			breaks: func(cfg *usecase.ClusterConfig) {
				cfg.Fetcher = alteredFetcher{SourceFetcher: cfg.Fetcher, fetch: func(domain.ResolvedSource) error { return errDisk }}
			},
			want:  errDisk,
			steps: stepStatuses(resolve, started, resolve, succeeded, fetch, started, fetch, failed),
		},
		{
			name: "the commit cannot be a directory name",
			breaks: func(cfg *usecase.ClusterConfig) {
				cfg.Fetcher = alteredFetcher{SourceFetcher: cfg.Fetcher, resolved: func(src domain.ResolvedSource) (domain.ResolvedSource, error) {
					src.Commit = "../" + src.Commit
					return src, nil
				}}
			},
			text:  "cannot be a directory name",
			steps: stepStatuses(resolve, started, resolve, succeeded),
		},
		{
			name: "the working tree is a relative path",
			breaks: func(cfg *usecase.ClusterConfig) {
				cfg.Fetcher = alteredFetcher{SourceFetcher: cfg.Fetcher, resolved: func(src domain.ResolvedSource) (domain.ResolvedSource, error) {
					src.WorkTree = "work/kubernetes"
					return src, nil
				}}
			},
			text:  "relative path",
			steps: stepStatuses(resolve, started, resolve, succeeded),
		},
		{
			name: "the Go version cannot be read",
			breaks: func(cfg *usecase.ClusterConfig) {
				cfg.ReadFile = func(string) ([]byte, error) { return nil, errDisk }
			},
			want:  errDisk,
			steps: stepStatuses(resolve, started, resolve, succeeded, fetch, started, fetch, succeeded, goVersion, started, goVersion, failed),
		},
		{
			name:   "the dependency reader is not registered",
			breaks: func(cfg *usecase.ClusterConfig) { cfg.DependencyReaders = nil },
			want:   domain.ErrNotFound,
			steps: stepStatuses(resolve, started, resolve, succeeded, fetch, started, fetch, succeeded, goVersion, started, goVersion, succeeded,
				dependency, started, dependency, failed),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, ctx := newHarness(t), testContext(t)
			tt.breaks(&h.config)
			h.restartBackend()
			_, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"})
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) || !strings.Contains(err.Error(), tt.text) {
				t.Errorf("Start = %v, want %v %s", err, tt.want, tt.text)
			}
			var steps []string
			for _, e := range h.progress() {
				steps = append(steps, string(e.Step)+" "+strings.Replace(e.Target, h.workDir, "<work>", 1)+" "+string(e.Status))
			}
			if !slices.Equal(steps, tt.steps) {
				t.Errorf("progress = %q, want %q", steps, tt.steps)
			}
			if got := h.cluster.SelectedSources(); len(got) != 0 {
				t.Errorf("SelectedSources = %+v, want none", got)
			}
		})
	}
}

// stepStatuses は、手順と対象の文と、状態を交互に並べたものを、1組ずつの文にする。
func stepStatuses(pairs ...any) []string {
	var out []string
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, pairs[i].(string)+" "+string(pairs[i+1].(usecase.Status)))
	}
	return out
}

// TestPinnedEtcdWithoutTheExpectedReference は、依存の情報が指す参照先を解決できなくても、指定した etcd の参照先で起動し、
// 比べられなかった理由を返すことを確かめる。
func TestPinnedEtcdWithoutTheExpectedReference(t *testing.T) {
	h, ctx := newHarness(t), testContext(t)
	h.config.Fetcher = alteredFetcher{SourceFetcher: h.config.Fetcher, resolved: func(src domain.ResolvedSource) (domain.ResolvedSource, error) {
		if src.Commit == commitEtcd368 {
			return domain.ResolvedSource{}, errDisk
		}
		return src, nil
	}}
	h.restartBackend()
	sources, err := h.cluster.Start(ctx, domain.StartSpec{Pins: pins(domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}, domain.SourceSpec{Location: etcdRepo, Ref: "v3.6.9"})})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	d := h.source(sources, sourcecatalogfake.SourceEtcd).Dependency
	if d == nil || d.Expected.Ref != "v3.6.8" || d.ExpectedCommit != "" || d.Differs || !strings.Contains(d.CheckError, errDisk.Error()) {
		t.Errorf("etcd evidence = %+v, want v3.6.8 that could not be resolved", d)
	}
	h.expectEtcdBuiltFrom(commitEtcd369, "1.24.13")
}
