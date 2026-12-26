package kubernetes

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// builtinYAML は、組み込みの定義（api/catalog/v1/kubernetesbuild.proto の KubernetesBuildDefinition を YAML で書いたもの）。
//
//go:embed kubernetes.yaml
var builtinYAML []byte

// Definition は、Kubernetes のビルドのうち、参照先のバージョンで変わる所。Builtin か LoadDefinition で作る。
type Definition struct {
	// DebugVariants は、デバッグ用のビルドのしかたの候補を、試す順に並べたもの。
	DebugVariants []domain.Candidate[DebugBuild]
	// Overlays は、書き換えたソースを make に渡す方法の候補を、試す順に並べたもの。
	Overlays []domain.Candidate[OverlayMode]
}

// DebugBuild は、最適化とインライン化を無効にし、デバッグ情報を残してビルドするときの、make の動かし方。
type DebugBuild struct {
	// Vars は、make に渡す変数（KEY=VALUE）。
	Vars []string
	// StandardLibrary は、標準ライブラリを用意する方法。
	StandardLibrary StandardLibraryMode
	// KeepSymbols は、make が固定で付ける -s -w を打ち消す方法。
	KeepSymbols KeepSymbolsMode
}

// StandardLibraryMode は、標準ライブラリを用意する実装の名前。
type StandardLibraryMode string

const (
	// StandardLibraryShared は、何も用意しない。make は、使う Go のものを使う。
	StandardLibraryShared StandardLibraryMode = ""
	// StandardLibraryIsolated は、ソースごとの専用の GOROOT に用意してから make を動かす（goroot.Command）。
	StandardLibraryIsolated StandardLibraryMode = "isolated-goroot"
)

// KeepSymbolsMode は、make が固定で付ける、デバッグ情報を消す引数（-s -w）を打ち消す実装の名前。
type KeepSymbolsMode string

const (
	// KeepSymbolsDefault は、何もしない（make が付けないか、Vars で外せる）。
	KeepSymbolsDefault KeepSymbolsMode = ""
	// KeepSymbolsAfterTreeState は、KUBE_GIT_TREE_STATE の値のあとに、打ち消す引数を続ける（versionEnv）。
	KeepSymbolsAfterTreeState KeepSymbolsMode = "after-tree-state"
)

// OverlayMode は、書き換えたソースを make に渡す方法の実装の名前。
type OverlayMode string

const (
	// OverlayGOFLAGS は、環境変数 GOFLAGS で -overlay=<パス> を go のコマンドに渡す。
	OverlayGOFLAGS OverlayMode = "goflags"
	// OverlayUnsupported は、書き換えたソースをビルドできない。
	OverlayUnsupported OverlayMode = "unsupported"
)

// allowedVars は、定義に書ける make の変数と、その値に空白で区切って書ける引数。GOLDFLAGS に -extld などを書けると、定義から任意の
// コマンドを動かせるので、変数ごとに使う引数だけを許す。WHAT と GOFLAGS は、計画が自分で決めるので書けない。
var allowedVars = map[string][]string{
	"DBG":       {"1"},
	"GOLDFLAGS": nil, // 空だけ
	"GOGCFLAGS": {"all=-N", "-N", "-l", "-D", "-trimpath=", "runtime="},
	// v1.14 以前の make は、GOFLAGS をシェルの eval で引数の並びにする。空白を含む引数を1つにするため、引用符も書く。
	"GOFLAGS": {"'-gcflags=all=-N", "-l'"},
	// make は、引数で渡した変数を環境変数にもして go に渡す。
	"CGO_ENABLED": {"0"},
}

// Builtin は、組み込みの定義（kubernetes.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのはプログラムの
// エラーなので（テストで確かめる）、そのときは panic する。
func Builtin() Definition {
	d, err := LoadDefinition(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in Kubernetes build definition (kubernetes.yaml): %v", err))
	}
	return d
}

// Kind は、この定義を外のファイル（ディレクトリの kubernetes-build/*.yaml）で置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。
func Kind() definitions.Kind[Definition] {
	return definitions.Whole("kubernetes-build", Builtin, LoadDefinition)
}

// LoadDefinition は、KubernetesBuildDefinition を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目、
// 知らない事実、書けない make の変数はエラーにする。
func LoadDefinition(b []byte) (Definition, error) {
	var p catalogv1.KubernetesBuildDefinition
	if err := catalogpb.Unmarshal(b, &p); err != nil {
		return Definition{}, fmt.Errorf("kubernetes build definition: %w", err)
	}
	var d Definition
	for i, v := range p.GetDebugVariants() {
		when, err := catalogpb.Conditions(v.GetConditions())
		if err != nil {
			return Definition{}, fmt.Errorf("kubernetes build definition: debugVariants[%d] %q: %w", i, v.GetId(), err)
		}
		d.DebugVariants = append(d.DebugVariants, domain.Candidate[DebugBuild]{ID: v.GetId(), When: when, Value: DebugBuild{
			Vars:            slices.Clone(v.GetVars()),
			StandardLibrary: StandardLibraryMode(v.GetStandardLibrary()),
			KeepSymbols:     KeepSymbolsMode(v.GetKeepSymbols()),
		}})
	}
	for i, o := range p.GetOverlays() {
		when, err := catalogpb.Conditions(o.GetConditions())
		if err != nil {
			return Definition{}, fmt.Errorf("kubernetes build definition: overlays[%d] %q: %w", i, o.GetId(), err)
		}
		d.Overlays = append(d.Overlays, domain.Candidate[OverlayMode]{ID: o.GetId(), When: when, Value: OverlayMode(o.GetMode())})
	}
	if err := d.validate(); err != nil {
		return Definition{}, fmt.Errorf("kubernetes build definition: %w", err)
	}
	return d, nil
}

// validate は、定義の形を確かめる。
func (d Definition) validate() error {
	if len(d.DebugVariants) == 0 || len(d.Overlays) == 0 {
		return fmt.Errorf("needs debugVariants and overlays: %w", domain.ErrInvalidArgument)
	}
	if err := sourcefacts.ValidateCandidates(d.DebugVariants); err != nil {
		return fmt.Errorf("debugVariants: %w", err)
	}
	if err := sourcefacts.ValidateCandidates(d.Overlays); err != nil {
		return fmt.Errorf("overlays: %w", err)
	}
	for _, c := range d.DebugVariants {
		if err := c.Value.validate(); err != nil {
			return fmt.Errorf("debug variant %q: %w", c.ID, err)
		}
	}
	for _, c := range d.Overlays {
		if c.Value != OverlayGOFLAGS && c.Value != OverlayUnsupported {
			return fmt.Errorf("overlay %q: unknown mode %q: %w", c.ID, c.Value, domain.ErrInvalidArgument)
		}
	}
	return nil
}

func (b DebugBuild) validate() error {
	if m := b.StandardLibrary; m != StandardLibraryShared && m != StandardLibraryIsolated {
		return fmt.Errorf("unknown standardLibrary %q: %w", m, domain.ErrInvalidArgument)
	}
	if m := b.KeepSymbols; m != KeepSymbolsDefault && m != KeepSymbolsAfterTreeState {
		return fmt.Errorf("unknown keepSymbols %q: %w", m, domain.ErrInvalidArgument)
	}
	return validateVars(b.Vars)
}

// validateVars は、make の変数 vars が、allowedVars の変数と引数だけで、重ならないことを確かめる。
func validateVars(vars []string) error {
	seen := map[string]bool{}
	for _, v := range vars {
		key, value, ok := strings.Cut(v, "=")
		args, known := allowedVars[key]
		if !ok || !known || seen[key] {
			return fmt.Errorf("variable %q: write each of %s at most once, as KEY=VALUE: %w", v, strings.Join(slices.Sorted(maps.Keys(allowedVars)), ", "), domain.ErrInvalidArgument)
		}
		seen[key] = true
		if value == "" {
			continue
		}
		for arg := range strings.SplitSeq(value, " ") {
			if !slices.Contains(args, arg) {
				return fmt.Errorf("variable %q: %s does not take %q (allowed: %q): %w", v, key, arg, args, domain.ErrInvalidArgument)
			}
		}
	}
	return nil
}
