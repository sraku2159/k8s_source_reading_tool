// Package kubernetes は port.Builder の実装。Kubernetes のリポジトリの `make` でコンポーネントをビルドする計画を返す。
package kubernetes

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/internal/goroot"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/misego"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。domain.ComponentDefinition.Builder にこの名前を書くと、この実装を使う。
const Name = "kubernetes"

// OutputDir は、Kubernetes の make がバイナリとビルドのキャッシュを置く、ソースの直下のディレクトリ。
const OutputDir = "_output"

// Builder は port.Builder の実装。target を `cmd/<名前>`（例: cmd/kube-apiserver）として、
// `mise exec go@<バージョン> -- make WHAT=<target> DBG=1` でビルドする計画を返す。v1.24 以前は DBG=1 の代わりか追加の変数を渡し、
// v1.10 以前は make の前に標準ライブラリを用意する（kubernetes.yaml の debugVariants）。Go 1.8 以前では、mise が Go を入れられる
// ように、mise exec に GOROOT も渡す（misego.Exec）。
//
// DBG=1 は、最適化とインライン化を無効にし（-gcflags=all=-N -l）、記号表とデバッグ情報を残す
// （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L941）。
//
// バイナリは <ソースコードのディレクトリ>/_output/bin/<名前> にする。make はバイナリを
// _output/local/bin/<os>/<arch>/ に置き、ビルドしたマシンの os と arch の側を指す _output/bin のシンボリックリンクを
// 作る（https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L670-L673）。
// 計画を実行するマシンとコンポーネントを起動するマシンは同じなので、os と arch を含まない側のパスを使う。
// 場所が make の出力と一致することは、build tag `k8sbuild` のテストで v1.36.0 と v1.37.0 を使って確かめる。
//
// 前提と、確かめた制約（`internal/adapter/builder/kubernetes/acceptance_k8sbuild_test.go` を参照）:
//
//   - _output/bin はビルドのたびに `rm -f` して `ln -s` で作り直される
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L672-L673）。
//     リンク先は、make を実行したマシンの os と arch の _output/local/bin/<os>/<arch>（クロスコンパイルはしない）。
//     そのため、ビルドのあいだは Binary を起動しない前提にする（リンクが一瞬ない）。
//   - 環境変数 KUBE_OUTPUT_SUBPATH が設定されている（空でも）と、make は _output/bin を作らない
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L669 は `${KUBE_OUTPUT_SUBPATH+x}` で
//     「設定されているか」を見る）。Command.Env では値を足せるが外せないので、`KUBE_OUTPUT_SUBPATH=` を足しても直らない。
//     そのため、計画を実行する側が KUBE_OUTPUT_SUBPATH を設定しない前提にする。
//   - 実行中のバイナリはビルドで更新されない。make は go install のあと、_output/local/bin/<os>/<arch> の
//     同名のバイナリに `cp -p` で上書きする
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L679-L682）。コピー先が
//     実行中だと ETXTBSY で失敗し、make は終了コード 0 のまま、Binary は古いままになる。v1.36.0 で、実行中の
//     kube-apiserver があるときに計画のコマンドを再実行して確かめた（出力に "cp: cannot create regular file
//     ...: Text file busy"、終了コード 0、mtime とハッシュは変わらない）。Binary を先に消すと、実行中のプロセスは
//     そのまま動き、新しいバイナリが置かれる（同じ実験で確かめた）。動かし続けたままのビルドし直し
//     （port.BuildRunner）は、この制約を含めて ComponentSupervisor の実装（#28）と決める。Plan は、
//     同じ入力に同じ計画を返す契約があり、ここでは対処を入れない。
type Builder struct {
	// Definition は、参照先のバージョンで変わる所の定義を返す。計画を立てるたびに呼ぶ。nil なら Builtin。
	Definition func() Definition
}

func (b Builder) definition() Definition {
	if b.Definition == nil {
		return Builtin()
	}
	return b.Definition()
}

var _ port.Builder = Builder{}

// Plan は port.Builder を満たす。src.Dir のファイルを読んで、デバッグ用のビルドの変数と、書き換えたソース（src.Edit）の
// 渡し方を、定義から選ぶ。
func (b Builder) Plan(src domain.BuildSource, target string) (domain.BuildPlan, error) {
	if !filepath.IsAbs(src.Dir) {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: source directory %q: %w", src.Dir, domain.ErrInvalidPath)
	}
	if src.GoVersion == "" {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: no Go version: %w", domain.ErrInvalidArgument)
	}
	name, err := commandName(target)
	if err != nil {
		return domain.BuildPlan{}, err
	}
	overlay, err := src.OverlayFlag()
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: %w", err)
	}
	def := b.definition()
	files := sourcefacts.Files(os.DirFS(src.Dir))
	debug, err := def.debugBuild(files)
	if err != nil {
		return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: %w", err)
	}
	env := versionEnv(src, debug.KeepSymbols)
	if overlay != "" {
		overlayEnv, err := def.overlayEnv(files, overlay)
		if err != nil {
			return domain.BuildPlan{}, fmt.Errorf("kubernetes builder: %w", err)
		}
		env = append(env, overlayEnv...)
	}
	return domain.BuildPlan{
		Source: src,
		Target: target,
		Command: domain.Command{
			Args: misego.Exec(src.GoVersion, debug.command(src.Dir, target)...),
			Env:  env,
			Dir:  src.Dir,
		},
		Binary: filepath.Join(src.Dir, OutputDir, "bin", name),
	}, nil
}

// makeInstallSuffix は、Go 1.9 以前を使う make が、CGO_ENABLED=0 のコンポーネントのビルドで go に渡す -installsuffix の値
// （https://github.com/kubernetes/kubernetes/blob/v1.10.0/hack/lib/golang.sh?plain=1#L532）。
const makeInstallSuffix = "cgo"

// command は、ソース dir の target をビルドするコマンドを返す。
func (b DebugBuild) command(dir, target string) []string {
	run := append([]string{"make", "WHAT=" + target}, b.Vars...)
	if b.StandardLibrary == StandardLibraryIsolated {
		return goroot.Command(filepath.Join(dir, OutputDir, "kaidoku", "goroot"), makeInstallSuffix, run...)
	}
	return run
}

// versionEnv は、make がバイナリに入れるバージョン（kubectl version やコンポーネントのログに出る）の環境変数を返す。
//
// make は、これらの変数がなければ git から決めるが、取り出したソースには .git がないので、何も渡さないと仮の値
// （v0.0.0-master+$Format:%H$）のままになる。変数があれば、make はその値を使う（v1.6 から v1.36 まで同じ。
// https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/version.sh?plain=1#L57-L81）。
//
//   - 作業ツリーには .git があるので、何も渡さずに make に任せる。
//   - 書き換えたソースのビルドは dirty にする。make がバージョンの後ろに -dirty を付ける。
//   - KUBE_GIT_VERSION は、参照先の指定がリリースのタグのときだけ渡す。ブランチとコミットの指定では、タグからの距離が分からない
//     ので、コミットだけを渡す。
//   - keep が KeepSymbolsAfterTreeState なら、KUBE_GIT_TREE_STATE で -s -w も打ち消す。作業ツリーでも渡す。make は値がちょうど
//     dirty のときだけバージョンの後ろに -dirty を付けるので、変更があっても -dirty は付かず、gitTreeState にだけ dirty が入る。
func versionEnv(src domain.BuildSource, keep KeepSymbolsMode) []string {
	state := "clean"
	if src.Edit != "" || src.Resolved.Dirty {
		state = "dirty"
	}
	if keep == KeepSymbolsAfterTreeState {
		state += keepSymbolsArgs
	}
	if src.Resolved.WorkTree != "" || src.Resolved.Commit == "" {
		if keep == KeepSymbolsDefault {
			return nil
		}
		return []string{"KUBE_GIT_TREE_STATE=" + state}
	}
	env := []string{"KUBE_GIT_COMMIT=" + src.Resolved.Commit, "KUBE_GIT_TREE_STATE=" + state}
	if _, ok := domain.KubeVersionOfTag(src.Resolved.Spec.Ref); ok {
		env = append(env, "KUBE_GIT_VERSION="+src.Resolved.Spec.Ref)
	}
	return env
}

// keepSymbolsArgs は、KUBE_GIT_TREE_STATE の値に続けて、make が固定で付ける -s -w を打ち消す文字列。make は、値を
//
//	-s -w ... -X '<パッケージ>.gitTreeState=<値>' ...
//
// の形で -ldflags に入れる（https://github.com/kubernetes/kubernetes/blob/v1.14.0/hack/lib/golang.sh?plain=1#L689 、
// https://github.com/kubernetes/kubernetes/blob/v1.14.0/hack/lib/version.sh?plain=1#L137-L142）。値の引用符を先に閉じて引数を続け、
// 最後の引数の閉じる引用符には make のものを使う。リンカーは、同じ引数があればあとのものを使う。
const keepSymbolsArgs = "' -s=false '-w=false"

// debugBuild は、files のソースに合うデバッグ用のビルドのしかたを返す。どの候補にも合わなければエラーにする。
func (d Definition) debugBuild(files sourcefacts.Lookup) (DebugBuild, error) {
	sel, err := sourcefacts.Select(d.DebugVariants, files)
	if err != nil {
		return DebugBuild{}, err
	}
	if sel.Chosen == nil {
		return DebugBuild{}, fmt.Errorf("no known way to keep debug information: %s: %w", sourcefacts.Reason(sel), noCandidateError(sel.Missing))
	}
	return sel.Chosen.Value, nil
}

// noCandidateError は、合う候補がないことのエラーの種類を返す。中身を見るファイルがソースになければ fs.ErrNotExist、あれば
// domain.ErrInvalidArgument にする。
func noCandidateError(missing []domain.ConditionResult) error {
	if slices.ContainsFunc(missing, func(r domain.ConditionResult) bool {
		return r.State == domain.FactAbsent && r.Condition.Op != domain.OpPresent
	}) {
		return fs.ErrNotExist
	}
	return domain.ErrInvalidArgument
}

// overlayEnv は、書き換えたソースを渡す go の引数 overlay（-overlay=<パス>）を、make に渡す環境変数にする。
func (d Definition) overlayEnv(files sourcefacts.Lookup, overlay string) ([]string, error) {
	sel, err := sourcefacts.Select(d.Overlays, files)
	if err != nil {
		return nil, err
	}
	if sel.Chosen == nil {
		return nil, fmt.Errorf("no known way to build edited sources: %s: %w", sourcefacts.Reason(sel), noCandidateError(sel.Missing))
	}
	switch sel.Chosen.Value {
	case OverlayGOFLAGS:
		// make は GOFLAGS を go のコマンドに渡す（build/root/Makefile の「GOFLAGS: Extra flags to pass to 'go' when building.」）。
		// 呼ぶ側の環境の GOFLAGS は、この値で置き換わる。
		return []string{"GOFLAGS=" + overlay}, nil
	default:
		// overlay のファイルは src.Dir の下のパスで書かれているので、別のパスでビルドする make では置き換わらず、書き換える前の
		// ソースのままビルドが成功する。気づけないので、ビルドを始める前にエラーにする。
		return nil, fmt.Errorf("edited sources cannot be built with this version yet (make builds in _output/local/go/src, Kubernetes v1.29 or earlier); build without the edit: %w", domain.ErrInvalidArgument)
	}
}

// commandName は、target が `cmd/<名前>` か `<ディレクトリ>/cmd/<名前>`（v1.9 以前の plugin/cmd/kube-scheduler）の形かを確かめて、
// 名前を返す。
func commandName(target string) (string, error) {
	clean, err := domain.CleanRepoPath(target)
	if err != nil || clean != target {
		return "", fmt.Errorf("kubernetes builder: target %q is not in the form [<dir>/]cmd/<name>: %w", target, domain.ErrInvalidArgument)
	}
	dir, name := path.Split(target)
	if path.Base(dir) != "cmd" || name == "" || strings.ContainsAny(target, " \t\n=") {
		return "", fmt.Errorf("kubernetes builder: target %q is not in the form [<dir>/]cmd/<name>: %w", target, domain.ErrInvalidArgument)
	}
	return name, nil
}
