package usecasetest_test

import (
	"errors"
	"reflect"
	"testing"

	flagdefinitionfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdefinitionsource/fake"
	kinddefinitionfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kinddefinitionsource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func newNameDefinitions(t *testing.T) (*usecase.NameDefinitions, *sourceList, *kinddefinitionfake.Source, *flagdefinitionfake.Source) {
	t.Helper()
	sources := &sourceList{}
	kinds, flags := kinddefinitionfake.New(), flagdefinitionfake.New()
	d, err := usecase.NewNameDefinitions(sources, sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote)), kinds, flags)
	if err != nil {
		t.Fatal(err)
	}
	return d, sources, kinds, flags
}

// 種類の定義は kube-apiserver の参照先で探し、permalink を付ける。Go の型がない種類（CRD）は空。
func TestNameDefinitionsKind(t *testing.T) {
	d, sources, kinds, _ := newNameDefinitions(t)
	deploy := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	if _, err := d.Kind(testContext(t), deploy); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Kind before kube-apiserver is built: %v, want ErrNotFound", err)
	}
	sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, false))
	const file = "staging/src/k8s.io/api/apps/v1/types.go"
	kinds.Add(deploy, domain.Position{File: file, Line: 40, Column: 6})
	got, err := d.Kind(testContext(t), deploy)
	if err != nil {
		t.Fatal(err)
	}
	want := usecase.Definitions{Component: "kube-apiserver", Links: []usecase.SourceLink{{
		Position:  domain.Position{File: file, Line: 40, Column: 6},
		Permalink: viewRemote + "/blob/" + viewCommitA + "/" + file + "#L40",
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Kind = %+v, want %+v", got, want)
	}
	crd, err := d.Kind(testContext(t), domain.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Widget"})
	if err != nil || crd.Component != "kube-apiserver" || len(crd.Links) != 0 {
		t.Errorf("Kind of a CRD = %+v, %v, want no links", crd, err)
	}
}

// 起動オプションの定義は、そのコンポーネントの参照先で探す。候補の順はそのまま。
func TestNameDefinitionsFlag(t *testing.T) {
	d, sources, _, flags := newNameDefinitions(t)
	if _, err := d.Flag(testContext(t), "kubelet", "max-pods"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Flag before kubelet is built: %v, want ErrNotFound", err)
	}
	if _, err := d.Flag(testContext(t), "kubelet", ""); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Flag with an empty name: %v, want ErrInvalidArgument", err)
	}
	sources.set(builtFrom("kubelet", viewCommitA, viewDirA, false))
	a := domain.Position{File: "cmd/kubelet/app/options/options.go", Line: 461, Column: 26}
	b := domain.Position{File: "cmd/kubemark/app/hollow_node.go", Line: 105, Column: 24}
	flags.Add("kubelet", "max-pods", a, b)
	got, err := d.Flag(testContext(t), "kubelet", "max-pods")
	if err != nil {
		t.Fatal(err)
	}
	if got.Component != "kubelet" || len(got.Links) != 2 || got.Links[0].Position != a || got.Links[1].Position != b {
		t.Errorf("Flag = %+v, want %v then %v", got, a, b)
	}
	none, err := d.Flag(testContext(t), "kubelet", "unknown-flag")
	if err != nil || len(none.Links) != 0 {
		t.Errorf("Flag of an unknown flag = %+v, %v, want no links", none, err)
	}
}

// 書き換えのバージョンを重ねてビルドしていれば、定義の位置の行はバージョンの中身の行にし、permalink はコミットの行のままにする。
// バージョンで消した行の位置は返さない。
func TestNameDefinitionsOnTheEditedVersion(t *testing.T) {
	const file = "staging/src/k8s.io/api/apps/v1/types.go"
	commit := "package v1\n\ntype Deployment struct{}\n\ntype ReplicaSet struct{}\n"
	// 2行目に1行足し、ReplicaSet の行を消した。
	edited := "package v1\n\n// added in the reading screen\ntype Deployment struct{}\n"
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{file: commit})
	store := sourceeditsfake.New()
	id, err := store.Save(t.Context(), domain.EditVersion{
		Source: "kubernetes",
		Commit: viewCommitA,
		Files:  []domain.EditedFile{{Path: file, Content: []byte(edited)}},
		Author: domain.EditByAgent,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	built := builtFrom("kube-apiserver", viewCommitA, viewDirA, false)
	built.Source.Build.Edit = id
	sources := &sourceList{}
	sources.set(built)
	kinds := kinddefinitionfake.New()
	deploy := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	rs := domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "ReplicaSet"}
	kinds.Add(deploy, domain.Position{File: file, Line: 3, Column: 6})
	kinds.Add(rs, domain.Position{File: file, Line: 5, Column: 6})
	d, err := usecase.NewNameDefinitions(sources, sourcebrowserfake.New(repo), kinds, flagdefinitionfake.New(),
		usecase.WithNameDefinitionsEdits(store))
	if err != nil {
		t.Fatal(err)
	}

	got, err := d.Kind(t.Context(), deploy)
	if err != nil {
		t.Fatal(err)
	}
	want := []usecase.SourceLink{{
		Position:  domain.Position{File: file, Line: 4, Column: 6},
		Permalink: viewRemote + "/blob/" + viewCommitA + "/" + file + "#L3",
	}}
	if !reflect.DeepEqual(got.Links, want) {
		t.Errorf("Kind on the edited version = %+v, want %+v", got.Links, want)
	}
	removed, err := d.Kind(t.Context(), rs)
	if err != nil || len(removed.Links) != 0 {
		t.Errorf("Kind whose line the version removed = %+v, %v, want no links", removed, err)
	}
}
