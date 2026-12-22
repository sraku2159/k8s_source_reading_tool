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
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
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
	n, err := goplsFactory(gopls.Builtin(), sourceversion.GoVersionFiles(), goplsDirs{cache: "/work/gopls-cache"}, os.ReadFile, goRoot, "/usr/bin")(root)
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
		_, err := goplsFactory(gopls.Builtin(), sourceversion.GoVersionFiles(), goplsDirs{cache: "/cache"}, tc.readFile, tc.goRoot, "")(tc.root)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// gopls が受け付けない古い Go の参照先は、PATH の Go で読む。
func TestGoplsGoRoot(t *testing.T) {
	ofSource := func(version string) (string, error) { return "/mise/" + version, nil }
	inPath := func(version string) func() (goTool, error) {
		return func() (goTool, error) { return goTool{version: version, root: "/usr/local/go"}, nil }
	}
	missing := func() (goTool, error) { return goTool{}, errors.New("go is not in PATH") }
	for _, tc := range []struct {
		name, version string
		fallback      func() (goTool, error)
		want, wantErr string
	}{
		{"v1.36 uses its own Go", "1.26.2", missing, "/mise/1.26.2", ""},
		{"the oldest accepted Go", "1.21", missing, "/mise/1.21", ""},
		{"v1.25", "1.19", inPath("1.27.4"), "/usr/local/go", ""},
		{"v1.15", "1.12", inPath("1.27.4"), "/usr/local/go", ""},
		{"no Go in PATH", "1.15", missing, "", "not in PATH"},
		{"an old Go in PATH", "1.15", inPath("1.19.13"), "", "go in PATH is 1.19.13"},
	} {
		got, err := goplsGoRoot(gopls.Builtin(), ofSource, tc.fallback)(tc.version)
		if got != tc.want || (tc.wantErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: goplsGoRoot = %q, %v; want %q, error containing %q", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestParseGoEnv(t *testing.T) {
	if got, err := parseGoEnv("go1.27.4\n/usr/local/go\n"); err != nil || got != (goTool{version: "1.27.4", root: "/usr/local/go"}) {
		t.Errorf("parseGoEnv = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "go1.27.4\n", "devel +abc\n/usr/local/go\n"} {
		if got, err := parseGoEnv(bad); err == nil {
			t.Errorf("parseGoEnv(%q) = %+v, want an error", bad, got)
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
