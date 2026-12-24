// Package gitrepotest は、git の実装のテストで使う、一時ディレクトリの小さな git リポジトリを作る。
// 実際の Kubernetes のリポジトリは clone しない。
package gitrepotest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Repo は一時ディレクトリの git リポジトリ。
type Repo struct {
	Dir string
	t   *testing.T
	day int
}

// New は、main ブランチと origin（https://github.com/example/small.git）を持つ空のリポジトリを作る。
// git が PATH にないときはテストを飛ばす。
func New(t *testing.T) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := &Repo{Dir: t.TempDir(), t: t}
	r.Git("init", "--quiet", "-b", "main")
	r.Git("remote", "add", "origin", "https://github.com/example/small.git")
	return r
}

// RequireExplicitBareRepository は、このテストのあいだ git の safe.bareRepository を explicit にする。
// 作業ディレクトリから bare のリポジトリを見つけて開くことを拒む、推奨される設定で動くかを確かめるため。
// 環境変数を変えるので、t.Parallel のテストでは使えない。
func RequireExplicitBareRepository(t *testing.T) {
	t.Helper()
	setConfig(t, "safe.bareRepository", "explicit")
}

// Redirect は、このテストのあいだ、取得元 url を git に from のリポジトリとして読ませ、つながりを切る関数を返す。切ったあとは、
// url に直接つなごうとする。環境変数を変えるので、t.Parallel のテストでは使えない。
func Redirect(t *testing.T, url string, from *Repo) (disconnect func()) {
	t.Helper()
	setConfig(t, "url."+from.Dir+".insteadOf", url)
	return func() { t.Setenv("GIT_CONFIG_COUNT", "0") }
}

// setConfig は、このテストのあいだ、全体設定を外した git にも効く設定を1つ置く。
func setConfig(t *testing.T, key, value string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", key)
	t.Setenv("GIT_CONFIG_VALUE_0", value)
}

// Git は、リポジトリで git を実行して標準出力を返す。失敗したらテストを止める。
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Dir
	date := time.Date(2026, 1, 1+r.day, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Alice", "GIT_AUTHOR_EMAIL=alice@example.com",
		"GIT_COMMITTER_NAME=Alice", "GIT_COMMITTER_EMAIL=alice@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Commit は、files（パス → 中身）を書いてコミットし、コミットのハッシュを返す。コミットの時刻は1日ずつ進む。
// 中身が空の文字列のファイルは消す。
func (r *Repo) Commit(subject string, files map[string]string) string {
	r.t.Helper()
	r.day++
	for p, c := range files {
		full := filepath.Join(r.Dir, filepath.FromSlash(p))
		if c == "" {
			if err := os.Remove(full); err != nil {
				r.t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.Git("add", "--all")
	r.Git("commit", "--quiet", "-m", subject)
	return r.Git("rev-parse", "HEAD")
}

// IsolateGlobalConfig は、テストのプロセスから git の全体設定（global と system）を外す。TestMain で
// 呼ぶ（docs/decisions/0005-rebuild-tool-versions-delve.md の「決めたこと」の5。手元の設定でテストの
// 結果が変わらないようにする）。
func IsolateGlobalConfig() {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// UseGlobalConfig は、このテストのあいだ、content を git の global の設定にする。
func UseGlobalConfig(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", path)
}
