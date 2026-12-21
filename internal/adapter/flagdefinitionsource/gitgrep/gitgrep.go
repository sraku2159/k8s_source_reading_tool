// Package gitgrep は port.FlagDefinitionSource を、参照先のコミットの Go のソースを git grep で探して満たす実装。
//
// 起動オプションは、pflag の fs.Int32Var(&c.MaxPods, "max-pods", ...) のように、名前の文字列を引数に渡して定義する。
// そこで、名前を引用符でくくった文字列（"max-pods"）を、vendor とテストを除いた Go のファイルから探し、次の順に並べる。
//
//  1. 文字列を、フラグを定義する関数（名前に Var を含むか、String、Bool、Int32 などの型の名前で始まる関数）の引数に
//     渡した行
//  2. それ以外の行（名前の const の宣言など）
//
// 同じ順のものは、置き場所（placeOrder）の順、次にパスと行の順。klog の -v のように、リポジトリの外（モジュールの
// キャッシュ）で定義した起動オプションは見つからず、似た文字列を渡した別の行が候補に出ることがある。
package gitgrep

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// maxCandidates は、返す候補の数の上限。
const maxCandidates = 10

// Source は port.FlagDefinitionSource の git grep による実装。
type Source struct {
	cacheDir string
}

var _ port.FlagDefinitionSource = Source{}

// New は、取得の実装（sourcefetcher/git）の cacheDir（絶対パス）にあるクローンを探す Source を返す。
func New(cacheDir string) Source {
	return Source{cacheDir: cacheDir}
}

// flagName は、探す起動オプションの名前の形。git grep の固定の文字列として渡すので、引用符と制御文字を含まない。
var flagName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Definitions は port.FlagDefinitionSource を満たす。
func (s Source) Definitions(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource, name string) ([]domain.Position, error) {
	if name == "" {
		return nil, fmt.Errorf("flag definitions: name is empty: %w", domain.ErrInvalidArgument)
	}
	if !gitrepo.IsCommitHash(src.Commit) {
		return nil, fmt.Errorf("flag definitions: %q is not a full commit hash: %w", src.Commit, domain.ErrInvalidArgument)
	}
	if !flagName.MatchString(name) {
		return nil, nil // 起動オプションの名前にならない文字列は、どこにも定義されていない
	}
	out, err := gitrepo.Git(ctx, gitrepo.RepoDir(s.cacheDir, src),
		"grep", "--no-color", "-n", "--column", "-F", "-e", strconv.Quote(name), src.Commit, "--",
		"*.go", ":(exclude)vendor/**", ":(exclude)**/vendor/**", ":(exclude)*_test.go", ":(exclude)**/testdata/**")
	if noMatch(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("flag definitions: git grep %q at %s: %w", name, src.Commit, err)
	}
	return rank(parseMatches(out, src.Commit), string(component)), nil
}

// noMatch は、git grep が何も見つけずに終わった（標準エラー出力なしで 1 で終わった）ことを返す。
func noMatch(err error) bool {
	var ge *gitrepo.Error
	var ee *exec.ExitError
	return errors.As(err, &ge) && ge.Stderr == "" && errors.As(ge.Err, &ee) && ee.ExitCode() == 1
}

// placeOrder は、ファイルの置き場所の順。コンポーネントのコマンドのディレクトリ（cmd/<コンポーネント>/）、
// ほかのコマンドとテストと道具（cmd/、test/、hack/）のどれでもないところ、ほかのコマンドとテストと道具の順。
func placeOrder(file, component string) int {
	switch {
	case strings.HasPrefix(file, "cmd/"+component+"/"):
		return 0
	case strings.HasPrefix(file, "cmd/"), strings.HasPrefix(file, "test/"), strings.HasPrefix(file, "hack/"):
		return 2
	default:
		return 1
	}
}

// match は git grep の1行。
type match struct {
	pos    domain.Position
	define bool // フラグを定義する関数の引数に渡した行
}

// defineCall は、フラグを定義する関数の呼び出しのあとに、引用符でくくった文字列が続く形。
var defineCall = regexp.MustCompile(`\.(?:\w*Var\w*|String\w*|Bool\w*|Int\w*|Uint\w*|Float\w*|Duration\w*|IP\w*)\([^"]*"`)

// parseMatches は、git grep -n --column の出力（<commit>:<path>:<行>:<列>:<中身>）を読む。
func parseMatches(out []byte, commit string) []match {
	var ms []match
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), commit+":")
		if !ok {
			continue
		}
		parts := strings.SplitN(rest, ":", 4)
		if len(parts) != 4 {
			continue
		}
		line, err1 := strconv.Atoi(parts[1])
		col, err2 := strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil {
			continue
		}
		ms = append(ms, match{
			pos:    domain.Position{File: parts[0], Line: line, Column: col},
			define: defineCall.MatchString(parts[3]),
		})
	}
	return ms
}

// rank は、候補を確からしい順に並べ、maxCandidates までにする。
func rank(ms []match, component string) []domain.Position {
	order := func(m match) int {
		n := placeOrder(m.pos.File, component)
		if !m.define {
			n += 3
		}
		return n
	}
	slices.SortStableFunc(ms, func(a, b match) int {
		return cmp.Or(cmp.Compare(order(a), order(b)), strings.Compare(a.pos.File, b.pos.File), cmp.Compare(a.pos.Line, b.pos.Line))
	})
	out := make([]domain.Position, 0, min(len(ms), maxCandidates))
	for _, m := range ms[:min(len(ms), maxCandidates)] {
		out = append(out, m.pos)
	}
	return out
}
