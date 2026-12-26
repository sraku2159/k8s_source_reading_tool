package usecasetest_test

import (
	"errors"
	"slices"
	"testing"

	codenavigatorfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/fake"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

func tokenAt(line, column, length int, kind domain.SourceTokenKind) domain.SourceToken {
	return domain.SourceToken{Line: line, Column: column, Length: length, Kind: kind}
}

// commitMainTokens は、コミットの viewMainFile（viewCommitMain）の語の一部。
var commitMainTokens = []domain.SourceToken{
	tokenAt(1, 1, 7, domain.SourceTokenKeyword),
	tokenAt(3, 1, 4, domain.SourceTokenKeyword),
	tokenAt(3, 6, 4, domain.SourceTokenFunction),
	tokenAt(4, 2, 7, domain.SourceTokenPackage),
	tokenAt(4, 10, 3, domain.SourceTokenFunction),
}

// TestSourceViewTokensOfTheCommit は、書き換えのバージョンを重ねていないコンポーネントの語を、そのまま返すことを確かめる
// （docs/decisions/0034-source-token-colors.md）。
func TestSourceViewTokensOfTheCommit(t *testing.T) {
	edits := sourceeditsfake.New()
	var made *codenavigatorfake.Classifying
	view, _ := editedView(t, edits, editedSetup{edits: edits, navigators: func(string) (port.CodeNavigator, error) {
		made = codenavigatorfake.NewClassifying()
		if err := made.Classifier.Set(viewMainFile, commitMainTokens); err != nil {
			return nil, err
		}
		return made, nil
	}})
	got, err := view.Tokens(t.Context(), "kube-scheduler", viewMainFile)
	if err != nil {
		t.Fatalf("Tokens: %v", err)
	}
	if !slices.Equal(got, commitMainTokens) {
		t.Errorf("Tokens = %+v, want %+v", got, commitMainTokens)
	}
	if _, err := view.Tokens(t.Context(), "kube-scheduler", "../outside.go"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("Tokens(../outside.go): err = %v, want ErrInvalidPath", err)
	}
	if _, err := view.Tokens(t.Context(), "kube-controller-manager", viewMainFile); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Tokens of a component without a build: err = %v, want ErrNotFound", err)
	}
	if _, err := view.Tokens(t.Context(), "kube-scheduler", viewOtherFile); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Tokens of a file the classifier does not know: err = %v, want ErrNotFound", err)
	}
}

// TestSourceViewTokensMovedToTheEditedVersion は、CodeNavigator が port.BufferOverrider を満たさないとき、
// コミットの中身の語を、バージョンの中身の行に移すことを確かめる。バージョンで足した行の語はなく、バージョンで足したファイルは空を返す。
func TestSourceViewTokensMovedToTheEditedVersion(t *testing.T) {
	edits := sourceeditsfake.New()
	view, _ := editedView(t, edits, editedSetup{edits: edits, navigators: func(string) (port.CodeNavigator, error) {
		n := codenavigatorfake.NewClassifying()
		if err := n.Classifier.Set(viewMainFile, commitMainTokens); err != nil {
			return nil, err
		}
		return n, nil
	}})
	got, err := view.Tokens(t.Context(), "kube-apiserver", viewMainFile)
	if err != nil {
		t.Fatalf("Tokens: %v", err)
	}
	// viewEditedMain は3行目に1行足したので、3行目からあとの語は1行下になる。
	want := []domain.SourceToken{
		tokenAt(1, 1, 7, domain.SourceTokenKeyword),
		tokenAt(4, 1, 4, domain.SourceTokenKeyword),
		tokenAt(4, 6, 4, domain.SourceTokenFunction),
		tokenAt(5, 2, 7, domain.SourceTokenPackage),
		tokenAt(5, 10, 3, domain.SourceTokenFunction),
	}
	if !slices.Equal(got, want) {
		t.Errorf("Tokens = %+v, want %+v", got, want)
	}
	added, err := view.Tokens(t.Context(), "kube-apiserver", viewAddedFile)
	if err != nil || len(added) != 0 {
		t.Errorf("Tokens of the added file = %+v, %v, want none", added, err)
	}
}

// TestSourceViewTokensWithOverrides は、CodeNavigator が port.BufferOverrider も満たすとき、バージョンの中身を読ませてから
// 聞き、語をそのまま返すことを確かめる。
func TestSourceViewTokensWithOverrides(t *testing.T) {
	edits := sourceeditsfake.New()
	editedTokens := []domain.SourceToken{tokenAt(3, 1, 30, domain.SourceTokenComment), tokenAt(5, 10, 3, domain.SourceTokenFunction)}
	var made *codenavigatorfake.OverridingClassifying
	view, _ := editedView(t, edits, editedSetup{edits: edits, navigators: func(string) (port.CodeNavigator, error) {
		made = codenavigatorfake.NewOverridingClassifying()
		if err := made.Classifier.Set(viewMainFile, editedTokens); err != nil {
			return nil, err
		}
		return made, nil
	}})
	got, err := view.Tokens(t.Context(), "kube-apiserver", viewMainFile)
	if err != nil {
		t.Fatalf("Tokens: %v", err)
	}
	if !slices.Equal(got, editedTokens) {
		t.Errorf("Tokens = %+v, want %+v", got, editedTokens)
	}
	if content, ok := made.Overrider.Content(viewMainFile); !ok || string(content) != viewEditedMain {
		t.Errorf("content given to the navigator = %q (%v), want the edited version", content, ok)
	}
}

// TestSourceViewTokensWithoutAClassifier は、CodeNavigator が port.TokenClassifier を満たさなければ、空を返す
// （画面は色分けをしない）ことを確かめる。
func TestSourceViewTokensWithoutAClassifier(t *testing.T) {
	edits := sourceeditsfake.New()
	view, _ := editedView(t, edits, editedSetup{edits: edits})
	got, err := view.Tokens(t.Context(), "kube-scheduler", viewMainFile)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("Tokens = %+v, %v, want an empty list", got, err)
	}
}
