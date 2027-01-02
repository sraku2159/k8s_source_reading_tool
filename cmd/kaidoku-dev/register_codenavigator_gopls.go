package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// goplsDefinition は、外から置き換えることのできる gopls の定義。
var goplsDefinition = registerDefinitions(gopls.Kind())

// 定義へのジャンプ、実装と呼び出し元: gopls を外部のプロセスとして動かす（docs/experiments/0006）。
// gopls は PATH から探す。キャッシュ（GOPLSCACHE）は作業用のディレクトリに置き、参照先のあいだで共有する。
// gopls は参照先を PATH の go コマンドで読むので、参照先が求める Go（.go-version か go.mod）を mise で引き、
// その GOROOT と PATH を渡す（#389）。バックエンドのコンテナでは、ビルドのコンテナが共有ボリュームに入れた Go を引く。
// その Go が gopls の受け付けないほど古ければ、PATH の Go（バックエンドのコンテナではイメージに入れたもの）で読む（#805）。
// 作るだけでは gopls を動かさない（最初の問い合わせか Start で起動する）。
func init() {
	codeNavigators.Register(gopls.Name, func(env Env) (codeNavigatorFactory, error) {
		dirs := goplsDirs{
			cache: filepath.Join(env.WorkDir, "gopls-cache"), gopath: filepath.Join(env.WorkDir, "gopls-gopath"),
			libraries: goLibraries(os.Getenv, userHome(), readGoSettings()).Dirs(),
		}
		current, err := definitions.CurrentWhole(goplsDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		goVersions, err := definitions.CurrentWhole(goVersionDefinition, env.Definitions)
		if err != nil {
			return nil, err
		}
		return func(root string) (port.CodeNavigator, error) {
			// 定義は、作業ツリーを開くときに1回だけ読む（Go の選び方と読ませ方を、同じ定義で決める）。
			def := current()
			return goplsFactory(def, goVersions(), dirs, os.ReadFile, goplsGoRoot(def, miseGoRoot, pathGo), os.Getenv("PATH"))(root)
		}, nil
	})
}

// goplsDirs は、gopls のために使うディレクトリ。cache は gopls のキャッシュ、gopath は GOPATH モードで読む参照先の GOPATH、
// libraries はライブラリのソースを置くディレクトリ（goLibraries）。
type goplsDirs struct {
	cache, gopath string
	libraries     []string
}

// goplsFactory は、作業ツリー（root）ごとに、その参照先の Go を渡した gopls の Navigator を作る。def は gopls の定義、
// goVersions は参照先の Go のバージョンの決め方。
// readFile は作業ツリーのファイルを読み、goRoot は Go のバージョンからその GOROOT を返す。path は今の PATH。
func goplsFactory(def gopls.Definition, goVersions domain.GoVersionRules, dirs goplsDirs, readFile func(string) ([]byte, error), goRoot func(version string) (string, error), path string) codeNavigatorFactory {
	return func(root string) (port.CodeNavigator, error) {
		version, err := rootGoVersion(goVersions, readFile, root)
		if err != nil {
			return nil, fmt.Errorf("gopls: Go version of %s: %w", root, err)
		}
		goroot, err := goRoot(version)
		if err != nil {
			return nil, fmt.Errorf("gopls: Go %s for %s: %w", version, root, err)
		}
		return gopls.New(gopls.Config{Root: root, Definition: def, GOPATHDir: dirs.gopath, Libraries: dirs.libraries, Env: goplsEnv(dirs.cache, goroot, path)})
	}
}

// rootGoVersion は、作業ツリーのファイルから参照先の Go のバージョンを、rules で決める。ビルドと同じ Go にする。
func rootGoVersion(rules domain.GoVersionRules, readFile func(string) ([]byte, error), root string) (string, error) {
	choice, err := rules.Read(func(name string) ([]byte, error) {
		return readFile(filepath.Join(root, filepath.FromSlash(name)))
	})
	return choice.Version, err
}

// goplsGoRoot は、参照先の Go のバージョンから、gopls に渡す Go の GOROOT を返す関数を作る。gopls が受け付けるバージョン
// （定義 def の OldestGo から）なら参照先の Go（ofSource）、それより古ければ PATH の Go（fallback）にする。
func goplsGoRoot(def gopls.Definition, ofSource func(version string) (string, error), fallback func() (goTool, error)) func(string) (string, error) {
	return func(version string) (string, error) {
		if def.AcceptsGo(version) {
			return ofSource(version)
		}
		g, err := fallback()
		if err != nil {
			return "", fmt.Errorf("gopls needs Go %s or later to read this source: %w", def.OldestGo, err)
		}
		if !def.AcceptsGo(g.version) {
			return "", fmt.Errorf("gopls needs Go %s or later to read this source, but go in PATH is %s", def.OldestGo, g.version)
		}
		return g.root, nil
	}
}

// goTool は、入っている Go のバージョン（1.27.4 の形）と GOROOT。
type goTool struct{ version, root string }

// pathGo は、PATH の go コマンドの Go を返す。
func pathGo() (goTool, error) {
	cmd := exec.CommandContext(context.Background(), "go", "env", "GOVERSION", "GOROOT")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	if err != nil {
		return goTool{}, fmt.Errorf("go env: %w", err)
	}
	return parseGoEnv(string(out))
}

// parseGoEnv は、go env GOVERSION GOROOT の出力（1行に1つ）を読む。
func parseGoEnv(out string) (goTool, error) {
	version, root, _ := strings.Cut(strings.TrimSpace(out), "\n")
	v, ok := strings.CutPrefix(version, "go")
	if !ok || root == "" {
		return goTool{}, fmt.Errorf("unexpected output of go env GOVERSION GOROOT: %q", out)
	}
	v, _, _ = strings.Cut(v, " ") // 「go1.27.4 X:<実験の名前>」の形のことがある
	return goTool{version: v, root: root}, nil
}

// goplsEnv は、gopls のプロセスに足す環境変数を返す。参照先の Go を PATH の先頭に置いて GOROOT もそろえ、
// go コマンドが別のバージョンの Go に切り替えないよう GOTOOLCHAIN=local にする（docs/experiments/0006 の「決めたこと」）。
func goplsEnv(cache, goroot, path string) []string {
	bin := filepath.Join(goroot, "bin")
	if path != "" {
		bin += string(os.PathListSeparator) + path
	}
	return []string{"GOPLSCACHE=" + cache, "GOROOT=" + goroot, "PATH=" + bin, "GOTOOLCHAIN=local"}
}

// miseGoRoot は、mise が入れた Go の version の GOROOT を返す（mise where go@<バージョン>）。
func miseGoRoot(version string) (string, error) {
	out, err := exec.CommandContext(context.Background(), "mise", "where", "go@"+version).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("mise where go@%s: %w: %s", version, err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("mise where go@%s: %w", version, err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", fmt.Errorf("mise where go@%s printed nothing", version)
	}
	return root, nil
}
