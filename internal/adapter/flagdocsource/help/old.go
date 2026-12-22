package help

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、古いコンポーネントの --help の形を読む。

// tabbedEtcdFlag は、etcd 3.3 以前の起動オプションの行（字下げがタブ）。etcd 2.x の --cors の行だけは「-」が1つ
// （https://github.com/etcd-io/etcd/blob/v2.2.1/etcdmain/help.go）。
var tabbedEtcdFlag = regexp.MustCompile(`^\t--?([A-Za-z0-9])`)

func isTabbedEtcd(lines []string) bool {
	return slices.ContainsFunc(lines, tabbedEtcdFlag.MatchString)
}

// expandTabs は、行の頭のタブを空白2つずつに直した新しいスライスを返す。etcd 3.3 以前の --help は、これで etcd 3.4 以降と
// 同じ形になる（起動オプションの頭の「-」も2つにそろえる）。
func expandTabs(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		l = tabbedEtcdFlag.ReplaceAllString(l, "\t--$1")
		text := strings.TrimLeft(l, "\t")
		out[i] = strings.Repeat("  ", len(l)-len(text)) + text
	}
	return out
}

// oldPflagFlag は、Kubernetes v1.2 以前の pflag の FlagUsages の行。"--名前=値: 説明文" か、値を省ける起動オプション
// （bool など）の "--名前[=値]: 説明文" で、string の値は %q で囲む
// （https://github.com/kubernetes/kubernetes/blob/v1.2.0/Godeps/_workspace/src/github.com/spf13/pflag/flag.go?plain=1#L413-L447）。
var oldPflagFlag = regexp.MustCompile(`^(?:  -[A-Za-z0-9], |      )--([A-Za-z0-9][A-Za-z0-9._-]*)(\[?)=(.*)$`)

// isOldPflag は、見出しのあとの最初の起動オプションの行で見分ける（新しい pflag も、値を省ける起動オプションでは名前の
// すぐあとに "[=値]" を書くことがあるので、どれか1行が合うかでは見分けられない）。
func isOldPflag(lines []string) bool {
	start := slices.IndexFunc(lines, usageHeading.MatchString)
	if start < 0 {
		return false
	}
	first := slices.IndexFunc(lines[start:], kubeFlag.MatchString)
	return first >= 0 && oldPflagFlag.MatchString(lines[start+first])
}

// parseOldPflag は古い pflag の形を読む。型は出力にないので空にする。デフォルトは、ゼロ値でもいつも出ている。
// 起動オプションの行でない行は、前の説明文の続き（字下げは付かない）として読む。
func parseOldPflag(lines []string) []domain.FlagDoc {
	const section = "Flags"
	start := slices.IndexFunc(lines, usageHeading.MatchString)
	var out []domain.FlagDoc
	for _, line := range lines[start+1:] {
		if m := oldPflagFlag.FindStringSubmatch(line); m != nil {
			value, desc := oldPflagDefault(m[3], m[2] != "")
			out = append(out, domain.FlagDoc{Name: m[1], Default: value, Description: desc, Section: section})
			continue
		}
		if len(out) > 0 && line != "" {
			out[len(out)-1].Description += "\n" + line
		}
	}
	return out
}

// oldPflagDefault は、"--名前=" のあとの text を、デフォルト値（%q の形なら引用符を残す）と説明文に分ける。optional は、
// 値が "[=値]" の形で書かれていること。
func oldPflagDefault(text string, optional bool) (value, desc string) {
	end := ": "
	if optional {
		end = "]: "
	}
	if quoted, err := strconv.QuotedPrefix(text); err == nil {
		if desc, ok := strings.CutPrefix(text[len(quoted):], end); ok {
			return quoted, desc
		}
	}
	value, desc, _ = strings.Cut(text, end)
	return value, desc
}
