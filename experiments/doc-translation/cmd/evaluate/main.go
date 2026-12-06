// evaluate は、訳文が要件（原文のまま残す語を残す、同じ用語を同じ訳語にする）を満たすかを確かめ、集計を書き出す。
//
//	go run ./cmd/evaluate -set results/claude-haiku/translations.json -out results/claude-haiku/eval.json
//	go run ./cmd/evaluate -set a.json -compare b.json   # 2つの訳文で違いの出た件数を数える
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"sort"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/check"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/glossary"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

func main() {
	unitsPath := flag.String("units", "results/units.json", "訳す単位の JSON")
	setPath := flag.String("set", "", "訳文の JSON")
	outPath := flag.String("out", "", "集計の書き出し先（空なら書き出さない）")
	comparePath := flag.String("compare", "", "比べる訳文の JSON（同じ ID の訳文が違う件数を数える）")
	glossaryPath := flag.String("glossary", "", "用語集の TSV（空なら glossary/glossary.tsv）")
	flag.Parse()

	var us []units.Unit
	if err := units.ReadJSON(*unitsPath, &us); err != nil {
		log.Fatal(err)
	}
	var set units.TranslationSet
	if err := units.ReadJSON(*setPath, &set); err != nil {
		log.Fatal(err)
	}
	g, err := glossary.Default()
	if *glossaryPath != "" {
		var f *os.File
		if f, err = os.Open(*glossaryPath); err == nil {
			g, err = glossary.Parse(f)
			f.Close()
		}
	}
	if err != nil {
		log.Fatal(err)
	}

	if *comparePath != "" {
		var other units.TranslationSet
		if err := units.ReadJSON(*comparePath, &other); err != nil {
			log.Fatal(err)
		}
		a := map[string]string{}
		for _, it := range set.Items {
			a[it.ID] = it.Ja
		}
		same, diff := 0, 0
		for _, it := range other.Items {
			if ja, ok := a[it.ID]; ok {
				if ja == it.Ja {
					same++
				} else {
					diff++
				}
			}
		}
		fmt.Printf("compared=%d same=%d different=%d\n", same+diff, same, diff)
		return
	}

	// 一部だけ訳した結果（2回訳して比べる試しなど）は、その ID だけを対象にする。
	in := map[string]bool{}
	for _, it := range set.Items {
		in[it.ID] = true
	}
	if len(set.Items) < len(us) {
		var sel []units.Unit
		for _, u := range us {
			if in[u.ID] {
				sel = append(sel, u)
			}
		}
		us = sel
	}

	s := check.Summarize(us, set, g)
	fmt.Printf("method=%q units=%d translated=%d notReturned=%d ok=%d\n", s.Method, s.Units, s.Translated, s.NotReturned, s.OKItems)
	fmt.Printf("tokensInSource=%d itemsWithMissingTokens=%d missingTokens=%d\n", s.TokensInSource, s.ItemsWithMissingTokens, s.MissingTokens)
	fmt.Printf("itemsWithMissingTerms=%d itemsWithVariants=%d lineMismatch=%d noJapanese=%d\n", s.ItemsWithMissingTerms, s.ItemsWithVariants, s.ItemsWithLineMismatch, s.ItemsWithNoJapanese)
	var vs []string
	for v, n := range s.VariantCounts {
		vs = append(vs, fmt.Sprintf("%s=%d", v, n))
	}
	sort.Strings(vs)
	fmt.Printf("variants=%v\n", vs)
	terms := map[string]int{}
	tokens := map[string]int{}
	for _, r := range s.Results {
		for _, t := range r.MissingTerms {
			terms[t]++
		}
		for _, t := range r.MissingTokens {
			tokens[t]++
		}
	}
	fmt.Printf("missingTerms=%v\n", terms)
	fmt.Printf("missingTokens=%v\n", tokens)
	var mixed []string
	for _, m := range s.MixedWords {
		mixed = append(mixed, fmt.Sprintf("%s(kept=%d,translated=%d)", m.Word, len(m.Kept), len(m.Translated)))
	}
	fmt.Printf("mixedWords=%d %v\n", len(s.MixedWords), mixed)
	if *outPath != "" {
		if err := units.WriteJSON(*outPath, s); err != nil {
			log.Fatal(err)
		}
	}
}
