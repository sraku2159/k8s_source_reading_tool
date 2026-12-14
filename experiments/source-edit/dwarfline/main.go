// dwarfline は、ELF の DWARF の行の表から、関数 fn の入口の行と、その関数の行の表に出るファイル名を出す。
package main

import (
	"debug/dwarf"
	"debug/elf"
	"fmt"
	"os"
	"strings"
)

func main() {
	f, err := elf.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	d, err := f.DWARF()
	if err != nil {
		panic(err)
	}
	want := os.Args[2]
	r := d.Reader()
	for {
		cu, err := r.Next()
		if err != nil || cu == nil {
			return
		}
		if cu.Tag != dwarf.TagCompileUnit {
			r.SkipChildren()
			continue
		}
		lr, _ := d.LineReader(cu)
		for {
			e, err := r.Next()
			if err != nil || e == nil || e.Tag == 0 {
				break
			}
			if e.Tag == dwarf.TagSubprogram {
				name, _ := e.Val(dwarf.AttrName).(string)
				if name == want {
					low, _ := e.Val(dwarf.AttrLowpc).(uint64)
					var le dwarf.LineEntry
					if lr != nil && lr.SeekPC(low, &le) == nil {
						fmt.Printf("%s entry pc=%#x file=%s line=%d\n", name, low, le.File.Name, le.Line)
					}
					files := map[string]bool{}
					if lr != nil {
						for _, lf := range lr.Files() {
							if lf != nil && strings.HasSuffix(lf.Name, os.Args[3]) {
								files[lf.Name] = true
							}
						}
					}
					for n := range files {
						fmt.Println("  file in line table:", n)
					}
					return
				}
			}
			if e.Children {
				r.SkipChildren()
			}
		}
	}
}
