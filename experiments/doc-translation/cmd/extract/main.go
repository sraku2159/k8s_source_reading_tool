// extract は、コンポーネントの --help の出力を解析し、フラグの一覧と、訳す単位を JSON に書き出す。
//
//	go run ./cmd/extract -help-dir testdata/help -out results
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/helpparse"
	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

func main() {
	helpDir := flag.String("help-dir", "testdata/help", "<コンポーネント>.txt を置いたディレクトリ")
	outDir := flag.String("out", "results", "出力先のディレクトリ")
	flag.Parse()

	var comps []units.ComponentFlags
	for _, c := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
		f, err := os.Open(filepath.Join(*helpDir, c+".txt"))
		if err != nil {
			log.Fatal(err)
		}
		flags, err := helpparse.Parse(f)
		f.Close()
		if err != nil {
			log.Fatalf("%s: %v", c, err)
		}
		comps = append(comps, units.ComponentFlags{Component: c, Flags: flags})
		total, deprecated := 0, 0
		for _, fl := range flags {
			total += utf8.RuneCountInString(fl.Usage)
			if fl.Deprecated != "" {
				deprecated++
			}
		}
		fmt.Printf("%s: flags=%d deprecated=%d usage_chars=%d\n", c, len(flags), deprecated, total)
	}
	us := units.Build(comps)
	tailChars := 0
	for _, u := range us {
		tailChars += utf8.RuneCountInString(u.Tail)
	}
	fmt.Printf("units=%d text_chars=%d tail_chars=%d\n", len(us), units.Chars(us), tailChars)

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatal(err)
	}
	if err := units.WriteJSON(filepath.Join(*outDir, "flags.json"), comps); err != nil {
		log.Fatal(err)
	}
	if err := units.WriteJSON(filepath.Join(*outDir, "units.json"), us); err != nil {
		log.Fatal(err)
	}
}
