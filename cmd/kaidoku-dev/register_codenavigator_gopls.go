package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 定義へのジャンプ、実装と呼び出し元: gopls を外部のプロセスとして動かす（docs/experiments/0006）。
// gopls は PATH から探す。キャッシュ（GOPLSCACHE）は作業用のディレクトリに置き、参照先のあいだで共有する。
// gopls は参照先を PATH の go コマンドで読むので、参照先が求める Go（.go-version か go.mod）を mise で引き、
// その GOROOT と PATH を渡す（#389）。バックエンドの箱では、ビルドの箱が共有の置き場に入れた Go を引く。
// 作るだけでは gopls を動かさない（最初の問い合わせか Start で起動する）。
func init() {
	codeNavigators.Register(gopls.Name, func(env Env) (codeNavigatorFactory, error) {
		return goplsFactory(filepath.Join(env.WorkDir, "gopls-cache"), os.ReadFile, miseGoRoot, os.Getenv("PATH")), nil
	})
}

// goplsFactory は、作業ツリー（root）ごとに、その参照先の Go を渡した gopls の Navigator を作る。
// readFile は作業ツリーのファイルを読み、goRoot は Go の版からその GOROOT を返す。path は今の PATH。
func goplsFactory(cache string, readFile func(string) ([]byte, error), goRoot func(version string) (string, error), path string) codeNavigatorFactory {
	return func(root string) (port.CodeNavigator, error) {
		version, err := rootGoVersion(readFile, root)
		if err != nil {
			return nil, fmt.Errorf("gopls: Go version of %s: %w", root, err)
		}
		goroot, err := goRoot(version)
		if err != nil {
			return nil, fmt.Errorf("gopls: Go %s for %s: %w", version, root, err)
		}
		return gopls.New(gopls.Config{Root: root, Env: goplsEnv(cache, goroot, path)})
	}
}

// rootGoVersion は、作業ツリーの .go-version と go.mod から参照先の Go の版を決める（domain.ParseGoVersion）。
// ないファイルは空として扱う。
func rootGoVersion(readFile func(string) ([]byte, error), root string) (string, error) {
	read := func(name string) ([]byte, error) {
		b, err := readFile(filepath.Join(root, name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return b, err
	}
	goVersionFile, err := read(".go-version")
	if err != nil {
		return "", err
	}
	goMod, err := read("go.mod")
	if err != nil {
		return "", err
	}
	return domain.ParseGoVersion(goVersionFile, goMod)
}

// goplsEnv は、gopls のプロセスに足す環境変数を返す。参照先の Go を PATH の先頭に置いて GOROOT もそろえ、
// go コマンドが別の版の Go に切り替えないよう GOTOOLCHAIN=local にする（docs/experiments/0006 の「決めたこと」）。
func goplsEnv(cache, goroot, path string) []string {
	bin := filepath.Join(goroot, "bin")
	if path != "" {
		bin += string(os.PathListSeparator) + path
	}
	return []string{"GOPLSCACHE=" + cache, "GOROOT=" + goroot, "PATH=" + bin, "GOTOOLCHAIN=local"}
}

// miseGoRoot は、mise が入れた Go の version の GOROOT を返す（mise where go@<版>）。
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
