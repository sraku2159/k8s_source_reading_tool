package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/librarysource/golang"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// リポジトリの外のソース（Go の標準ライブラリと外部のモジュール）: ビルドに使った Go（mise が入れたもの）と、モジュール
// キャッシュのファイルを読む。コンテナでは、どちらもビルドのコンテナが共有ボリュームに入れたもの（Dockerfile の MISE_DATA_DIR と
// GOMODCACHE）。モジュールキャッシュにないモジュール（キャッシュを共有ボリュームに移す前のビルドのものなど）は、go mod download で取る。
func init() {
	librarySources.Register(golang.Name, func(Env) (port.LibrarySource, error) {
		return golang.New(goLibraries(os.Getenv, userHome(), pathGoRoot()))
	})
}

// goLibraries は、Go のライブラリのソースを置くディレクトリを、環境変数 getenv とホームディレクトリ home（なければ空）から決める。
// goroot は PATH の go コマンドの GOROOT（なければ空）。gopls が受け付けない古い Go の参照先は、この Go で読む（goplsGoRoot）。
func goLibraries(getenv func(string) string, home, goroot string) golang.Config {
	cfg := golang.Config{ModCache: goModCache(getenv, home), Download: downloadModule(getenv("GOPROXY"))}
	if installs := miseInstalls(getenv, home); installs != "" {
		cfg.Installs = []string{filepath.Join(installs, "go")}
	}
	if goroot != "" {
		cfg.Roots = []string{goroot}
	}
	return cfg
}

// miseInstalls は、mise がツールを入れるディレクトリを返す。決め方は misego の gorootScript と同じ。分からなければ空。
func miseInstalls(getenv func(string) string, home string) string {
	for _, v := range []struct{ name, sub string }{
		{"MISE_INSTALLS_DIR", ""},
		{"MISE_DATA_DIR", "installs"},
		{"XDG_DATA_HOME", "mise/installs"},
	} {
		if dir := getenv(v.name); filepath.IsAbs(dir) {
			return filepath.Join(dir, filepath.FromSlash(v.sub))
		}
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", "mise", "installs")
}

// goModCache は、モジュールキャッシュのディレクトリを返す。決め方は go コマンドと同じ（https://go.dev/ref/mod#module-cache）。
// 分からなければ空。
func goModCache(getenv func(string) string, home string) string {
	if dir := getenv("GOMODCACHE"); filepath.IsAbs(dir) {
		return dir
	}
	gopath := ""
	if list := filepath.SplitList(getenv("GOPATH")); len(list) > 0 && filepath.IsAbs(list[0]) {
		gopath = list[0]
	} else if home != "" {
		gopath = filepath.Join(home, "go")
	}
	if gopath == "" {
		return ""
	}
	return filepath.Join(gopath, "pkg", "mod")
}

// downloadModule は、モジュールをモジュールキャッシュに置く関数を返す。取得先は proxy（空なら proxy.golang.org）だけで、
// モジュールのリポジトリには直接つながない（GOVCS）。中身は go コマンドが sum.golang.org の値と比べる。
func downloadModule(proxy string) func(ctx context.Context, module, version string) error {
	if proxy == "" {
		proxy = "https://proxy.golang.org"
	}
	return func(ctx context.Context, module, version string) error {
		cmd := exec.CommandContext(ctx, "go", "mod", "download", module+"@"+version)
		cmd.Dir = os.TempDir()
		cmd.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GOVCS=*:off", "GOPROXY="+proxy)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("go mod download %s@%s: %w: %s", module, version, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
}

// userHome は、ホームディレクトリを返す。分からなければ空。
func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// pathGoRoot は、PATH の go コマンドの GOROOT を返す。go コマンドがなければ空。
func pathGoRoot() string {
	g, err := pathGo()
	if err != nil {
		return ""
	}
	return g.root
}
