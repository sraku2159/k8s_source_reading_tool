package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/librarysource/golang"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// リポジトリの外のソース（Go の標準ライブラリと外部のモジュール）: ビルドに使った Go（mise が入れたもの）と、モジュール
// キャッシュのファイルを読む。コンテナでは、どちらもビルドのコンテナが共有ボリュームに入れたもの（Dockerfile の MISE_DATA_DIR と
// GOMODCACHE）。モジュールキャッシュにないモジュール（キャッシュを共有ボリュームに移す前のビルドのものなど）は、go mod download で取る。
func init() {
	librarySources.Register(golang.Name, func(Env) (port.LibrarySource, error) {
		return golang.New(goLibraries(os.Getenv, userHome(), readGoSettings()))
	})
}

// goSettings は、PATH の go コマンドの GOROOT、モジュールキャッシュ、モジュールの取得先（GOPROXY）。
type goSettings struct{ root, modCache, proxy string }

// readGoSettings は、PATH の go コマンドに goSettings を聞く。go の設定ファイル（go env -w）でも変わるので、環境変数は直接
// 読まない。go コマンドがなければゼロ値を返す。
func readGoSettings() goSettings {
	cmd := exec.CommandContext(context.Background(), "go", "env", "GOROOT", "GOMODCACHE", "GOPROXY")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	if err != nil {
		return goSettings{}
	}
	lines := append(strings.Split(strings.TrimSpace(string(out)), "\n"), "", "")
	return goSettings{root: lines[0], modCache: lines[1], proxy: lines[2]}
}

// goLibraries は、Go のライブラリのソースを置くディレクトリを、環境変数 getenv とホームディレクトリ home（なければ空）と、PATH の
// go コマンドの設定 settings から決める。gopls が受け付けない古い Go の参照先は、PATH の Go で読む（goplsGoRoot）。
func goLibraries(getenv func(string) string, home string, settings goSettings) golang.Config {
	cfg := golang.Config{ModCache: settings.modCache, Download: downloadModule(settings.proxy)}
	if installs := miseInstalls(getenv, home); installs != "" {
		cfg.Installs = []string{filepath.Join(installs, "go")}
	}
	if settings.root != "" {
		cfg.Roots = []string{settings.root}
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

// downloadModule は、モジュールをモジュールキャッシュに置く関数を返す。取得先は、GOPROXY の値 goproxy のうちプロキシだけにし、
// モジュールのリポジトリには直接つながない。中身は go コマンドが sum.golang.org の値と比べる。
func downloadModule(goproxy string) func(ctx context.Context, module, version string) error {
	proxy := proxiesOnly(goproxy)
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

// proxiesOnly は、GOPROXY の値から direct（リポジトリに直接つなぐこと）を除く。プロキシが残らなければ off（どこにもつながない）を返す。
func proxiesOnly(goproxy string) string {
	proxies := strings.FieldsFunc(goproxy, func(r rune) bool { return r == ',' || r == '|' })
	proxies = slices.DeleteFunc(proxies, func(p string) bool { return p == "direct" })
	if len(proxies) == 0 {
		return "off"
	}
	return strings.Join(proxies, ",")
}

// userHome は、ホームディレクトリを返す。分からなければ空。
func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}
