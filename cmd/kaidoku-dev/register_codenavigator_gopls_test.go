package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/codenavigator/gopls"
)

func TestGoplsFactoryPassesTheGoOfTheRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".go-version"), []byte("1.26.11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var asked []string
	goRoot := func(version string) (string, error) {
		asked = append(asked, version)
		return "/srv/kaidoku/mise/installs/go/" + version, nil
	}
	n, err := goplsFactory("/work/gopls-cache", os.ReadFile, goRoot, "/usr/bin")(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := n.(*gopls.Navigator); !ok {
		t.Errorf("navigator is %T, want *gopls.Navigator", n)
	}
	if !slices.Equal(asked, []string{"1.26.11"}) {
		t.Errorf("asked Go versions %v, want [1.26.11]", asked)
	}
}

func TestGoplsFactoryErrors(t *testing.T) {
	noGo := func(string) (string, error) { return "", errors.New("go@1.26.11 is not installed") }
	withGoMod := t.TempDir()
	if err := os.WriteFile(filepath.Join(withGoMod, "go.mod"), []byte("module example.com/x\n\ngo 1.26.11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unreadable := func(string) ([]byte, error) { return nil, fs.ErrPermission }
	for name, tc := range map[string]struct {
		readFile func(string) ([]byte, error)
		goRoot   func(string) (string, error)
		root     string
		want     string
	}{
		"no Go version":    {os.ReadFile, noGo, t.TempDir(), "Go version"},
		"unreadable root":  {unreadable, noGo, t.TempDir(), "permission denied"},
		"Go not installed": {os.ReadFile, noGo, withGoMod, "not installed"},
	} {
		_, err := goplsFactory("/cache", tc.readFile, tc.goRoot, "")(tc.root)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

func TestGoplsEnv(t *testing.T) {
	sep := string(os.PathListSeparator)
	for name, tc := range map[string]struct {
		path string
		want []string
	}{
		"with PATH": {"/usr/bin" + sep + "/bin", []string{
			"GOPLSCACHE=/cache", "GOROOT=/go/1.26.11", "PATH=/go/1.26.11/bin" + sep + "/usr/bin" + sep + "/bin", "GOTOOLCHAIN=local",
		}},
		"empty PATH": {"", []string{"GOPLSCACHE=/cache", "GOROOT=/go/1.26.11", "PATH=/go/1.26.11/bin", "GOTOOLCHAIN=local"}},
	} {
		if got := goplsEnv("/cache", "/go/1.26.11", tc.path); !slices.Equal(got, tc.want) {
			t.Errorf("%s: goplsEnv = %v, want %v", name, got, tc.want)
		}
	}
}
