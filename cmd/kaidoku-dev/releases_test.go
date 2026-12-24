package main

import (
	"log/slog"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 前のバックエンドが確かめて残した一覧で、組み込みのソースの定義のデフォルトが決まる。リモートには聞かない。
func TestDefaultFollowsTheSavedReleases(t *testing.T) {
	const location, newest = "https://github.com/kubernetes/kubernetes", "v999.0.0"
	dir := t.TempDir()
	saved := []usecase.ReleaseTags{{Location: location, CheckedAt: time.Now(), Tags: []domain.SourceTag{{Name: newest, Commit: "c"}}}}
	if err := releaseTagsFile(dir).Save(saved); err != nil {
		t.Fatal(err)
	}
	env := Env{WorkDir: dir, Releases: newKnownReleases(dir, slog.New(slog.DiscardHandler))}
	catalog, err := sourceCatalogs.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := catalog.Sources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sources {
		if want := (domain.SourceSpec{Location: location, Ref: newest}); s.Name == "kubernetes" && s.Default != want {
			t.Errorf("default = %+v, want %+v", s.Default, want)
		}
	}
}
