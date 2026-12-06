// sites は、観測する関数の一覧と、関数ごとに追跡を置く位置を求めて JSON に書く。
//
//	sites -binary kube-apiserver -process kube-apiserver -roots funcs/roots.tsv \
//	      -quota 15 -repo ~/kubernetes -out funcs/50/kube-apiserver.json
//	sites -binary kube-scheduler -lookup '<関数名>'   関数1つの位置を表示する
//
// roots.tsv は「プロセスの名前<TAB>関数の名前」の行。-process に一致する行の関数を根にし、
// bl の呼び先を幅優先でたどって、Kubernetes のリポジトリの中の関数を quota 個まで選ぶ。
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"kaidoku-dev/experiments/tracing-overhead/internal/sites"
)

func main() {
	binPath := flag.String("binary", "", "解析するバイナリ")
	process := flag.String("process", "", "プロセスの名前（roots の1列目）")
	roots := flag.String("roots", "", "根の関数の一覧（プロセスの名前<TAB>関数の名前）")
	quota := flag.Int("quota", 0, "選ぶ関数の数")
	repo := flag.String("repo", os.ExpandEnv("$HOME/kubernetes"), "Kubernetes のリポジトリのパス")
	out := flag.String("out", "", "書き出す JSON のファイル")
	lookup := flag.String("lookup", "", "関数1つの位置を表示する")
	flag.Parse()

	b, err := sites.Open(*binPath)
	if err != nil {
		log.Fatal(err)
	}
	defer b.Close()

	if *lookup != "" {
		fn := b.Lookup(*lookup)
		if fn == nil {
			log.Fatalf("%s not found", *lookup)
		}
		s, err := b.Site(fn, 0)
		if err != nil {
			log.Fatal(err)
		}
		json.NewEncoder(os.Stdout).Encode(s)
		return
	}

	names, err := readRoots(*roots, *process)
	if err != nil {
		log.Fatal(err)
	}
	funcs, err := b.Select(names, *quota, sites.InRepo(*repo))
	if err != nil {
		log.Fatal(err)
	}
	if len(funcs) < *quota {
		log.Fatalf("only %d functions found for quota %d", len(funcs), *quota)
	}
	goid, err := b.GoidOffset()
	if err != nil {
		log.Fatal(err)
	}
	set := sites.Set{Process: *process, Binary: *binPath, GoidOffset: goid, Funcs: funcs}
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", " ")
	if err := enc.Encode(set); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
	atEntry := 0
	for _, fn := range funcs {
		if fn.ProbeAtEntry {
			atEntry++
		}
	}
	fmt.Printf("%s: funcs=%d probes=%d probeAtEntry=%d goidOffset=%d\n", *process, len(funcs), set.Probes(), atEntry, goid)
}

func readRoots(path, process string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, name, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("bad line %q", line)
		}
		if p == process {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no roots for %s", process)
	}
	return names, sc.Err()
}
