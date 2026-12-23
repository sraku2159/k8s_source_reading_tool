package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestFeatureGateRegistration(t *testing.T) {
	if _, err := featureGateSources.Select(Env{WorkDir: t.TempDir()}, map[string]string{"featuregatesource": "source"}); err != nil {
		t.Errorf("featuregatesource=source: %v", err)
	}
}

// etcdFeaturesAt は、etcd の server/features/etcd_features.go を縮めた形。gate だけを変えて使う。
func etcdFeaturesAt(gate string) string {
	return `package features

const (
	` + gate + ` featuregate.Feature = "` + gate + `"
)

var (
	DefaultEtcdServerFeatureGates = map[featuregate.Feature]featuregate.FeatureSpec{
		` + gate + `: {Default: false, PreRelease: featuregate.Alpha},
	}
)
`
}

// newGitRepo は、空の git のリポジトリの場所と、そこで git を実行する関数を返す。git がなければテストを飛ばす。
func newGitRepo(t *testing.T) (dir string, git func(args ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir = t.TempDir()
	git = func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Alice", "GIT_AUTHOR_EMAIL=alice@example.com",
			"GIT_COMMITTER_NAME=Alice", "GIT_COMMITTER_EMAIL=alice@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	git("init", "--quiet", "-b", "main")
	return dir, git
}

// 取得の実装（sourcefetcher=git）で Resolve したタグの参照先を、feature gate の登録（featuregatesource=source）が
// 作った取得元で読める。2つの登録が別のクローンの場所を読むと、作業ツリーでない参照先で feature gate が取れない（#101）。
func TestFeatureGateSourceReadsFetcherClone(t *testing.T) {
	repo, git := newGitRepo(t)
	write := func(body string) {
		t.Helper()
		path := filepath.Join(repo, "server", "features", "etcd_features.go")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("remote", "add", "origin", "https://github.com/example/etcd.git")
	write(etcdFeaturesAt("AtTag"))
	git("add", "-A")
	git("commit", "--quiet", "-m", "tagged")
	git("tag", "v3.6.0")
	// 作業ツリーはタグと違う中身にする。作業ツリーを読んでしまうと、タグの gate が見つからない。
	write(etcdFeaturesAt("AtMain"))
	git("commit", "--quiet", "-am", "after the tag")

	env := Env{WorkDir: t.TempDir()}
	fetcher, err := sourceFetchers.Select(env, map[string]string{"sourcefetcher": "git"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := fetcher.Resolve(t.Context(), domain.SourceSpec{Location: repo, Ref: "v3.6.0"})
	if err != nil {
		t.Fatal(err)
	}
	if src.WorkTree != "" {
		t.Fatalf("Resolve(v3.6.0).WorkTree = %q, want empty", src.WorkTree)
	}

	gates, err := featureGateSources.Select(env, map[string]string{"featuregatesource": "source"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := gates.Get(t.Context(), "AtTag", src)
	if err != nil {
		t.Fatalf("Get(AtTag) at the fetched tag: %v", err)
	}
	if got.Name != "AtTag" || got.Stage != domain.StageAlpha {
		t.Errorf("Get(AtTag) = %+v, want AtTag in alpha", got)
	}
}
