package check

import (
	"regexp"
	"sort"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

// MixedWord は、説明文をまたいで、英語のまま残した説明文と訳した説明文が混ざっている英語の語である。
// 用語集にない語の用語のぶれ（signer を、ある説明文では英語のまま残し、別の説明文では「署名者」と訳す）を見つけるために使う。
// 訳した説明文どうしで訳語が違うもの（「署名者」と「署名元」）は見つけられない。
type MixedWord struct {
	Word       string   `json:"word"`       // 英語の語（小文字。複数形の s を落とした形）
	Kept       []string `json:"kept"`       // 訳文に英語のまま残っていた説明文の ID
	Translated []string `json:"translated"` // 訳文に英語の語がなかった説明文の ID
}

// chunk は識別子のようにつながった英数字と記号の並びである。client-ca-file や X-Remote-Group の中の語は、
// 単独の語として数えないために、この並びの単位で見る。
var chunk = regexp.MustCompile(`[A-Za-z0-9_\-/.{}#=:]+`)

var letters = regexp.MustCompile(`^[A-Za-z]{3,}$`)

// words は s の中で単独で現れる英語の語（3文字以上）を、stem した形で返す。
func words(s string) []string {
	var out []string
	for _, c := range chunk.FindAllString(s, -1) {
		c = strings.TrimRight(c, ".:")
		if letters.MatchString(c) {
			out = append(out, stem(c))
		}
	}
	return out
}

// stem は語を小文字にし、複数形の s を落とす。
func stem(w string) string {
	w = strings.ToLower(w)
	if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		w = strings.TrimSuffix(w, "s")
	}
	return w
}

// MixedWords は、訳文を説明文ごとに見て、原文の英語の語（原文のまま残す語を除く）が訳文に英語のまま残ったか、
// 訳されたかを数え、両方があった語を、少ないほうの件数の多い順に返す。
func MixedWords(us []units.Unit, ja map[string]string) []MixedWord {
	kept := map[string][]string{}
	translated := map[string][]string{}
	for _, u := range us {
		t, ok := ja[u.ID]
		if !ok {
			continue
		}
		src, dst := removeKeep(u, t)
		inDst := map[string]bool{}
		for _, w := range words(dst) {
			inDst[w] = true
		}
		seen := map[string]bool{}
		for _, w := range words(src) {
			if seen[w] {
				continue
			}
			seen[w] = true
			if inDst[w] {
				kept[w] = append(kept[w], u.ID)
			} else {
				translated[w] = append(translated[w], u.ID)
			}
		}
	}
	var out []MixedWord
	for w, k := range kept {
		if tr := translated[w]; len(tr) > 0 {
			out = append(out, MixedWord{Word: w, Kept: k, Translated: tr})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		mi, mj := min(len(out[i].Kept), len(out[i].Translated)), min(len(out[j].Kept), len(out[j].Translated))
		if mi != mj {
			return mi > mj
		}
		return out[i].Word < out[j].Word
	})
	return out
}
