package laststart_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
	etcd := domain.SourceSpec{Location: "https://github.com/etcd-io/etcd", Ref: "v3.4.13"}
	want := usecase.LastStart{Launch: domain.LaunchAsDefined, Sources: []usecase.ComponentSource{
		{Component: "etcd", Source: domain.PreparedSource{
			Name: "etcd", Rule: domain.SourceFollowed,
			Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: etcd, Commit: "e1", RemoteURL: "https://github.com/etcd-io/etcd"}},
			Dependency: &domain.DependencyEvidence{
				From: "kubernetes", FromCommit: "k1", Expected: etcd, ExpectedCommit: "e2", Differs: true,
				Version:    domain.DependencyVersion{Name: "etcd", Version: "3.4.13", File: "build/dependencies.yaml", Line: 12},
				CheckError: "resolve https://***@example.com/etcd: no route",
			},
		}},
		{Component: "kube-apiserver", Source: domain.PreparedSource{
			Name: "kubernetes", Rule: domain.SourceComponentPinned,
			Build: domain.BuildSource{Resolved: domain.ResolvedSource{Spec: k8s, Commit: "k1", WorkTree: "/src/kubernetes", Dirty: true}, Edit: "e0f1"},
		}},
	}, Components: map[domain.ComponentName]usecase.StartedComponent{
		"etcd": {},
		"kube-apiserver": {
			Settings: domain.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": false}},
			Process:  domain.Process{Component: "kube-apiserver", PID: 42, BinaryPath: "/srv/builds/build-1/kube-apiserver"},
			Build:    usecase.RecordedBuild{ID: "ab12", At: time.Date(2026, 12, 26, 1, 2, 3, 456789, time.UTC)},
		},
	}}
	// ビルドの場所と、認証情報を書ける取得元は残さない。
	saved := usecase.LastStart{Launch: want.Launch, Sources: slices.Clone(want.Sources), Components: want.Components}
	evidence := *want.Sources[0].Source.Dependency
	evidence.CheckError = "resolve https://user:token@example.com/etcd: no route"
	saved.Sources[0].Source.Dependency = &evidence
	saved.Sources[1].Source.Build.Dir = "/srv/source"
	saved.Sources[1].Source.Build.Resolved.Spec.Location = "https://user:token@example.com/kubernetes"
	for _, last := range []usecase.LastStart{{Launch: domain.LaunchFitted, Sources: saved.Sources[:1]}, saved} {
		if err := f.Save(last); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(string(f))
	if err != nil || strings.Contains(string(data), "token") {
		t.Errorf("the file has the credentials or cannot be read: %v\n%s", err, data)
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
