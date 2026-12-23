package delve_test

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
)

// fakeGoInstall は、go install の代わりに $GOBIN/dlv を書き、呼ばれた回数を count に足すコマンドを返す。
func fakeGoInstall(count string) func(goVersion, version string) []string {
	return func(goVersion, version string) []string {
		return []string{"sh", "-c", `echo "$0 $1" >> "$2" && printf dlv > "$GOBIN/dlv"`, goVersion, version, count}
	}
}

func TestInstallPutsTheMatchingDelveOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "delve")
	count := filepath.Join(t.TempDir(), "count")
	i, err := delve.NewInstaller(delve.InstallerConfig{Dir: dir, Command: fakeGoInstall(count)})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		path, err := i.Install(t.Context(), "1.24.13", io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if want := delve.InstalledPath(dir, "v1.26.3"); path != want {
			t.Errorf("Install = %s, want %s", path, want)
		}
	}
	calls, err := os.ReadFile(count)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(calls)); got != "1.24.13 v1.26.3" {
		t.Errorf("go install calls = %q, want once with Go 1.24.13 and Delve v1.26.3", got)
	}
	if got := delve.DirLauncher(dir)("v1.26.3"); !slices.Equal(got, []string{delve.InstalledPath(dir, "v1.26.3")}) {
		t.Errorf("DirLauncher = %v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "v1.26.3" {
		t.Errorf("the Delve directory holds %v, want only v1.26.3", entries)
	}
}

// dlv をビルドできない古い Go のソースには、定義の下限の Go で入れる。
func TestInstallBuildsDelveWithAtLeastTheMinimumGo(t *testing.T) {
	for goVersion, want := range map[string]string{
		"1.7.6":     "1.12.17 v1.5.0",
		"1.11.13":   "1.12.17 v1.5.0",
		"1.13.15":   "1.13.15 v1.5.0",
		"1.15.15":   "1.15.15 v1.7.3",
		"1.21rc2":   "1.21rc2 v1.25.0",
		"1.12beta1": "1.12.17 v1.5.0",
	} {
		count := filepath.Join(t.TempDir(), "count")
		i, err := delve.NewInstaller(delve.InstallerConfig{Dir: t.TempDir(), Command: fakeGoInstall(count)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := i.Install(t.Context(), goVersion, io.Discard); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(count); err != nil || strings.TrimSpace(string(got)) != want {
			t.Errorf("Install for Go %s ran %q, %v; want %q", goVersion, got, err, want)
		}
	}
}

func TestInstallLeavesNothingWhenItFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "delve")
	i, err := delve.NewInstaller(delve.InstallerConfig{Dir: dir, Command: func(string, string) []string {
		return []string{"sh", "-c", `printf half > "$GOBIN/dlv"; exit 1`}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := i.Install(t.Context(), "1.27.4", io.Discard); err == nil {
		t.Fatal("Install succeeded with a failing go install")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("a failed install left %v", entries)
	}
}

func TestInstallRejectsAnUnsupportedGo(t *testing.T) {
	i, err := delve.NewInstaller(delve.InstallerConfig{Dir: t.TempDir(), Command: func(string, string) []string {
		t.Error("go install ran for an unsupported Go")
		return []string{"true"}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := i.Install(t.Context(), "1.6.4", io.Discard); err == nil {
		t.Error("Install accepted Go 1.6")
	}
}

func TestNewInstallerNeedsAnAbsoluteDir(t *testing.T) {
	if _, err := delve.NewInstaller(delve.InstallerConfig{Dir: "delve"}); err == nil {
		t.Error("NewInstaller accepted a relative Dir")
	}
}

func TestGoInstallUsesTheSourceGo(t *testing.T) {
	got := delve.GoInstall("1.26.2", "v1.27.2")
	want := []string{"mise", "exec", "go@1.26.2", "--", "go", "install", "github.com/go-delve/delve/cmd/dlv@v1.27.2"}
	if !slices.Equal(got, want) {
		t.Errorf("GoInstall = %v, want %v", got, want)
	}
	// go install <パッケージ>@<バージョン> は Go 1.16 から。
	got = delve.GoInstall("1.15.15", "v1.7.3")
	want = []string{"mise", "exec", "go@1.15.15", "--", "env", "GO111MODULE=on", "go", "get", "github.com/go-delve/delve/cmd/dlv@v1.7.3"}
	if !slices.Equal(got, want) {
		t.Errorf("GoInstall with Go 1.15 = %v, want %v", got, want)
	}
}
