package misego_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/misego"
)

// Go 1.9 からは、GOROOT を渡さずに mise exec だけで動かす。
func TestExecFromGo19(t *testing.T) {
	for _, version := range []string{"1.9", "1.9.3", "1.10.3", "1.24", "1.26.2"} {
		got := misego.Exec(version, "go", "build", "-gcflags=all=-N -l")
		want := []string{"mise", "exec", "go@" + version, "--", "go", "build", "-gcflags=all=-N -l"}
		if !slices.Equal(got, want) {
			t.Errorf("Exec(%s) = %q, want %q", version, got, want)
		}
	}
}

// fakeMise は、mise の代わり。渡された GOROOT と引数を1行ずつ書き、終了コード 7 で終える。
const fakeMise = `#!/bin/sh
printf '%s\n' "GOROOT=$GOROOT" "$@"
exit 7
`

// Go 1.8 以前では、mise がその Go を入れる場所を GOROOT に渡す。引数と終了コードは、そのまま受け渡す。
func TestExecBeforeGo19PassesTheInstallPathAsGOROOT(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte(fakeMise), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		env  []string
		want string
	}{
		{"home", nil, "/home/some one/.local/share/mise/installs/go/1.8.7"},
		{"XDG", []string{"XDG_DATA_HOME=/xdg"}, "/xdg/mise/installs/go/1.8.7"},
		{"data directory", []string{"XDG_DATA_HOME=/xdg", "MISE_DATA_DIR=/srv/kaidoku/mise"}, "/srv/kaidoku/mise/installs/go/1.8.7"},
		{"installs directory", []string{"MISE_DATA_DIR=/srv/kaidoku/mise", "MISE_INSTALLS_DIR=/installs"}, "/installs/go/1.8.7"},
		{"empty variables", []string{"XDG_DATA_HOME=", "MISE_DATA_DIR=", "MISE_INSTALLS_DIR="}, "/home/some one/.local/share/mise/installs/go/1.8.7"},
		{"another GOROOT", []string{"MISE_DATA_DIR=/data", "GOROOT=/usr/local/go"}, "/data/installs/go/1.8.7"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := misego.Exec("1.8.7", "go", "build", "-gcflags=-N -l")
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Env = append([]string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=/home/some one"}, tt.env...)
			out, err := cmd.Output()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 7 {
				t.Errorf("err = %v, want the exit status of mise (7)", err)
			}
			want := []string{"GOROOT=" + tt.want, "exec", "go@1.8.7", "--", "go", "build", "-gcflags=-N -l"}
			if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, want) {
				t.Errorf("mise got %q, want %q", got, want)
			}
		})
	}
}
