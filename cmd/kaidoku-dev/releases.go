package main

import (
	"context"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/releasetags"
	gitfetcher "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// tagLister は、リポジトリのタグを、取り込まずにリモートに聞いて返す。sourcefetcher/git が満たす。
type tagLister interface {
	Tags(ctx context.Context, location string) ([]domain.SourceTag, error)
}

var _ tagLister = (*gitfetcher.Fetcher)(nil)

// releaseTagsFile は、確かめた正式リリースのタグを残すファイル。作業用のディレクトリに置くので、バックエンドを作り直しても残る。
func releaseTagsFile(workDir string) releasetags.File {
	return releasetags.File(filepath.Join(workDir, "release-tags.json"))
}

// newKnownReleases は、前のバックエンドが残した正式リリースのタグを読む。読めなければ、確かめ直せば済むので、ログに出して続ける。
func newKnownReleases(workDir string, log *slog.Logger) *usecase.KnownReleases {
	saved, err := releaseTagsFile(workDir).Load()
	if err != nil {
		log.Warn("ignore the saved release tags", "error", err)
	}
	return usecase.NewKnownReleases(saved)
}

// newReleaseList は、正式リリースの一覧を組み立てる。参照先の取得の実装が tagLister を満たさなければ nil を返す。
func newReleaseList(env Env, parts clusterParts, log *slog.Logger) (httpapi.Releases, error) {
	fetcher, err := sourceFetchers.Select(env, env.Use)
	if err != nil {
		return nil, err
	}
	lister, ok := fetcher.(tagLister)
	if !ok {
		return nil, nil
	}
	file := releaseTagsFile(env.WorkDir)
	return usecase.NewReleaseList(usecase.ReleaseListConfig{
		Catalog: parts.catalog, Sources: parts.sourceCatalog, Known: env.Releases, Tags: lister.Tags, Now: time.Now, Interval: env.Numbers.ReleaseInterval,
		Save: func(all []usecase.ReleaseTags) {
			if err := file.Save(all); err != nil {
				log.Warn("the release tags are not remembered after the backend is re-created", "error", err)
			}
		},
	})
}
