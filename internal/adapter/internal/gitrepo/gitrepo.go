// Package gitrepo は、git の CLI を使う参照先の実装（internal/adapter/sourcefetcher/git と
// internal/adapter/sourcebrowser/git）が共有する、git の呼び出しとクローンの置き場所の決め方。
// 2つの実装は契約の上で状態を共有しない（docs/decisions/0004-single-responsibility.md）。ここにあるのは
// 実装の都合で同じにしているだけの部分で、公開する契約ではない。
package gitrepo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// IsCommitHash は、s が完全な形のコミットのハッシュ（SHA-1 か SHA-256）かを返す。
func IsCommitHash(s string) bool { return fullCommit.MatchString(s) }

// CheckArg は、外部から渡る文字列を git の引数や URL に使う前に確かめる。空のもの、オプションに見える
// （- で始まる）もの、制御文字を含むものは domain.ErrInvalidArgument を返す。
func CheckArg(what, s string) error {
	if s == "" {
		return fmt.Errorf("%w: %s is empty", domain.ErrInvalidArgument, what)
	}
	if strings.HasPrefix(s, "-") {
		return fmt.Errorf("%w: %s %q starts with -", domain.ErrInvalidArgument, what, s)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: %s %q has a control character", domain.ErrInvalidArgument, what, s)
		}
	}
	return nil
}

// Git は、dir で git を実行して標準出力を返す。args の先頭が git のサブコマンド。対話の入力は求めず、
// 使うプロトコルは file、http、https、ssh、git に限る（ext:: などで任意のコマンドを動かさない）。
// dir が bare のリポジトリ（取得の実装が作ったクローン）なら、git の全体設定（global と system）を外す
// （docs/decisions/0005-rebuild-tool-versions-delve.md の「決めたこと」の5）。執筆者の作業ツリーは、執筆者の
// 設定のまま読む。失敗したときの error は、標準エラー出力を含む。
func Git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return run(ctx, Command(ctx, dir, args...), args)
}

// InitBare は、path に取得のためのクローン（bare のリポジトリ）を作る。Git と同じく、全体設定は外す。
func InitBare(ctx context.Context, path string) error {
	args := []string{"init", "--bare", "--quiet", "--", path}
	_, err := run(ctx, command(ctx, "", true, args...), args)
	return err
}

// RemoteRefs は、location のリポジトリのブランチとタグを、名前（refs/heads/main など）から、指すオブジェクトのハッシュへの表で返す。
// 注釈付きのタグは、名前のあとに ^{} を付けた項目に、タグの指すコミットも入れる。名前とハッシュを聞くだけで、中身は取り込まない。
// Git と同じく、全体設定は外す。ctx が終わったら、相手が答えないままでも、すぐに戻る。
func RemoteRefs(ctx context.Context, location string) (map[string]string, error) {
	// --heads と --tags を付けると、GitHub は refs/pull の下（Pull Request の数だけある）を送らない。
	args := []string{"ls-remote", "--quiet", "--heads", "--tags", "--", location}
	cmd := command(ctx, "", true, args...)
	// ctx が終わって git を止めても、つながったまま答えを待つ子（git-remote-https）が出力のパイプを持って残るので、待つのをやめる。
	cmd.WaitDelay = time.Second
	out, err := run(ctx, cmd, args)
	if err != nil {
		return nil, err
	}
	return parseRefs(out), nil
}

// LocalRefs は、クローン dir のブランチとタグを、名前から、指すオブジェクトのハッシュへの表で返す。
func LocalRefs(ctx context.Context, dir string) (map[string]string, error) {
	out, err := Git(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/tags")
	if err != nil {
		return nil, err
	}
	return parseRefs(out), nil
}

// parseRefs は、「ハッシュ 名前」の行を、名前からハッシュへの表にする。
func parseRefs(out []byte) map[string]string {
	refs := map[string]string{}
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 2 {
			refs[f[1]] = f[0]
		}
	}
	return refs
}

func run(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{Args: args, Err: err, Stderr: strings.TrimSpace(stderr.String())}
	}
	return stdout.Bytes(), nil
}

// Command は、Git と同じ環境で git を実行する exec.Cmd を返す（出力を流して読みたいとき用）。bare の
// リポジトリでは、Git と同じく全体設定を外す。
// dir が bare のリポジトリ（クローンの置き場所）なら、--git-dir で明示して開く。git の
// safe.bareRepository=explicit の設定では、作業ディレクトリから bare のリポジトリを見つけて開くことが
// 拒まれるため。
func Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	bare := isBare(dir)
	if bare {
		args = append([]string{"--git-dir=" + dir}, args...)
	}
	return command(ctx, dir, bare, args...)
}

// command は、isolated のとき git の全体設定（global と system）を外して git を実行する exec.Cmd を返す。
// GIT_CONFIG_COUNT などの環境変数で渡した設定は、外したあとも効く。
func command(ctx context.Context, dir string, isolated bool, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=file:http:https:ssh:git",
		"LC_ALL=C",
	)
	if isolated {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	}
	return cmd
}

// isBare は、dir が bare のリポジトリ（HEAD と objects を直下に持ち、.git を持たない）かを返す。
func isBare(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return false
	}
	head, err := os.Stat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	objects, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && objects.IsDir()
}

// Error は git の失敗。
type Error struct {
	Args   []string
	Err    error
	Stderr string
}

func (e *Error) Error() string {
	return MaskURLs(fmt.Sprintf("git %s: %v: %s", strings.Join(e.Args, " "), e.Err, e.Stderr))
}

var userInfo = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/@\s]+@`)

// MaskURLs は、s の中の URL のユーザー情報（https://user:token@host の user:token）を *** にする。
// 認証情報を含みうる Location や git の出力を、エラーやログに出す前に通す。
func MaskURLs(s string) string { return userInfo.ReplaceAllString(s, "${1}***@") }

// IsMissingRepository は、err が git の失敗で、その原因が、リポジトリが存在しないことかを返す。
// 接続できない、認証に失敗したなどの、存在するかどうか分からない失敗は false。
func IsMissingRepository(err error) bool {
	var ge *Error
	if !errors.As(err, &ge) {
		return false
	}
	for _, m := range []string{"does not appear to be a git repository", "repository not found", "does not exist"} {
		if strings.Contains(strings.ToLower(ge.Stderr), m) {
			return true
		}
	}
	return false
}

// IsDepthRefused は、err が、履歴の一部だけの取り込み（FetchDepth）をリモートが断った失敗かを返す。断るのは、履歴を区切って送れない
// サーバー（dumb HTTP）と、ブランチやタグから直接指されていないコミットを送らない設定のサーバー。すべてのブランチとタグなら取り込める。
func IsDepthRefused(err error) bool {
	var ge *Error
	if !errors.As(err, &ge) {
		return false
	}
	for _, m := range []string{"does not support shallow", "not our ref", "unadvertised object"} {
		if strings.Contains(ge.Stderr, m) {
			return true
		}
	}
	return false
}

func (e *Error) Unwrap() error { return e.Err }

// IsGitError は、err が git の失敗かを返す。
func IsGitError(err error) bool {
	var ge *Error
	return errors.As(err, &ge)
}

// ClonesDir は、cacheDir の下で、リポジトリのクローン（bare）を1つずつ置くディレクトリを返す。
func ClonesDir(cacheDir string) string { return filepath.Join(cacheDir, "repos") }

// CachePath は、location のリポジトリのクローン（bare）を置くディレクトリを返す。
func CachePath(cacheDir, location string) string {
	sum := sha256.Sum256([]byte(location))
	return filepath.Join(ClonesDir(cacheDir), hex.EncodeToString(sum[:8])+".git")
}

// RepoDir は、src を読む git のディレクトリを返す。作業ツリーならその作業ツリー、それ以外は CachePath。
func RepoDir(cacheDir string, src domain.ResolvedSource) string {
	if src.WorkTree != "" {
		return src.WorkTree
	}
	return CachePath(cacheDir, src.Spec.Location)
}

var scpLike = regexp.MustCompile(`^(?:[A-Za-z0-9._-]+@)?([A-Za-z0-9.-]+):([A-Za-z0-9_.~][^\s:]*)$`)

// WebURL は、リモートの URL を、permalink に使う https の URL にする。ssh:// や git@host:path の形は
// https にそろえ、末尾の .git と / を取る。https にできないもの（ローカルのパスなど）は空を返す。
func WebURL(remote string) string {
	remote = strings.TrimSpace(remote)
	var host, path string
	if i := strings.Index(remote, "://"); i > 0 {
		switch remote[:i] {
		case "https", "http", "ssh", "git":
		default:
			return ""
		}
		rest := remote[i+3:]
		slash := strings.Index(rest, "/")
		if slash < 0 {
			return ""
		}
		host, path = rest[:slash], rest[slash+1:]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		if remote[:i] == "ssh" || remote[:i] == "git" {
			if c := strings.LastIndex(host, ":"); c >= 0 {
				host = host[:c]
			}
		}
	} else {
		m := scpLike.FindStringSubmatch(remote)
		if m == nil || filepath.IsAbs(remote) {
			return ""
		}
		host, path = m[1], m[2]
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return "https://" + host + "/" + path
}
