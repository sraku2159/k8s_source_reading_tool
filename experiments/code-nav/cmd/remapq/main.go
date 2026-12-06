// remapq は、ある参照先の行で書いた問い合わせを、別の参照先の行に置き換えて出力する。
//
//	remapq -old ~/src/kaidoku/kubernetes-v1.36.0 -new ~/src/kaidoku/kubernetes-v1.37.0 queries.json > queries-v1.37.0.json
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"

	"kaidoku-dev/experiments/code-nav/internal/query"
)

func main() {
	oldRoot := flag.String("old", "", "問い合わせを書いた参照先の作業ツリー")
	newRoot := flag.String("new", "", "置き換える先の参照先の作業ツリー")
	flag.Parse()
	qs, err := query.Load(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	out, err := query.Remap(qs, *oldRoot, *newRoot)
	if err != nil {
		log.Fatal(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"queries": out}); err != nil {
		log.Fatal(err)
	}
}
