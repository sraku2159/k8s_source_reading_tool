// Package docsformat は、公式ドキュメント（kubernetes/website）の読み方（domain.DocsFormat）の組み込みの定義を、同梱の
// ファイル（docs.yaml）で持つ（docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#834）。docs の取り出し元
// （docssource/git）と「使い方」のタブのユースケース（usecase.UsageDocs）に、同じ読み方を渡す。
package docsformat

import (
	_ "embed"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// Kind は、公式ドキュメントの読み方を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。1つのファイルで、読み方をまるごと置き換える。
func Kind() definitions.Kind[domain.DocsFormat] { return definitions.Whole("docs", Builtin, Load) }

// docsYAML は、組み込みの読み方の定義（api/catalog/v1/docs.proto の DocsCatalog を YAML で書いたもの）。
//
//go:embed docs.yaml
var docsYAML []byte

// Builtin は、組み込みの読み方（docs.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのはプログラムの
// エラーなので（テストで確かめる）、そのときは panic する。
func Builtin() domain.DocsFormat {
	f, err := Load(docsYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in docs format (docs.yaml): %v", err))
	}
	return f
}

// Load は、DocsCatalog を YAML か JSON（protojson）で書いたファイルの中身を、読み方に直す。知らない項目と、
// domain.DocsFormat の Validate を通らないものはエラーにする。
func Load(b []byte) (domain.DocsFormat, error) {
	var c catalogv1.DocsCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return domain.DocsFormat{}, fmt.Errorf("docs format: %w", err)
	}
	f := domain.DocsFormat{Branches: c.GetBranches()}
	for _, l := range c.GetLayouts() {
		f.Layouts = append(f.Layouts, layoutFromProto(l))
	}
	if err := f.Validate(); err != nil {
		return domain.DocsFormat{}, fmt.Errorf("docs format: %w", err)
	}
	return f, nil
}

func layoutFromProto(p *catalogv1.DocsLayout) domain.DocsLayout {
	l := domain.DocsLayout{
		Syntax:           domain.DocSyntax(p.GetSyntax()),
		PagesDir:         p.GetPagesDir(),
		ExamplesDir:      p.GetExamplesDir(),
		ExampleFiles:     p.GetExampleFiles(),
		IncludesDir:      p.GetIncludesDir(),
		GlossaryDir:      p.GetGlossaryDir(),
		ExcludedDirs:     p.GetExcludedDirs(),
		FlagPages:        p.GetFlagPages(),
		FeatureGatePages: p.GetFeatureGatePages(),
	}
	for _, sc := range p.GetShortcodes() {
		l.Shortcodes = append(l.Shortcodes, domain.DocShortcode{
			Name:     sc.GetName(),
			Render:   domain.DocRender(sc.GetRender()),
			Label:    sc.GetLabel(),
			Language: sc.GetLanguage(),
		})
	}
	for _, h := range p.GetHeadings() {
		l.Headings = append(l.Headings, domain.DocHeading{Name: h.GetName(), Text: h.GetText()})
	}
	for _, v := range p.GetVariables() {
		l.Variables = append(l.Variables, domain.DocVariable{Name: v.GetName(), Value: v.GetValue()})
	}
	return l
}
