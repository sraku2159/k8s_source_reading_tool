package check

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/glossary"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/helpparse"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

func testGlossary(t *testing.T) glossary.Glossary {
	t.Helper()
	g, err := glossary.Parse(strings.NewReader(
		"(?i)\\bnodes?\\b\tノード|Node\t\n" +
			"(?i)\\bclusters?\\b\tクラスター\tクラスタ!ー\n"))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestItemPasses(t *testing.T) {
	u := units.Unit{ID: "a", Text: "The cluster uses --node-cidr-mask-size of 24.\nSee 'node-ipam-controller'."}
	u.Keep = []string{"--node-cidr-mask-size", "24", "'node-ipam-controller'"}
	r := Item(u, "クラスターは 24 の --node-cidr-mask-size を使います。\n'node-ipam-controller' を参照してください。", testGlossary(t))
	if !r.OK() {
		t.Errorf("want OK, got %+v", r)
	}
}

func TestItemFindsProblems(t *testing.T) {
	u := units.Unit{ID: "a", Text: "The cluster uses --node-cidr-mask-size of 24.\nSee 'node-ipam-controller'."}
	// 語の崩れ（24 を「二十四」にした、引用符を「」にした）、用語のぶれ（クラスタ）、改行の数の違い。
	r := Item(u, "クラスタは二十四の --node-cidr-mask-size を使います。「node-ipam-controller」を参照してください。", testGlossary(t))
	if !reflect.DeepEqual(r.MissingTokens, []string{"24", "'node-ipam-controller'"}) {
		t.Errorf("MissingTokens = %q", r.MissingTokens)
	}
	if !reflect.DeepEqual(r.MissingTerms, []string{`(?i)\bclusters?\b`}) {
		t.Errorf("MissingTerms = %q", r.MissingTerms)
	}
	if !reflect.DeepEqual(r.Variants, []string{"クラスタ!ー"}) {
		t.Errorf("Variants = %q", r.Variants)
	}
	if !r.LineMismatch {
		t.Error("want LineMismatch")
	}
	if r.OK() {
		t.Error("want not OK")
	}
}

// 原文のまま残す語の中にある英語の用語（node-ipam-controller の node）は、用語集の確かめの対象にしない。
func TestItemIgnoresTermsInsideTokens(t *testing.T) {
	u := units.Unit{ID: "a", Text: "Enable node-ipam-controller."}
	u.Keep = []string{"node-ipam-controller"}
	r := Item(u, "node-ipam-controller を有効にします。", testGlossary(t))
	if len(r.MissingTerms) != 0 {
		t.Errorf("MissingTerms = %q", r.MissingTerms)
	}
}

func TestItemUntranslated(t *testing.T) {
	u := units.Unit{ID: "a", Text: "If true, enable profiling."}
	r := Item(u, "If true, enable profiling.", testGlossary(t))
	if !r.NoJapanese {
		t.Error("want NoJapanese")
	}
}

func TestSummarize(t *testing.T) {
	us := []units.Unit{{ID: "a", Text: "The cluster."}, {ID: "b", Text: "The node."}, {ID: "c", Text: "Other."}}
	set := units.TranslationSet{Items: []units.Translation{{ID: "a", Ja: "クラスタ。"}, {ID: "b", Ja: "ノード。"}}}
	s := Summarize(us, set, testGlossary(t))
	if s.Units != 3 || s.Translated != 2 || s.NotReturned != 1 || s.ItemsWithMissingTerms != 1 || s.ItemsWithVariants != 1 || s.OKItems != 1 {
		t.Errorf("summary = %+v", s)
	}
}

// 実際の説明文を訳さずにそのまま返したとき、原文のまま残す語はすべて残っていると判定されること
// （確かめの規則が、原文そのものを崩れと誤らないこと）。
func TestIdentityOnRealHelp(t *testing.T) {
	var comps []units.ComponentFlags
	for _, c := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
		f, err := os.Open(filepath.Join("..", "testdata", "help", c+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		flags, err := helpparse.Parse(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		comps = append(comps, units.ComponentFlags{Component: c, Flags: flags})
	}
	g, err := glossary.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range units.Build(comps) {
		r := Item(u, u.Text, g)
		if len(r.MissingTokens) > 0 || r.LineMismatch {
			t.Errorf("%s: identity translation reported %+v", u.Flags[0], r)
		}
	}
}
