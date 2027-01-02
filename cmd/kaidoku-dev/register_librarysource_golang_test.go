package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestGoLibraries(t *testing.T) {
	for name, tc := range map[string]struct {
		env      map[string]string
		home     string
		settings goSettings
		want     []string
	}{
		"backend container": {
			map[string]string{"MISE_DATA_DIR": "/srv/kaidoku/mise"}, "/root", goSettings{root: "/usr/local/go", modCache: "/srv/kaidoku/gomodcache"},
			[]string{"/srv/kaidoku/mise/installs/go", "/usr/local/go", "/srv/kaidoku/gomodcache"},
		},
		"defaults": {nil, "/home/me", goSettings{}, []string{"/home/me/.local/share/mise/installs/go"}},
		"XDG":      {map[string]string{"XDG_DATA_HOME": "/xdg"}, "/home/me", goSettings{}, []string{"/xdg/mise/installs/go"}},
		"installs directory": {
			map[string]string{"MISE_INSTALLS_DIR": "/installs", "MISE_DATA_DIR": "/data"}, "", goSettings{},
			[]string{"/installs/go"},
		},
		"nothing": {nil, "", goSettings{}, nil},
	} {
		cfg := goLibraries(func(k string) string { return tc.env[k] }, tc.home, tc.settings)
		if got := cfg.Dirs(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: directories = %q, want %q", name, got, tc.want)
		}
	}
}

// go env -w で決めた場所も、go コマンドと同じに読む。
func TestGoSettingsFollowTheGoEnvFile(t *testing.T) {
	dir := t.TempDir()
	want, file := filepath.Join(dir, "modcache"), filepath.Join(dir, "env")
	if err := os.WriteFile(file, []byte("GOMODCACHE="+want+"\nGOPROXY=https://proxy.example.com,direct\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", file)
	t.Setenv("GOMODCACHE", "")
	t.Setenv("GOPROXY", "")
	got := readGoSettings()
	if got.modCache != want || got.root == "" || proxiesOnly(got.proxy) != "https://proxy.example.com" {
		t.Errorf("readGoSettings = %+v, want the module cache %s and the proxy of the file", got, want)
	}
}

func TestProxiesOnly(t *testing.T) {
	for in, want := range map[string]string{
		"https://proxy.golang.org,direct":            "https://proxy.golang.org",
		"https://a.example|https://b.example,direct": "https://a.example,https://b.example",
		"direct": "off",
		"off":    "off",
		"":       "off",
	} {
		if got := proxiesOnly(in); got != want {
			t.Errorf("proxiesOnly(%q) = %q, want %q", in, got, want)
		}
	}
}
