package laststart_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/laststart"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func TestFileKeepsTheLastStart(t *testing.T) {
	f := laststart.File(filepath.Join(t.TempDir(), "last-start.json"))
	if got, err := f.Load(); err != nil || len(got.Sources) != 0 {
		t.Fatalf("Load before the first Save = %+v, %v, want nothing", got, err)
	}
	k8s := domain.SourceSpec{Ref: "v1.20.15"}
	etcd := domain.SourceSpec{Ref: "v3.4.13"}
	want := usecase.LastStart{Launch: domain.LaunchAsDefined, Sources: []usecase.ComponentSource{
		{Component: "etcd", Source: domain.PreparedSource{
			Name: "etcd", Rule: domain.SourceFollowed,
			Build:      domain.BuildSource{Resolved: domain.ResolvedSource{Spec: etcd, Commit: "e1"}},
			Dependency: &domain.DependencyEvidence{From: "kubernetes", FromCommit: "k1", Expected: etcd},
		}},
		{Component: "kube-apiserver", Source: domain.PreparedSource{
			Name: "kubernetes", Rule: domain.SourceComponentPinned,
			Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: k8s, Commit: "k1"}},
		}},
	}}
	// ビルドの場所と、認証情報を書ける取得元は残さない。
	saved := usecase.LastStart{Launch: want.Launch, Sources: slices.Clone(want.Sources)}
	saved.Sources[1].Source.Build.Dir = "/srv/source"
	saved.Sources[1].Source.Build.Resolved.Spec.Location = "https://user:token@example.com/kubernetes"
	for _, last := range []usecase.LastStart{{Launch: domain.LaunchFitted, Sources: saved.Sources[:1]}, saved} {
		if err := f.Save(last); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoadRejectsWhatItCannotRead(t *testing.T) {
	for name, data := range map[string]string{"broken": "{", "newer": `{"version": 2, "components": []}`} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "last-start.json")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := laststart.File(path).Load(); err == nil {
				t.Errorf("Load = %+v, want an error", got)
			}
		})
	}
}
