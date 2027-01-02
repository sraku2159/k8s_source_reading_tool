package main

import (
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

type historyFetcher struct {
	port.SourceFetcher
	continued []string
}

func (f *historyFetcher) ContinueHistory(location string) error {
	f.continued = append(f.continued, location)
	return errors.New("cannot continue")
}

// 最後の起動で使ったリポジトリの、残りの履歴のダウンロードを始める。作業ツリーは除く。1つで始められなくても、ほかのリポジトリでは始める。
func TestContinueHistories(t *testing.T) {
	last := usecase.LastStart{}
	for _, spec := range []domain.SourceSpec{{Location: "k", Ref: "v1.38.0"}, {}, {Location: "/src/etcd", WorkingTree: true}, {Location: "e", Ref: "v3.7.3"}} {
		last.Sources = append(last.Sources, usecase.ComponentSource{Source: domain.PreparedSource{Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: spec}}}})
	}
	f := &historyFetcher{}
	continueHistories(f, last, slog.New(slog.DiscardHandler))
	if want := []string{"k", "e"}; !slices.Equal(f.continued, want) {
		t.Errorf("continued %q, want %q", f.continued, want)
	}
}
