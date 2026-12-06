package gitrepo_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestWebURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/kubernetes/kubernetes":      "https://github.com/kubernetes/kubernetes",
		"https://github.com/etcd-io/etcd.git":           "https://github.com/etcd-io/etcd",
		"https://user:tok@github.com/o/r.git/":          "https://github.com/o/r",
		"git@github.com:kubernetes/kubernetes.git":      "https://github.com/kubernetes/kubernetes",
		"ssh://git@github.com:22/kubernetes/kubernetes": "https://github.com/kubernetes/kubernetes",
		"/home/user/kubernetes":                         "",
		"file:///home/user/kubernetes":                  "",
		"":                                              "",
		"ext::sh -c touch":                              "",
	} {
		if got := gitrepo.WebURL(in); got != want {
			t.Errorf("WebURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckArg(t *testing.T) {
	for _, s := range []string{"", "-x", "--upload-pack=x", "a\nb"} {
		if err := gitrepo.CheckArg("ref", s); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("CheckArg(%q) = %v, want ErrInvalidArgument", s, err)
		}
	}
	if err := gitrepo.CheckArg("ref", "release-1.36/x"); err != nil {
		t.Errorf("CheckArg(valid) = %v", err)
	}
}
