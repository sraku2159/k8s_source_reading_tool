package usecase

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// LineDetails は、ソースコードの閲覧（SourceView）で選んだ行の周辺情報を、そのコンポーネントをビルドした参照先で返す
// （Issue #380）。行を変更した PR とその KEP は port.LineInfoSource、行で判定している feature gate の参照先での
// デフォルト値、段階、KEP は port.FeatureGateSource から返す。2つは別に問い合わせるので、片方の取得元が失敗しても
// もう片方は返せる。
//
// コンポーネントのビルドに書き換えのバージョンを重ねていれば（WithLineDetailsEdits を渡したときだけ）、行は SourceView.Open で
// 開く中身（バージョンで書き換えたファイルならバージョンの中身）の行とみなす。
type LineDetails struct {
	sources SourceLister
	browser port.SourceBrowser
	info    port.LineInfoSource
	gates   port.FeatureGateSource
	edits   port.SourceEdits
}

// LineDetailsOption は、NewLineDetails に渡す任意の設定。
type LineDetailsOption func(*LineDetails)

// WithLineDetailsEdits は、書き換えのバージョンの保存先を渡す（SourceView の WithEdits と同じ保存先を渡す）。
func WithLineDetailsEdits(edits port.SourceEdits) LineDetailsOption {
	return func(d *LineDetails) { d.edits = edits }
}

// NewLineDetails は LineDetails を返す。入力に欠けがあれば error を返す。
func NewLineDetails(sources SourceLister, browser port.SourceBrowser, info port.LineInfoSource, gates port.FeatureGateSource, opts ...LineDetailsOption) (*LineDetails, error) {
	if sources == nil || browser == nil || info == nil || gates == nil {
		return nil, errors.New("line details: sources, browser, info and gates are required")
	}
	d := &LineDetails{sources: sources, browser: browser, info: info, gates: gates}
	for _, o := range opts {
		o(d)
	}
	return d, nil
}

// At は、sources のソースで答える LineDetails を返す（トレースを取ったときのソースなど）。
func (d *LineDetails) At(sources SourceLister) *LineDetails {
	at := *d
	at.sources = sources
	return &at
}

// Info は、component の参照先で path（リポジトリからの相対パス、SourcePage.Path）の line 行目を変更した PR と、
// その PR に書かれた KEP を返す。まだビルドしていないコンポーネントには domain.ErrNotFound を返す。
// バージョンで書き換えたファイルでは、行を書き換えの前の行に戻して問い合わせる。バージョンで書き換えた行と足した行は、どの PR も
// 変えていないので、空を返す。
func (d *LineDetails) Info(ctx context.Context, component domain.ComponentName, path string, line int) (domain.LineInfo, error) {
	build, p, err := d.locate(component, path, line)
	if err != nil {
		return domain.LineInfo{}, err
	}
	ver, err := editVersionOf(ctx, d.edits, build)
	if err != nil {
		return domain.LineInfo{}, fmt.Errorf("line details: %s: %w", component, err)
	}
	if f, ok := ver.File(p); ok {
		lines, err := editedLineMap(ctx, d.browser, build.Resolved, f)
		if err != nil {
			return domain.LineInfo{}, fmt.Errorf("line details: %s %s: %w", component, p, err)
		}
		if line, ok = lines.Backward(line); !ok {
			return domain.LineInfo{}, nil
		}
	}
	info, err := d.info.ForLine(ctx, build.Resolved, p, line)
	if err != nil {
		return domain.LineInfo{}, fmt.Errorf("line details: %s %s:%d: %w", component, p, line, err)
	}
	return info, nil
}

// FeatureGates は、component の参照先で path の line 行目が判定している feature gate を、行に出てくる順に返す。
// 判定していなければ空を返す。行の中の `.Enabled(<パッケージ>.<名前>)` の形の名前（FeatureGateNames）のうち、
// 参照先の feature gate として引けたものだけを返し、引けない名前（domain.ErrNotFound）は feature gate ではないとみなす。
// 行がファイルの外なら domain.ErrInvalidArgument を返す。バージョンで書き換えたファイルでは、バージョンの中身の行を読む。
// feature gate の定義の位置も、バージョンの中身の行に移す。
func (d *LineDetails) FeatureGates(ctx context.Context, component domain.ComponentName, path string, line int) ([]domain.FeatureGate, error) {
	build, p, err := d.locate(component, path, line)
	if err != nil {
		return nil, err
	}
	src := build.Resolved
	ver, err := editVersionOf(ctx, d.edits, build)
	if err != nil {
		return nil, fmt.Errorf("line details: %s: %w", component, err)
	}
	var content []byte
	if f, ok := ver.File(p); ok {
		content = f.Content
	} else if content, err = d.browser.ReadFile(ctx, src, p); err != nil {
		return nil, fmt.Errorf("line details: %s %s: %w", component, p, err)
	}
	text, ok := lineOf(content, line)
	if !ok {
		return nil, fmt.Errorf("line details: %s %s has no line %d: %w", component, p, line, domain.ErrInvalidArgument)
	}
	var out []domain.FeatureGate
	for _, name := range FeatureGateNames(text) {
		g, err := d.gates.Get(ctx, name, src)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("line details: feature gate %s: %w", name, err)
		}
		if g.Definition != (domain.Position{}) {
			// バージョンで消した行なら、forwardPosition はゼロ値（分からない）を返す。
			def, _, err := forwardPosition(ctx, d.browser, src, ver, g.Definition)
			if err != nil {
				return nil, fmt.Errorf("line details: definition of feature gate %s: %w", name, err)
			}
			g.Definition = def
		}
		out = append(out, g)
	}
	return out, nil
}

// locate は、component の最後のビルドのソースと、確かめた path を返す。
func (d *LineDetails) locate(component domain.ComponentName, path string, line int) (domain.BuildSource, string, error) {
	if line < 1 {
		return domain.BuildSource{}, "", fmt.Errorf("line details: line %d: %w", line, domain.ErrInvalidArgument)
	}
	build, err := lastBuild(d.sources, component)
	if err != nil {
		return domain.BuildSource{}, "", fmt.Errorf("line details: %w", err)
	}
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return domain.BuildSource{}, "", fmt.Errorf("line details: %s: %w", component, err)
	}
	return build, p, nil
}

// featureGateCheck は、feature gate を判定する呼び出し `.Enabled(<パッケージ>.<名前>)` と `.Enabled(<名前>)`。
// Kubernetes の feature gate の名前は大文字で始まる（例: utilfeature.DefaultFeatureGate.Enabled(features.PodLevelResources)）。
var featureGateCheck = regexp.MustCompile(`\.Enabled\(\s*(?:[A-Za-z_][A-Za-z0-9_]*\.)?([A-Z][A-Za-z0-9_]*)\s*\)`)

// FeatureGateNames は、ソースコードの1行の中で feature gate を判定している呼び出しから、feature gate の名前を
// 出てくる順に重なりなく返す。名前が feature gate として定義されているかは確かめない。
func FeatureGateNames(line string) []string {
	var names []string
	seen := map[string]bool{}
	for _, m := range featureGateCheck.FindAllStringSubmatch(line, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			names = append(names, m[1])
		}
	}
	return names
}

// lineOf は content の line 行目（1 から数える）を、改行を除いて返す。
func lineOf(content []byte, line int) (string, bool) {
	for i := 1; ; i++ {
		head, rest, found := bytes.Cut(content, []byte("\n"))
		if i == line {
			return string(bytes.TrimSuffix(head, []byte("\r"))), found || len(head) > 0
		}
		if !found {
			return "", false
		}
		content = rest
	}
}
