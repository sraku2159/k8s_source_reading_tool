// Package helpparse は、Kubernetes のコンポーネントの --help の出力（端末でない出力先に出した、折り返しのない形）を解析する。
//
// 形は pflag の FlagUsagesWrapped（cols=0）と、component-base の PrintSections が決める。
//   - セクションは "\n<名前> flags:\n\n" で始まる。
//   - フラグの行は "      --名前[ 型]" か "  -x, --名前[ 型]" に、空白を詰めて説明文が続く。
//     説明文の開始の列は、そのセクションで最も長い「名前と型」の長さに3を足した位置で、
//     説明文の中の改行のあとも同じ列まで字下げされる。
//   - 説明文の末尾に " (default 値)" と " (DEPRECATED: 理由)" が、この順で付け足される。
package helpparse

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Flag は --help に出た1つのフラグである。
type Flag struct {
	Section    string `json:"section"`
	Name       string `json:"name"`
	Shorthand  string `json:"shorthand,omitempty"`
	Type       string `json:"type,omitempty"`
	Usage      string `json:"usage"`
	Default    string `json:"default,omitempty"`
	HasDefault bool   `json:"hasDefault,omitempty"`
	Deprecated string `json:"deprecated,omitempty"`
}

var (
	sectionHeader = regexp.MustCompile(`^(\S.*) flags:$`)
	flagStart     = regexp.MustCompile(`^(?:  -([A-Za-z0-9]), |      )--([A-Za-z0-9][A-Za-z0-9._-]*)`)
)

type pending struct {
	flag   Flag
	prefix string
	lines  []string // 1行目は説明文の開始の列から後ろ、2行目からは行の全体
}

// Parse は --help の出力からフラグの一覧を取り出す。順序は出力の順のまま。
func Parse(r io.Reader) ([]Flag, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)

	var (
		out     []Flag
		section string
		block   []pending // 1つのセクションのフラグ。列の位置はセクションの全体を見てから決める
	)
	flush := func() error {
		if len(block) == 0 {
			return nil
		}
		maxp := 0
		for _, p := range block {
			if len(p.prefix) > maxp {
				maxp = len(p.prefix)
			}
		}
		col := maxp + 3
		for _, p := range block {
			first := p.lines[0]
			var usage []string
			if len(first) > col {
				usage = append(usage, first[col:])
			} else {
				usage = append(usage, "")
			}
			for _, l := range p.lines[1:] {
				switch {
				case len(l) >= col && strings.TrimSpace(l[:col]) == "":
					usage = append(usage, l[col:])
				case strings.TrimSpace(l) == "":
					usage = append(usage, "")
				default:
					return fmt.Errorf("section %q flag --%s: continuation line is not indented to column %d: %q", p.flag.Section, p.flag.Name, col, l)
				}
			}
			f := p.flag
			f.Usage = strings.Join(usage, "\n")
			splitSuffixes(&f)
			out = append(out, f)
		}
		block = nil
		return nil
	}

	for sc.Scan() {
		line := sc.Text()
		if m := sectionHeader.FindStringSubmatch(line); m != nil {
			if err := flush(); err != nil {
				return nil, err
			}
			section = m[1]
			continue
		}
		if section == "" {
			continue // cmd.Long と使い方の行
		}
		if m := flagStart.FindStringSubmatch(line); m != nil {
			prefix := line
			if i := strings.Index(line[len(m[0]):], "  "); i >= 0 {
				prefix = line[:len(m[0])+i]
			}
			prefix = strings.TrimRight(prefix, " ")
			typ := strings.TrimSpace(strings.TrimPrefix(prefix, m[0]))
			block = append(block, pending{
				flag:   Flag{Section: section, Name: m[2], Shorthand: m[1], Type: typ},
				prefix: prefix,
				lines:  []string{line},
			})
			continue
		}
		if line == "" {
			// セクションの終わりの空行。説明文の中の空行は、列まで空白で埋まっている。
			continue
		}
		if len(block) == 0 {
			return nil, fmt.Errorf("section %q: unexpected line before the first flag: %q", section, line)
		}
		last := &block[len(block)-1]
		last.lines = append(last.lines, line)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}

// splitSuffixes は pflag が付け足した " (DEPRECATED: …)" と " (default …)" を説明文から外す。
func splitSuffixes(f *Flag) {
	const dep = " (DEPRECATED: "
	if strings.HasSuffix(f.Usage, ")") {
		if i := strings.LastIndex(f.Usage, dep); i >= 0 && !strings.Contains(f.Usage[i:], "\n") {
			f.Deprecated = f.Usage[i+len(dep) : len(f.Usage)-1]
			f.Usage = f.Usage[:i]
		}
	}
	const def = " (default "
	if strings.HasSuffix(f.Usage, ")") {
		if i := strings.LastIndex(f.Usage, def); i >= 0 && !strings.Contains(f.Usage[i:], "\n") {
			f.Default = f.Usage[i+len(def) : len(f.Usage)-1]
			f.HasDefault = true
			f.Usage = f.Usage[:i]
		}
	}
}
