package usecasetest_test

import (
	"errors"
	"testing"

	featuregatefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/featuregatesource/fake"
	lineinfofake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	gatedLine = "\tif !utilfeature.DefaultFeatureGate.Enabled(features.PodLevelResources) {\n"
	// gatedCommitBody は、コミットの gatedFile。4行目で PodLevelResources を判定する。
	gatedCommitBody = "package pod\n\nfunc dropDisabled() {\n" + gatedLine + "\t\treturn\n\t}\n}\n"
	// gatedEditedBody は、バージョンの gatedFile。3行目を足したので、元の4行目は5行目になる。8行目で別の feature gate を
	// 判定する行を足した。
	gatedEditedBody = "package pod\n\n// added in the reading screen\nfunc dropDisabled() {\n" + gatedLine + "\t\treturn\n\t}\n" +
		"\t_ = utilfeature.DefaultFeatureGate.Enabled(features.InPlacePodVerticalScaling)\n}\n"
	gatedAddedFile = "pkg/registry/core/pod/added.go"
	gatedAddedBody = "package pod\n\nvar _ = utilfeature.DefaultFeatureGate.Enabled(features.InPlacePodVerticalScaling)\n"
)

// gatedDefinition は、フェイクの PodLevelResources の定義の位置（コミットの gatedFile の4行目）。
var gatedDefinition = domain.Position{File: gatedFile, Line: 4, Column: 2}

// editedLineDetails は、gatedFile を書き換え、gatedAddedFile を足したバージョンを重ねて kube-apiserver をビルドした行で、
// LineDetails を返す。pick がバージョンを残した保存先から選んだものを WithLineDetailsEdits で渡す（pick が nil なら渡さない）。
func editedLineDetails(t *testing.T, pick func(*sourceeditsfake.Edits) port.SourceEdits) (*usecase.LineDetails, *lineinfofake.Source) {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{gatedFile: gatedCommitBody})
	store := sourceeditsfake.New()
	id, err := store.Save(t.Context(), domain.EditVersion{
		Source: "kubernetes",
		Commit: viewCommitA,
		Files: []domain.EditedFile{
			{Path: gatedFile, Content: []byte(gatedEditedBody)},
			{Path: gatedAddedFile, Content: []byte(gatedAddedBody)},
		},
		Author: domain.EditByAgent,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	built := builtFrom("kube-apiserver", viewCommitA, viewDirA, false)
	built.Source.Build.Edit = id
	sources := &sourceList{}
	sources.set(built)
	info := lineinfofake.New()
	gates := featuregatefake.New()
	// 定義の位置をバージョンで動かす行に置いて、バージョンの行に移すことを確かめる（本当の定義は features のパッケージにある）。
	gates.Add(domain.FeatureGate{Name: "PodLevelResources", Stage: domain.StageBeta, Definition: gatedDefinition}, "kube-apiserver")
	gates.Add(domain.FeatureGate{Name: "InPlacePodVerticalScaling", Stage: domain.StageBeta}, "kube-apiserver")
	var opts []usecase.LineDetailsOption
	if pick != nil {
		opts = append(opts, usecase.WithLineDetailsEdits(pick(store)))
	}
	details, err := usecase.NewLineDetails(sources, sourcebrowserfake.New(repo), info, gates, opts...)
	if err != nil {
		t.Fatalf("NewLineDetails: %v", err)
	}
	return details, info
}

// TestLineDetailsInfoOnTheEditedVersion は、バージョンで書き換えたファイルの行を、書き換えの前の行に戻して PR を問い合わせ、
// バージョンで足した行には何も返さないことを確かめる。
func TestLineDetailsInfoOnTheEditedVersion(t *testing.T) {
	details, info := editedLineDetails(t, theStore)
	pr := domain.LineInfo{PullRequests: []domain.PullRequest{{Number: 123456, Title: "Add pod level resources"}}}
	info.Set(viewCommitA, gatedFile, 4, pr)
	// 元の3行目にも PR を登録して、バージョンの3行目（足した行）を元の3行目として問い合わせないことを確かめる。
	// バージョンで足したファイルの3行目にも登録して、コミットにないファイルを問い合わせないことを確かめる。
	info.Set(viewCommitA, gatedFile, 3, domain.LineInfo{PullRequests: []domain.PullRequest{{Number: 1}}})
	info.Set(viewCommitA, gatedAddedFile, 3, domain.LineInfo{PullRequests: []domain.PullRequest{{Number: 2}}})
	ctx := t.Context()

	for _, c := range []struct {
		name string
		file string
		line int
		want int // 返る PR の番号。0 なら PR なし。
	}{
		{"line the version moved", gatedFile, 5, 123456},
		{"line the version added", gatedFile, 3, 0},
		{"file the version added", gatedAddedFile, 3, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := details.Info(ctx, "kube-apiserver", c.file, c.line)
			if err != nil {
				t.Fatalf("Info: %v", err)
			}
			number := 0
			if len(got.PullRequests) > 0 {
				number = got.PullRequests[0].Number
			}
			if number != c.want || len(got.PullRequests) > 1 {
				t.Errorf("Info: got %+v, want PR %d", got, c.want)
			}
		})
	}
}

// theStore は、バージョンを残した保存先をそのまま渡す。
func theStore(store *sourceeditsfake.Edits) port.SourceEdits { return store }

// TestLineDetailsWithoutEditsAnswersTheCommit は、保存先を渡さなければ、バージョンを重ねたコンポーネントでも行をコミットの
// 行のまま問い合わせることを確かめる。
func TestLineDetailsWithoutEditsAnswersTheCommit(t *testing.T) {
	details, info := editedLineDetails(t, nil)
	info.Set(viewCommitA, gatedFile, 4, domain.LineInfo{PullRequests: []domain.PullRequest{{Number: 123456}}})
	ctx := t.Context()
	got, err := details.Info(ctx, "kube-apiserver", gatedFile, 4)
	if err != nil || len(got.PullRequests) != 1 || got.PullRequests[0].Number != 123456 {
		t.Errorf("Info: got %+v, %v, want PR 123456", got, err)
	}
	gates, err := details.FeatureGates(ctx, "kube-apiserver", gatedFile, 4)
	if err != nil || len(gates) != 1 || gates[0].Name != "PodLevelResources" || gates[0].Definition != gatedDefinition {
		t.Errorf("FeatureGates: got %+v, %v, want PodLevelResources defined at %v", gates, err, gatedDefinition)
	}
}

// TestLineDetailsFeatureGatesOnTheEditedVersion は、バージョンで書き換えたファイルと足したファイルでは、バージョンの中身の行から
// feature gate を探すことを確かめる。
func TestLineDetailsFeatureGatesOnTheEditedVersion(t *testing.T) {
	details, _ := editedLineDetails(t, theStore)
	ctx := t.Context()
	for _, c := range []struct {
		name string
		file string
		line int
		want string // 返る feature gate の名前。空なら返らない。
	}{
		{"line the version moved", gatedFile, 5, "PodLevelResources"},
		{"line the version added", gatedFile, 8, "InPlacePodVerticalScaling"},
		{"commit line number that the version moved", gatedFile, 4, ""},
		{"file the version added", gatedAddedFile, 3, "InPlacePodVerticalScaling"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := details.FeatureGates(ctx, "kube-apiserver", c.file, c.line)
			if err != nil {
				t.Fatalf("FeatureGates: %v", err)
			}
			name := ""
			if len(got) > 0 {
				name = got[0].Name
			}
			if name != c.want || len(got) > 1 {
				t.Errorf("FeatureGates: got %+v, want %q", got, c.want)
			}
		})
	}
	// 定義の位置もバージョンの行に移す（バージョンで1行足したので、コミットの4行目は5行目になる）。
	got, err := details.FeatureGates(ctx, "kube-apiserver", gatedFile, 5)
	want := domain.Position{File: gatedFile, Line: 5, Column: 2}
	if err != nil || len(got) != 1 || got[0].Definition != want {
		t.Errorf("FeatureGates definition on the edited version: got %+v, %v, want %v", got, err, want)
	}
}

// TestLineDetailsEditedVersionCannotBeRead は、重ねたバージョンを読めないとき、コミットの行で黙って答えずに知らせることを
// 確かめる。
func TestLineDetailsEditedVersionCannotBeRead(t *testing.T) {
	details, _ := editedLineDetails(t, func(*sourceeditsfake.Edits) port.SourceEdits { return brokenEdits{} })
	ctx := t.Context()
	if _, err := details.Info(ctx, "kube-apiserver", gatedFile, 5); !errors.Is(err, errBroken) {
		t.Errorf("Info: got %v, want errBroken", err)
	}
	if _, err := details.FeatureGates(ctx, "kube-apiserver", gatedFile, 5); !errors.Is(err, errBroken) {
		t.Errorf("FeatureGates: got %v, want errBroken", err)
	}
}
