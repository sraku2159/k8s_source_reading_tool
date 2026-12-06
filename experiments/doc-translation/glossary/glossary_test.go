package glossary

import (
	"reflect"
	"strings"
	"testing"
)

const tsv = "# comment\n" +
	"(?i)\\bclusters?\\b\tクラスター\tクラスタ!ー\n" +
	"(?i)\\bfeature[- ]gates?\\b\tフィーチャーゲート\t機能ゲート\n" +
	"(?i)\\bnodes?\\b\tノード|Node\t\n"

func TestParse(t *testing.T) {
	g, err := Parse(strings.NewReader(tsv))
	if err != nil {
		t.Fatal(err)
	}
	if len(g) != 3 {
		t.Fatalf("got %d entries", len(g))
	}
	if !reflect.DeepEqual(g[2].Ja, []string{"ノード", "Node"}) || len(g[2].Variants) != 0 {
		t.Errorf("entry 2 = %+v", g[2])
	}
}

func TestMissingTerms(t *testing.T) {
	g, _ := Parse(strings.NewReader(tsv))
	cases := []struct {
		src, dst string
		want     []string
	}{
		{"The cluster uses feature gates.", "クラスターはフィーチャーゲートを使います。", nil},
		{"The cluster uses feature gates.", "クラスタは機能ゲートを使います。", []string{`(?i)\bclusters?\b`, `(?i)\bfeature[- ]gates?\b`}},
		{"Nodes are listed.", "Node の一覧を出します。", nil},
		{"Nodes are listed.", "一覧を出します。", []string{`(?i)\bnodes?\b`}},
	}
	for _, c := range cases {
		got := g.MissingTerms(c.src, c.dst)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("MissingTerms(%q, %q) = %q, want %q", c.src, c.dst, got, c.want)
		}
	}
}

func TestVariants(t *testing.T) {
	g, _ := Parse(strings.NewReader(tsv))
	got := g.Variants("クラスタとクラスターと機能ゲート")
	want := []string{"クラスタ!ー", "機能ゲート"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Variants = %q, want %q", got, want)
	}
	if v := g.Variants("クラスターとフィーチャーゲート"); len(v) != 0 {
		t.Errorf("unexpected variants %q", v)
	}
}

func TestDefaultGlossaryLoads(t *testing.T) {
	g, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if len(g) < 30 {
		t.Errorf("default glossary has only %d entries", len(g))
	}
}
