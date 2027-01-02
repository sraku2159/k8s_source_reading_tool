package main

import (
	"slices"
	"testing"
)

func TestGoLibraries(t *testing.T) {
	for name, tc := range map[string]struct {
		env          map[string]string
		home, goroot string
		want         []string
	}{
		"backend container": {
			map[string]string{"MISE_DATA_DIR": "/srv/kaidoku/mise", "GOMODCACHE": "/srv/kaidoku/gomodcache"}, "/root", "/usr/local/go",
			[]string{"/srv/kaidoku/mise/installs/go", "/usr/local/go", "/srv/kaidoku/gomodcache"},
		},
		"defaults": {nil, "/home/me", "", []string{"/home/me/.local/share/mise/installs/go", "/home/me/go/pkg/mod"}},
		"XDG and GOPATH": {
			map[string]string{"XDG_DATA_HOME": "/xdg", "GOPATH": "/gopath:/other"}, "/home/me", "",
			[]string{"/xdg/mise/installs/go", "/gopath/pkg/mod"},
		},
		"installs directory": {
			map[string]string{"MISE_INSTALLS_DIR": "/installs", "MISE_DATA_DIR": "/data"}, "", "",
			[]string{"/installs/go"},
		},
		"nothing": {nil, "", "", nil},
	} {
		cfg := goLibraries(func(k string) string { return tc.env[k] }, tc.home, tc.goroot)
		if got := cfg.Dirs(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: directories = %q, want %q", name, got, tc.want)
		}
	}
}
