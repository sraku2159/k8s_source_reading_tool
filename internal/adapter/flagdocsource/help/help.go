// Package help は port.FlagDocSource を、参照先からビルドしたコンポーネントのバイナリの --help の出力を解析して
// 満たす実装。バイナリの場所は、ビルドの計画（domain.BuildPlan.Binary）から得る。
//
// --help の形はコンポーネントとバージョンで違い、出力の形から取り出し方を選ぶ（formats の表）。バージョンの番号は見ない。
//   - Kubernetes のコンポーネント（cobra、pflag）。フラグの行の形は pflag の FlagUsagesWrapped で共通で、
//     取り出し方は docs/experiments/0007-doc-translation.md の「説明文の取り出し方」。セクションの見出しは2通りある。
//     component-base の PrintSections を使うもの（kube-apiserver など）は "<名前> flags:" の行で、cobra の
//     デフォルトのテンプレートを使うもの（kube-proxy。
//     https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-proxy/app/server.go?plain=1#L152）は
//     "Flags:" と "Global Flags:" の行で始まる
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/cobra/command.go?plain=1#L1961）。
//     cobra を使わないころのもの（Kubernetes v1.9 以前。
//     https://github.com/kubernetes/kubernetes/blob/v1.9.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L635-L638）は、
//     "Usage of <パス>:" の行で始まり、標準エラーに出て、終了コード 2 で終わる。
//   - Kubernetes v1.2 以前のコンポーネント（古い pflag。old.go）。"--名前=デフォルト値: 説明文" の行が並ぶ。
//   - etcd（手書きの説明文。https://github.com/etcd-io/etcd/blob/v3.6.0/server/etcdmain/help.go?plain=1#L48）。
//     字下げのない "<名前>:" の行でセクションが始まり、"  --名前 'デフォルト値'" の行に、4文字の字下げの説明文が続く。
//     etcd 3.3 以前（https://github.com/etcd-io/etcd/blob/v3.3.10/etcdmain/help.go?plain=1#L42）は、字下げがタブで、
//     見出しが "<名前> flags:"。
package help

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Planner は、参照先 src からコンポーネントをビルドする計画（port.Builder.Plan が作るもの）を返す。
type Planner interface {
	Plan(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) (domain.BuildPlan, error)
}

// PlannerFunc は関数で Planner を満たす。
type PlannerFunc func(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) (domain.BuildPlan, error)

// Plan は Planner を満たす。
func (f PlannerFunc) Plan(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) (domain.BuildPlan, error) {
	return f(ctx, component, src)
}

const (
	// timeout は --help を待つ時間。
	timeout = time.Minute
	// maxOutput は読む --help の出力の上限（v1.36.0 の kube-apiserver で約 66KB）。
	maxOutput = 16 << 20
)

// Environ は、target のバイナリを実行するときに足す環境変数（NAME=value）を返す。コンポーネントの定義の環境変数
// （domain.FitEnv）を渡すのに使う。環境変数がないと --help にも答えないバイナリがある（arm64 の etcd v3.4）。
type Environ func(ctx context.Context, target domain.FactTarget) ([]string, error)

// Source は port.FlagDocSource の、--help を解析する実装。
type Source struct {
	planner Planner
	environ Environ
}

var _ port.FlagDocSource = Source{}

// New は、planner の計画のバイナリを、environ の環境変数を足して実行し、--help を読む Source を返す。environ が nil なら
// 何も足さない。
func New(planner Planner, environ Environ) (Source, error) {
	if planner == nil {
		return Source{}, fmt.Errorf("help flag docs: no planner: %w", domain.ErrInvalidArgument)
	}
	return Source{planner: planner, environ: environ}, nil
}

// Flags は port.FlagDocSource を満たす。並びは --help の順。バイナリがまだビルドされていなければ
// domain.ErrNotReady を包んだ error を返す。
func (s Source) Flags(ctx context.Context, component domain.ComponentName, src domain.ResolvedSource) ([]domain.FlagDoc, error) {
	if component == "" {
		return nil, fmt.Errorf("help flag docs: component is empty: %w", domain.ErrInvalidArgument)
	}
	plan, err := s.planner.Plan(ctx, component, src)
	if err != nil {
		return nil, fmt.Errorf("help flag docs: plan %s: %w", component, err)
	}
	if !filepath.IsAbs(plan.Binary) {
		return nil, fmt.Errorf("help flag docs: binary %q of %s is not an absolute path: %w", plan.Binary, component, domain.ErrInvalidPath)
	}
	if _, err := os.Stat(plan.Binary); errors.Is(err, fs.ErrNotExist) {
		return nil, &domain.UnknownError{
			Cause: domain.UnknownNotBuilt,
			Err:   fmt.Errorf("help flag docs: %s is not built yet (%s): %w", component, plan.Binary, domain.ErrNotReady),
		}
	} else if err != nil {
		return nil, fmt.Errorf("help flag docs: %w", err)
	}
	var env []string
	if s.environ != nil {
		if env, err = s.environ(ctx, domain.FactTarget{Component: component, Source: src}); err != nil {
			return nil, fmt.Errorf("help flag docs: environment of %s: %w", component, err)
		}
	}
	out, err := Run(ctx, plan.Binary, env)
	if err != nil {
		return nil, fmt.Errorf("help flag docs: %s --help: %w", component, err)
	}
	// 標準出力に起動オプションがなければ標準エラーを読む。古いコンポーネントは標準エラーに出し、標準出力には
	// "pflag: help requested" だけを出すことがある。
	for _, text := range [][]byte{out.Stdout, out.Stderr} {
		flags, err := Parse(text)
		if err != nil {
			return nil, &domain.UnknownError{
				Cause: domain.UnknownUnreadableAnswer,
				Err:   fmt.Errorf("help flag docs: %s --help: %w", component, err),
			}
		}
		if len(flags) > 0 {
			return flags, nil
		}
	}
	return nil, &domain.UnknownError{
		Cause: domain.UnknownUnreadableAnswer,
		Err:   fmt.Errorf("help flag docs: %s --help has no flags (%s): %s", component, out.Status, cmp.Or(firstLine(out.Stderr), firstLine(out.Stdout))),
	}
}

// Output は --help の出力。
type Output struct {
	Stdout, Stderr []byte
	Status         string // 終わり方（例: exit status 2）
}

// firstLine は、誤りの文に添える、out の最初の行を返す。
func firstLine(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line
}

// Run は、env の環境変数を足して binary --help を実行し、出力を返す。出力はパイプに向けるので、端末の幅で折り返さない。
// 終了コードが 0 でなくても誤りにしない（解析できるかは呼ぶ側が決める）。読み取れない理由（時間切れ、実行できない、
// 出力が大きすぎる）は domain.UnknownError で付ける。
func Run(ctx context.Context, binary string, env []string) (Output, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--help")
	cmd.Dir = filepath.Dir(binary)
	cmd.Env = append(os.Environ(), env...)
	stdout := &limitedBuffer{max: maxOutput}
	stderr := &limitedBuffer{max: maxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return Output{}, &domain.UnknownError{Cause: domain.UnknownTimedOut, Err: ctx.Err()}
	}
	if stdout.over || stderr.over {
		return Output{}, &domain.UnknownError{
			Cause: domain.UnknownUnreadableAnswer,
			Err:   fmt.Errorf("output is larger than %d bytes", maxOutput),
		}
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return Output{}, &domain.UnknownError{Cause: domain.UnknownNotRun, Err: err}
	}
	return Output{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Status: cmd.ProcessState.String()}, nil
}

type limitedBuffer struct {
	bytes.Buffer
	max  int
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); len(p) > room {
		b.over = true
		b.Buffer.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

var (
	// kubeSection は PrintSections の見出し、cobraSection は cobra のデフォルトのテンプレートの見出し、usageHeading は
	// cobra を使わない pflag の見出し。
	kubeSection  = regexp.MustCompile(`^(\S.*) flags:$`)
	cobraSection = regexp.MustCompile(`^((?:\S.* )?Flags):$`)
	usageHeading = regexp.MustCompile(`^Usage of .+:$`)
	kubeFlag     = regexp.MustCompile(`^(?:  -[A-Za-z0-9], |      )--([A-Za-z0-9][A-Za-z0-9._-]*)`)
	etcdSection  = regexp.MustCompile(`^(\S.*):$`)
	etcdFlag     = regexp.MustCompile(`^  --([A-Za-z0-9][A-Za-z0-9._-]*)(?: (.*))?$`)
)

// formats は、--help の形の見分け方と読み方の表。上から順に見て、最初に合った形で読む。新しい形を読むときは、
// この表に1行足す（docs/decisions/0035-version-differences.md）。
var formats = []struct {
	match func(lines []string) bool
	parse func(lines []string) ([]domain.FlagDoc, error)
}{
	{isTabbedEtcd, func(lines []string) ([]domain.FlagDoc, error) { return parseEtcd(expandTabs(lines)), nil }},
	{isOldPflag, func(lines []string) ([]domain.FlagDoc, error) { return parseOldPflag(lines), nil }},
	{func(lines []string) bool { return slices.ContainsFunc(lines, isKubeSection) }, parseKubernetes},
	{func([]string) bool { return true }, func(lines []string) ([]domain.FlagDoc, error) { return parseEtcd(lines), nil }},
}

// Parse は --help の出力（折り返しのない形）から設定値の説明を取り出す。形は formats の順に見分ける。
// 同じ名前が2回出たら、前のものを使う。
func Parse(out []byte) ([]domain.FlagDoc, error) {
	lines, err := splitLines(out)
	if err != nil {
		return nil, err
	}
	for _, f := range formats {
		if f.match(lines) {
			flags, err := f.parse(lines)
			return firstByName(flags), err
		}
	}
	return nil, nil
}

// kubeSectionName は、line が Kubernetes の形のセクションの見出しなら、そのセクションの名前を返す。
// PrintSections の "<名前> flags:" は <名前> を、cobra の "Flags:" と "Global Flags:" は見出しの全体（コロンを除く）を、
// pflag の "Usage of <パス>:" は "Flags" を名前にする。
func kubeSectionName(line string) (string, bool) {
	if m := kubeSection.FindStringSubmatch(line); m != nil {
		return m[1], true
	}
	if m := cobraSection.FindStringSubmatch(line); m != nil {
		return m[1], true
	}
	if usageHeading.MatchString(line) {
		return "Flags", true
	}
	return "", false
}

func isKubeSection(line string) bool {
	_, ok := kubeSectionName(line)
	return ok
}

// firstByName は、同じ名前のうち最初のものだけを残した新しいスライスを返す。flags は書き換えない。
func firstByName(flags []domain.FlagDoc) []domain.FlagDoc {
	seen := make(map[string]bool, len(flags))
	out := make([]domain.FlagDoc, 0, len(flags))
	for _, f := range flags {
		if !seen[f.Name] {
			seen[f.Name] = true
			out = append(out, f)
		}
	}
	return out
}

func splitLines(out []byte) ([]string, error) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), maxOutput)
	var lines []string
	for sc.Scan() {
		lines = append(lines, strings.TrimSuffix(sc.Text(), "\r"))
	}
	return lines, sc.Err()
}

// kubeFlagLines は、Kubernetes の形の1つのフラグの行。
type kubeFlagLines struct {
	doc    domain.FlagDoc
	prefix string   // "      --名前 型" の部分
	lines  []string // フラグの行と、説明文の続きの行
}

// parseKubernetes は pflag の FlagUsagesWrapped（cols=0）の形を読む。説明文の開始の列は、セクションで最も長い
// 「名前と型」の長さに3を足した位置で、説明文の中の改行のあとも同じ列まで字下げされる
// （https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L770）。
func parseKubernetes(lines []string) ([]domain.FlagDoc, error) {
	var (
		out     []domain.FlagDoc
		section string
		block   []kubeFlagLines // 列の位置は、セクションの全体を見てから決める
	)
	for _, line := range lines {
		if name, ok := kubeSectionName(line); ok {
			docs, err := kubeSectionDocs(section, block)
			if err != nil {
				return nil, err
			}
			out = append(out, docs...)
			section, block = name, nil
			continue
		}
		if section == "" {
			continue // 説明と使い方の行
		}
		if m := kubeFlag.FindStringSubmatch(line); m != nil {
			block = append(block, newKubeFlagLines(section, line, m))
			continue
		}
		if line == "" {
			continue // セクションの終わりの空行。説明文の中の空行は、列まで空白で埋まっている
		}
		if len(block) == 0 {
			return nil, fmt.Errorf("section %q: unexpected line before the first flag: %q", section, line)
		}
		block[len(block)-1].lines = append(block[len(block)-1].lines, line)
	}
	docs, err := kubeSectionDocs(section, block)
	if err != nil {
		return nil, err
	}
	return append(out, docs...), nil
}

// newKubeFlagLines は、フラグの最初の行 line（kubeFlag に合った m を添えて）から、そのフラグの行のまとまりを作る。
// prefix は、名前と型までで、説明の前の2つ以上の空白を除いたもの。
func newKubeFlagLines(section, line string, m []string) kubeFlagLines {
	prefix := line
	if i := strings.Index(line[len(m[0]):], "  "); i >= 0 {
		prefix = line[:len(m[0])+i]
	}
	prefix = strings.TrimRight(prefix, " ")
	return kubeFlagLines{
		doc:    domain.FlagDoc{Name: m[1], Type: strings.TrimSpace(prefix[len(m[0]):]), Section: section},
		prefix: prefix,
		lines:  []string{line},
	}
}

// kubeSectionDocs は、1つのセクションのフラグの行のまとまりから FlagDoc を作る。説明の列は、セクションの中で最も長い
// prefix に3つの空白を足した位置。続きの行がその列まで字下げされていなければ、PrintSections のセクションではエラーを返し、
// ほかのセクション（unindented）ではそのまま説明文の続きにする。
func kubeSectionDocs(section string, block []kubeFlagLines) ([]domain.FlagDoc, error) {
	col := 0
	for _, b := range block {
		col = max(col, len(b.prefix)+3)
	}
	var out []domain.FlagDoc
	for _, b := range block {
		desc, err := kubeDescription(section, b, col)
		if err != nil {
			return nil, err
		}
		d := b.doc
		d.Description, d.Default = splitDefault(desc)
		out = append(out, d)
	}
	return out, nil
}

// unindented は、セクション section の説明文の続きの行に、字下げが付かないことがあるかを返す。Kubernetes v1.10 以前の
// pflag は、説明文の中の改行のあとを字下げしない
// （https://github.com/kubernetes/kubernetes/blob/v1.9.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L613-L618）。その pflag
// を使うものは、見出しが "Flags:" か "Usage of <パス>:" で、PrintSections の見出しは使わない。
func unindented(section string) bool { return strings.HasSuffix(section, "Flags") }

// kubeDescription は、フラグの行のまとまり b から、列 col より右を説明文として改行でつないで返す。
func kubeDescription(section string, b kubeFlagLines, col int) (string, error) {
	var desc []string
	if len(b.lines[0]) > col {
		desc = append(desc, b.lines[0][col:])
	} else {
		desc = append(desc, "")
	}
	for _, l := range b.lines[1:] {
		switch {
		case len(l) >= col && strings.TrimSpace(l[:col]) == "":
			desc = append(desc, l[col:])
		case strings.TrimSpace(l) == "":
			desc = append(desc, "")
		case unindented(section):
			desc = append(desc, l)
		default:
			return "", fmt.Errorf("section %q flag --%s: continuation line is not indented to column %d: %q", section, b.doc.Name, col, l)
		}
	}
	return strings.Join(desc, "\n"), nil
}

// splitDefault は、pflag が説明文の末尾に付け足した " (default 値)" をデフォルト値として外す。pflag はその後ろに
// " (DEPRECATED: 理由)" を付け足すので、それは説明文に残す。
func splitDefault(desc string) (string, string) {
	const dep, def = " (DEPRECATED: ", " (default "
	var deprecated string
	if i := strings.LastIndex(desc, dep); i >= 0 && strings.HasSuffix(desc, ")") && !strings.Contains(desc[i:], "\n") {
		desc, deprecated = desc[:i], desc[i:]
	}
	var value string
	if i := strings.LastIndex(desc, def); i >= 0 && strings.HasSuffix(desc, ")") && !strings.Contains(desc[i:], "\n") {
		desc, value = desc[:i], desc[i+len(def):len(desc)-1]
	}
	return desc + deprecated, value
}

// parseEtcd は etcd の形を読む。説明文の行は、4文字の字下げを外して改行でつなぐ。
func parseEtcd(lines []string) []domain.FlagDoc {
	var (
		out     []domain.FlagDoc
		section string
		cur     = -1
	)
	for _, line := range lines {
		if m := etcdSection.FindStringSubmatch(line); m != nil {
			section, cur = m[1], -1
			continue
		}
		if m := etcdFlag.FindStringSubmatch(line); m != nil && section != "" {
			def, note := etcdDefault(m[2])
			out = append(out, domain.FlagDoc{Name: m[1], Default: def, Description: note, Section: section})
			cur = len(out) - 1
			continue
		}
		if cur >= 0 && strings.HasPrefix(line, "    ") {
			d := &out[cur]
			if d.Description != "" {
				d.Description += "\n"
			}
			d.Description += line[4:]
			continue
		}
		cur = -1 // 空行や、セクションの後ろの注意書き
	}
	return out
}

// etcdDefault は、etcd の起動オプションの名前のあとの text を、デフォルト値（囲む ' を外す）と、その後ろの注記
// （例: "[DEPRECATED]"）に分ける。
func etcdDefault(text string) (value, note string) {
	rest, quoted := strings.CutPrefix(text, "'")
	if !quoted {
		return text, ""
	}
	if v, ok := strings.CutSuffix(rest, "'"); ok {
		return v, ""
	}
	v, note, ok := strings.Cut(rest, "' ")
	if !ok {
		return text, ""
	}
	return v, note
}
