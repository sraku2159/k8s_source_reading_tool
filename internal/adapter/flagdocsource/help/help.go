// Package help は port.FlagDocSource を、参照先からビルドしたコンポーネントのバイナリの --help の出力を解析して
// 満たす実装。バイナリの場所は、ビルドの計画（domain.BuildPlan.Binary）から得る。
//
// --help の形はコンポーネントで2つあり、出力から判定して取り出し方を分ける。
//   - Kubernetes のコンポーネント（cobra、pflag）。フラグの行の形は pflag の FlagUsagesWrapped で共通で、
//     取り出し方は docs/experiments/0007-doc-translation.md の「説明文の取り出し方」。セクションの見出しは2通りある。
//     component-base の PrintSections を使うもの（kube-apiserver など）は "<名前> flags:" の行で、cobra の
//     デフォルトのテンプレートを使うもの（kube-proxy。
//     https://github.com/kubernetes/kubernetes/blob/v1.36.0/cmd/kube-proxy/app/server.go?plain=1#L152）は
//     "Flags:" と "Global Flags:" の行で始まる
//     （https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/cobra/command.go?plain=1#L1961）。
//   - etcd（手書きの説明文。https://github.com/etcd-io/etcd/blob/v3.6.0/server/etcdmain/help.go?plain=1#L48）。
//     字下げのない "<名前>:" の行でセクションが始まり、"  --名前 'デフォルト値'" の行に、4文字の字下げの説明文が続く。
package help

import (
	"bufio"
	"bytes"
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

// Source は port.FlagDocSource の、--help を解析する実装。
type Source struct {
	planner Planner
}

var _ port.FlagDocSource = Source{}

// New は、planner の計画のバイナリの --help を読む Source を返す。
func New(planner Planner) (Source, error) {
	if planner == nil {
		return Source{}, fmt.Errorf("help flag docs: no planner: %w", domain.ErrInvalidArgument)
	}
	return Source{planner: planner}, nil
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
		return nil, fmt.Errorf("help flag docs: %s is not built yet (%s): %w", component, plan.Binary, domain.ErrNotReady)
	} else if err != nil {
		return nil, fmt.Errorf("help flag docs: %w", err)
	}
	out, err := runHelp(ctx, plan.Binary)
	if err != nil {
		return nil, fmt.Errorf("help flag docs: %s --help: %w", component, err)
	}
	flags, err := Parse(out)
	if err != nil {
		return nil, fmt.Errorf("help flag docs: %s --help: %w", component, err)
	}
	if len(flags) == 0 {
		return nil, fmt.Errorf("help flag docs: %s --help has no flags", component)
	}
	return flags, nil
}

// runHelp は binary --help を実行し、標準出力を返す。出力はパイプに向けるので、端末の幅で折り返さない。
// 終了コードが 0 でなくても、標準出力があれば返す（解析できるかは呼ぶ側が決める）。
func runHelp(ctx context.Context, binary string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--help")
	cmd.Dir = filepath.Dir(binary)
	stdout := &limitedBuffer{max: maxOutput}
	stderr := &limitedBuffer{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stdout.over {
		return nil, fmt.Errorf("output is larger than %d bytes", maxOutput)
	}
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || stdout.Len() == 0) {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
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
	// kubeSection は PrintSections の見出し、cobraSection は cobra のデフォルトのテンプレートの見出し。
	kubeSection  = regexp.MustCompile(`^(\S.*) flags:$`)
	cobraSection = regexp.MustCompile(`^((?:\S.* )?Flags):$`)
	kubeFlag     = regexp.MustCompile(`^(?:  -[A-Za-z0-9], |      )--([A-Za-z0-9][A-Za-z0-9._-]*)`)
	etcdSection  = regexp.MustCompile(`^(\S.*):$`)
	etcdFlag     = regexp.MustCompile(`^  --([A-Za-z0-9][A-Za-z0-9._-]*)(?: (.*))?$`)
)

// Parse は --help の出力（折り返しのない形）から設定値の説明を取り出す。Kubernetes の形のセクションの見出し
// （"<名前> flags:" か "Flags:"）の行があれば Kubernetes のコンポーネントの形、なければ etcd の形として読む。
// 同じ名前が2回出たら、前のものを使う。
func Parse(out []byte) ([]domain.FlagDoc, error) {
	lines, err := splitLines(out)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(lines, isKubeSection) {
		return firstByName(parseEtcd(lines)), nil
	}
	flags, err := parseKubernetes(lines)
	if err != nil {
		return nil, err
	}
	return firstByName(flags), nil
}

// kubeSectionName は、line が Kubernetes の形のセクションの見出しなら、そのセクションの名前を返す。
// PrintSections の "<名前> flags:" は <名前> を、cobra の "Flags:" と "Global Flags:" は見出しの全体（コロンを除く）を名前にする。
func kubeSectionName(line string) (string, bool) {
	if m := kubeSection.FindStringSubmatch(line); m != nil {
		return m[1], true
	}
	if m := cobraSection.FindStringSubmatch(line); m != nil {
		return m[1], true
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
// prefix に3つの空白を足した位置。続きの行がその列まで字下げされていなければエラーを返す。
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
			def := m[2]
			if len(def) >= 2 && strings.HasPrefix(def, "'") && strings.HasSuffix(def, "'") {
				def = def[1 : len(def)-1]
			}
			out = append(out, domain.FlagDoc{Name: m[1], Default: def, Section: section})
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
