// scipdump は、SCIP の索引から、名前に文字列を含むシンボルの情報と関係を出す（索引の中身を確かめるため）。
//
//	scipdump -index v1.36.0.scip TypedRateLimitingInterface#
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/scip-code/scip/bindings/go/scip"
)

func main() {
	index := flag.String("index", "", "SCIP の索引")
	flag.Parse()
	sub := flag.Arg(0)
	f, err := os.Open(*index)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	show := func(where string, si *scip.SymbolInformation) {
		hit := strings.Contains(si.Symbol, sub)
		for _, r := range si.Relationships {
			hit = hit || strings.Contains(r.Symbol, sub)
		}
		if !hit {
			return
		}
		fmt.Printf("%s %s kind=%v\n", where, si.Symbol, si.Kind)
		for _, r := range si.Relationships {
			fmt.Printf("    rel impl=%v ref=%v type=%v def=%v %s\n", r.IsImplementation, r.IsReference, r.IsTypeDefinition, r.IsDefinition, r.Symbol)
		}
	}
	v := scip.IndexVisitor{
		VisitMetadata: func(_ context.Context, m *scip.Metadata) error {
			fmt.Printf("metadata: tool=%s %s root=%s encoding=%v\n", m.ToolInfo.GetName(), m.ToolInfo.GetVersion(), m.ProjectRoot, m.TextDocumentEncoding)
			return nil
		},
		VisitDocument: func(_ context.Context, d *scip.Document) error {
			for _, si := range d.Symbols {
				show(d.RelativePath, si)
			}
			return nil
		},
		VisitExternalSymbol: func(_ context.Context, si *scip.SymbolInformation) error {
			show("external", si)
			return nil
		},
	}
	if err := v.ParseStreaming(context.Background(), bufio.NewReaderSize(f, 4<<20)); err != nil {
		log.Fatal(err)
	}
}
