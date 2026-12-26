package usecasetest_test

import (
	"context"
	"testing"

	componentcatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	flagdocfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/flagdocsource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// settingsSourceList は usecase.SettingsSource のフェイク。sourceList の行に、空の設定値を返す。
type settingsSourceList struct{ *sourceList }

func (settingsSourceList) ComponentSettings(domain.ComponentName) domain.Settings {
	return domain.Settings{}
}

// notRunning は、動いていない（起動時に読み込んだ値が分からない）LoadedSettingsSource。
type notRunning struct{}

func (notRunning) LoadedSettings(context.Context, domain.ComponentName) (domain.Settings, error) {
	return domain.Settings{}, domain.ErrNotReady
}

// gateDefinitionsOnEditedVersion は、gatedFile を書き換えたバージョンを重ねて kube-apiserver をビルドした状態で、設定のページの
// feature gate の定義の位置を返す。withEdits が false なら WithSettingsEdits を渡さない。
func gateDefinitionsOnEditedVersion(t *testing.T, edited string, withEdits bool) map[string]domain.Position {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{gatedFile: gatedCommitBody})
	store := sourceeditsfake.New()
	id, err := store.Save(t.Context(), domain.EditVersion{
		Source: "kubernetes",
		Commit: viewCommitA,
		Files:  []domain.EditedFile{{Path: gatedFile, Content: []byte(edited)}},
		Author: domain.EditByAgent,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	built := builtFrom("kube-apiserver", viewCommitA, viewDirA, false)
	built.Source.Build.Edit = id
	sources := settingsSourceList{&sourceList{}}
	sources.set(built)
	catalog, err := componentcatalogfake.New(componentcatalogfake.ControlPlane()...)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	gates := featuregatefake.New()
	// 2つの定義を同じファイルに置き、ファイルを1回読むだけで両方を移せることも通す。
	gates.Add(domain.FeatureGate{Name: "PodLevelResources", Stage: domain.StageBeta, Definition: gatedDefinition}, "kube-apiserver")
	gates.Add(domain.FeatureGate{Name: "SecondGate", Stage: domain.StageAlpha, Definition: domain.Position{File: gatedFile, Line: 1, Column: 1}}, "kube-apiserver")
	gates.Add(domain.FeatureGate{Name: "UnknownDefinition", Stage: domain.StageAlpha}, "kube-apiserver")
	var opts []usecase.ComponentSettingsOption
	if withEdits {
		opts = append(opts, usecase.WithSettingsEdits(sourcebrowserfake.New(repo), store))
	}
	view, err := usecase.NewComponentSettingsView(sources, catalog, flagdocfake.New(), gates, notRunning{}, opts...)
	if err != nil {
		t.Fatalf("NewComponentSettingsView: %v", err)
	}
	got, err := view.Get(t.Context(), "kube-apiserver")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	out := map[string]domain.Position{}
	for _, g := range got.FeatureGates {
		out[g.Gate.Name] = g.Gate.Definition
	}
	return out
}

// TestComponentSettingsFeatureGateDefinitionsOnTheEditedVersion は、書き換えのバージョンを重ねてビルドしたとき、設定のページの
// feature gate の定義の位置をバージョンの中身の行に移すことを確かめる（読む画面はバージョンの中身でファイルを開くため。#534）。
func TestComponentSettingsFeatureGateDefinitionsOnTheEditedVersion(t *testing.T) {
	got := gateDefinitionsOnEditedVersion(t, gatedEditedBody, true)
	// gatedEditedBody は3行目を足したので、元の4行目は5行目になる。1行目は動かない。
	if want := (domain.Position{File: gatedFile, Line: 5, Column: 2}); got["PodLevelResources"] != want {
		t.Errorf("PodLevelResources definition = %+v, want %+v", got["PodLevelResources"], want)
	}
	if want := (domain.Position{File: gatedFile, Line: 1, Column: 1}); got["SecondGate"] != want {
		t.Errorf("SecondGate definition = %+v, want %+v", got["SecondGate"], want)
	}
	if got["UnknownDefinition"] != (domain.Position{}) {
		t.Errorf("a gate with no definition got %+v, want the zero value", got["UnknownDefinition"])
	}
}

// TestComponentSettingsFeatureGateDefinitionOnARemovedLine は、バージョンで消した行にある定義を、分からない（ゼロ値）にする
// ことを確かめる（コミットの行のまま出すと、バージョンの中身の別の行を指してしまうため）。
func TestComponentSettingsFeatureGateDefinitionOnARemovedLine(t *testing.T) {
	// 元の4行目（PodLevelResources の行）を消したバージョン。
	removed := "package pod\n\nfunc dropDisabled() {\n\t\treturn\n\t}\n}\n"
	got := gateDefinitionsOnEditedVersion(t, removed, true)
	if got["PodLevelResources"] != (domain.Position{}) {
		t.Errorf("definition on a removed line = %+v, want the zero value", got["PodLevelResources"])
	}
}

// TestComponentSettingsFeatureGateDefinitionsWithoutEdits は、WithSettingsEdits を渡さなければ、これまでどおり
// コミットの行で返すことを確かめる。
func TestComponentSettingsFeatureGateDefinitionsWithoutEdits(t *testing.T) {
	got := gateDefinitionsOnEditedVersion(t, gatedEditedBody, false)
	if got["PodLevelResources"] != gatedDefinition {
		t.Errorf("PodLevelResources definition = %+v, want the commit line %+v", got["PodLevelResources"], gatedDefinition)
	}
}
