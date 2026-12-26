package delve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/misego"
)

// Package は、Delve の公開版の dlv のパッケージ（go install に渡す）。
const Package = "github.com/go-delve/delve/cmd/dlv"

// DirLauncher は、dir にバージョンごとに入れた dlv（<dir>/<バージョン>/dlv）を動かす Launcher を返す
// （docs/decisions/0015-delve-in-shared-volume.md の「決めたこと」の3）。dir は読むだけでよい。
func DirLauncher(dir string) Launcher {
	return func(version string) []string { return []string{InstalledPath(dir, version)} }
}

// InstalledPath は、dir に入れたバージョン version の dlv のパス。
func InstalledPath(dir, version string) string {
	return filepath.Join(dir, version, "dlv")
}

// minGoInstallVersion は、go install <パッケージ>@<バージョン> を使える最初の Go のマイナーバージョン
// （https://go.dev/doc/go1.16#go-command）。
const minGoInstallVersion = 16

// GoInstall は、goVersion（mise に渡す形、例: 1.26.2）の Go で Delve のバージョン version を入れるコマンドを返す。
// 入れる先は環境変数 GOBIN で渡す。Go 1.15 以前では、go.mod のないディレクトリで動かすとバージョンを選んで入れる
// go get を使う。
func GoInstall(goVersion, version string) []string {
	if minor, err := goMinor("go" + goVersion); err == nil && minor < minGoInstallVersion {
		return misego.Exec(goVersion, "env", "GO111MODULE=on", "go", "get", Package+"@"+version)
	}
	return misego.Exec(goVersion, "go", "install", Package+"@"+version)
}

// InstallerConfig は Installer の設定。
type InstallerConfig struct {
	// Dir は Delve のディレクトリの絶対パス。バージョンごとに <Dir>/<バージョン>/dlv を置く。
	Dir string
	// Command は、go install のコマンドを返す。nil なら GoInstall。
	Command func(goVersion, version string) []string
	// Definition は、使う Delve のバージョンの定義を返す。入れるたびに呼ぶ。nil なら Builtin。アタッチする側（Config.Definition）と
	// 同じ定義を返すようにする。
	Definition func() Definition
}

// Installer は、ソースの Go のバージョンに合う Delve を、その Go（定義の下限より古ければ下限の Go）でビルドしてディレクトリに入れる
// （docs/decisions/0015-delve-in-shared-volume.md の「決めたこと」の2）。ビルドのコンテナで使う。
type Installer struct {
	dir        string
	command    func(goVersion, version string) []string
	definition func() Definition
}

// NewInstaller は Installer を返す。Dir が絶対パスでなければ error を返す。
func NewInstaller(cfg InstallerConfig) (*Installer, error) {
	if !filepath.IsAbs(cfg.Dir) {
		return nil, fmt.Errorf("delve installer: Dir %q must be an absolute path", cfg.Dir)
	}
	if cfg.Command == nil {
		cfg.Command = GoInstall
	}
	if cfg.Definition == nil {
		cfg.Definition = Builtin
	}
	return &Installer{dir: cfg.Dir, command: cfg.Command, definition: cfg.Definition}, nil
}

// Install は、goVersion（mise に渡す形）でビルドしたバイナリを追える Delve のバージョンを、その Go（定義の下限より古ければ下限の Go）で go install し、
// ディレクトリに入れて、入れた dlv のパスを返す。すでにあれば何もしない。go install の出力は out に書く。
// 一時ディレクトリに入れてから名前を変えるので、途中で失敗してもディレクトリに半端なものは残らない。
func (i *Installer) Install(ctx context.Context, goVersion string, out io.Writer) (string, error) {
	delve, err := i.definition().delveFor("go" + goVersion)
	if err != nil {
		return "", err
	}
	version, buildGo := delve.Version, delve.buildGo(goVersion)
	path := InstalledPath(i.dir, version)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(i.dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(i.dir, "."+version+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	args := i.command(buildGo, version)
	fmt.Fprintf(out, "$ GOBIN=%s %v\n", tmp, args)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = tmp // go.mod のないディレクトリ（GoInstall の go get が、よそのモジュールを書き換えないように）
	cmd.Env = append(os.Environ(), "GOBIN="+tmp)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("delve installer: install Delve %s with Go %s: %w", version, buildGo, err)
	}
	if info, err := os.Stat(filepath.Join(tmp, "dlv")); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("delve installer: go install left no dlv in %s", tmp)
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, filepath.Dir(path)); err != nil {
		// 同時に入れたほうが先に置いたなら、それを使う。
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
			return path, nil
		}
		return "", err
	}
	return path, nil
}
