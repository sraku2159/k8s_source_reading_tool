package contract

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// LineInfoSourceFixture は LineInfoSource の契約テストの入力。
type LineInfoSourceFixture struct {
	Source   port.LineInfoSource
	Resolved domain.ResolvedSource
	File     string
	Line     int
	// WantPR は、その行の結果に含まれるべき PR の番号。
	WantPR int
}

// RunLineInfoSource は LineInfoSource の契約テスト。
func RunLineInfoSource(t *testing.T, newFixture func(t *testing.T) LineInfoSourceFixture) {
	t.Run("ForLine", func(t *testing.T) {
		f := newFixture(t)
		info, err := f.Source.ForLine(testContext(t), f.Resolved, f.File, f.Line)
		must(t, err, "ForLine")
		found := false
		for _, pr := range info.PullRequests {
			if pr.Number == f.WantPR {
				found = true
			}
			if pr.Number <= 0 || !isHTTPS(pr.URL) {
				t.Errorf("PR %+v has no number or no https URL", pr)
			}
			for _, k := range pr.KEPs {
				if k.Number <= 0 || !isHTTPS(k.URL) {
					t.Errorf("KEP %+v has no number or no https URL", k)
				}
			}
		}
		if !found {
			t.Errorf("ForLine lacks PR #%d: %+v", f.WantPR, info.PullRequests)
		}
		for _, d := range info.Docs {
			if !isHTTPS(d.URL) {
				t.Errorf("doc link %+v is not https", d)
			}
		}
	})

	t.Run("InvalidPath", func(t *testing.T) {
		f := newFixture(t)
		for _, p := range invalidPaths {
			_, err := f.Source.ForLine(testContext(t), f.Resolved, p, 1)
			expectErrorIs(t, err, domain.ErrInvalidPath, "ForLine("+strconv.Quote(p)+")")
		}
	})
}

// FeatureGateSourceFixture は FeatureGateSource の契約テストの入力。
type FeatureGateSourceFixture struct {
	Source    port.FeatureGateSource
	Component domain.ComponentName
	Resolved  domain.ResolvedSource
}

// RunFeatureGateSource は FeatureGateSource の契約テスト。
func RunFeatureGateSource(t *testing.T, newFixture func(t *testing.T) FeatureGateSourceFixture) {
	t.Run("ListAndGet", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		gates, err := f.Source.List(ctx, f.Component, f.Resolved)
		must(t, err, "List")
		if len(gates) == 0 {
			t.Fatal("List returned no feature gates")
		}
		names := map[string]bool{}
		for _, g := range gates {
			if g.Name == "" || names[g.Name] {
				t.Errorf("feature gate name %q is empty or duplicated", g.Name)
			}
			names[g.Name] = true
			if !g.Stage.Valid() {
				t.Errorf("feature gate %q has unknown stage %q", g.Name, g.Stage)
			}
			if g.KEP != nil && !isHTTPS(g.KEP.URL) {
				t.Errorf("feature gate %q has a KEP without https URL", g.Name)
			}
			if err := checkDefinition(g.Definition); err != nil {
				t.Errorf("feature gate %q: %v", g.Name, err)
			}
			got, err := f.Source.Get(ctx, g.Name, f.Resolved)
			must(t, err, "Get "+g.Name)
			if !reflect.DeepEqual(got, g) {
				t.Errorf("Get(%q) = %+v, want %+v", g.Name, got, g)
			}
		}
	})

	t.Run("GetUnknown", func(t *testing.T) {
		f := newFixture(t)
		_, err := f.Source.Get(testContext(t), "KaidokuContractUnknownGate", f.Resolved)
		expectErrorIs(t, err, domain.ErrNotFound, "Get an unknown feature gate")
	})
}

// checkDefinition は、定義の位置がゼロ値（分からない）か、リポジトリの中の正規化したパスと1以上の行と列かを確かめる。
func checkDefinition(p domain.Position) error {
	if p == (domain.Position{}) {
		return nil
	}
	clean, err := domain.CleanRepoPath(p.File)
	if err != nil || clean != p.File {
		return fmt.Errorf("definition file %q is not a clean repository path", p.File)
	}
	if p.Line < 1 || p.Column < 1 {
		return fmt.Errorf("definition %s has line %d and column %d, want both 1 or more", p.File, p.Line, p.Column)
	}
	return nil
}

// FlagDocSourceFixture は FlagDocSource の契約テストの入力。
type FlagDocSourceFixture struct {
	Source    port.FlagDocSource
	Component domain.ComponentName
	Resolved  domain.ResolvedSource
}

// RunFlagDocSource は FlagDocSource の契約テスト。
func RunFlagDocSource(t *testing.T, newFixture func(t *testing.T) FlagDocSourceFixture) {
	t.Run("Flags", func(t *testing.T) {
		f := newFixture(t)
		flags, err := f.Source.Flags(testContext(t), f.Component, f.Resolved)
		must(t, err, "Flags")
		if len(flags) == 0 {
			t.Fatal("Flags returned no flags")
		}
		names := map[string]bool{}
		for _, fl := range flags {
			if fl.Name == "" || strings.HasPrefix(fl.Name, "-") || names[fl.Name] {
				t.Errorf("flag name %q is empty, starts with '-', or is duplicated", fl.Name)
			}
			names[fl.Name] = true
			if fl.Section == "" {
				t.Errorf("flag %q has no section", fl.Name)
			}
		}
	})
}

// TranslatorFixture は Translator の契約テストの入力。
type TranslatorFixture struct {
	Translator port.Translator
	// English は翻訳する英語の文。
	English string
}

// RunTranslator は Translator の契約テスト。
func RunTranslator(t *testing.T, newFixture func(t *testing.T) TranslatorFixture) {
	t.Run("EnglishToJapanese", func(t *testing.T) {
		f := newFixture(t)
		tr, err := f.Translator.Translate(testContext(t), f.English, domain.LanguageEnglish, domain.LanguageJapanese)
		must(t, err, "Translate")
		if tr.Source != f.English || tr.Text == "" || tr.Text == f.English {
			t.Errorf("Translate = %+v, want a non-empty translation that keeps the source", tr)
		}
		if tr.From != domain.LanguageEnglish || tr.To != domain.LanguageJapanese {
			t.Errorf("Translate languages = %s -> %s", tr.From, tr.To)
		}
	})

	t.Run("SameLanguage", func(t *testing.T) {
		f := newFixture(t)
		tr, err := f.Translator.Translate(testContext(t), f.English, domain.LanguageEnglish, domain.LanguageEnglish)
		must(t, err, "Translate")
		if tr.Text != f.English || tr.Source != f.English {
			t.Errorf("Translate to the same language = %+v, want the text unchanged", tr)
		}
	})

	t.Run("Empty", func(t *testing.T) {
		f := newFixture(t)
		tr, err := f.Translator.Translate(testContext(t), "", domain.LanguageEnglish, domain.LanguageJapanese)
		must(t, err, "Translate")
		if tr.Text != "" {
			t.Errorf("Translate of an empty text = %q", tr.Text)
		}
	})
}

func isHTTPS(u string) bool { return strings.HasPrefix(u, "https://") }
