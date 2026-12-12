// uprobe-rec は、Go のプログラムの関数の入口と RET の位置に uprobe を付け、止めずに呼び出しを記録する。
// 実験 #96 用の使い捨ての道具。
//
// 使い方:
//
//	uprobe-rec -bin <バイナリ> -sym <記号名> [-rets 770,2653,...] [-uretprobe] [-keystr]
//	           [-field 名前=レジスタ:型:道筋 ...] [-match <記号名の正規表現>] [-pid N] -dur 60s -out events.jsonl
package main

import (
	"bytes"
	"debug/elf"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
)

//go:embed rec.bpf.o
var bpfObj []byte

const nf = 6

type cfg struct {
	KeyStr uint32
	Stack  uint32
	_      uint32
	NF     uint32
	F      [nf]fieldSpec
}

type fval struct {
	V   uint64
	Err int32
	_   uint32
	S   [40]byte
}

type event struct {
	TS      uint64
	G       uint64
	AX      uint64
	Kind    uint32
	Len     uint32
	Key     [64]byte
	F       [nf]fval
	RetAddr uint64
	NStack  int64
	Stack   [64]uint64
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

func main() {
	bin := flag.String("bin", "", "対象のバイナリ")
	sym := flag.String("sym", "", "関数の記号名（入口と RET に付ける）")
	rets := flag.String("rets", "", "RET 命令の、関数の先頭からの位置（カンマ区切り）")
	uret := flag.Bool("uretprobe", false, "戻りを uretprobe で取る（Go では落ちる見込みを確かめる用）")
	keystr := flag.Bool("keystr", false, "入口で DI, SI を string として読む")
	stack := flag.Bool("stack", false, "入口で呼び出しのスタックを取り、関数名と行に直す")
	match := flag.String("match", "", "この正規表現に合う関数すべての入口に付ける（負荷を見る用）")
	pid := flag.Int("pid", 0, "このプロセスだけに付ける（0 なら、このバイナリを動かすすべてのプロセス）")
	dur := flag.Duration("dur", 60*time.Second, "記録する時間")
	outPath := flag.String("out", "", "イベントを書く JSONL（空なら書かない）")
	var fields multi
	flag.Var(&fields, "field", "入口で写すフィールド（名前=レジスタ:型:道筋）。何度でも")
	flag.Parse()

	var c cfg
	if *keystr {
		c.KeyStr = 1
	}
	var sy *symtab
	if *stack {
		c.Stack = 1
		var err error
		if sy, err = openSymtab(*bin); err != nil {
			log.Fatal(err)
		}
	}
	stackLens := []int{}
	stackFail := 0
	var fnames []string
	if len(fields) > 0 {
		ti, err := openDWARF(*bin)
		if err != nil {
			log.Fatal(err)
		}
		for _, s := range fields {
			n, fs, err := parseField(ti, s)
			if err != nil {
				log.Fatal(err)
			}
			if int(c.NF) == nf {
				log.Fatalf("フィールドは %d 個まで", nf)
			}
			c.F[c.NF] = fs
			c.NF++
			fnames = append(fnames, n)
			fmt.Fprintf(os.Stderr, "field %s: %+v\n", n, fs)
		}
	}

	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(bpfObj))
	if err != nil {
		log.Fatal(err)
	}
	coll, err := ebpf.NewCollection(spec)
	if err != nil {
		log.Fatal(err)
	}
	defer coll.Close()
	if err := coll.Maps["cfgmap"].Put(uint32(0), &c); err != nil {
		log.Fatal(err)
	}
	ex, err := link.OpenExecutable(*bin)
	if err != nil {
		log.Fatal(err)
	}
	opts := func(off uint64) *link.UprobeOptions { return &link.UprobeOptions{Offset: off, PID: *pid} }
	var links []link.Link
	t0 := time.Now()
	attach := func(s string, prog string, off uint64) {
		l, err := ex.Uprobe(s, coll.Programs[prog], opts(off))
		if err != nil {
			log.Fatalf("%s+%d: %v", s, off, err)
		}
		links = append(links, l)
	}
	if *sym != "" {
		attach(*sym, "on_enter", 0)
		for _, s := range strings.Split(*rets, ",") {
			if s == "" {
				continue
			}
			off, err := strconv.ParseUint(s, 0, 64)
			if err != nil {
				log.Fatal(err)
			}
			attach(*sym, "on_ret", off)
		}
		if *uret {
			l, err := ex.Uretprobe(*sym, coll.Programs["on_ret"], opts(0))
			if err != nil {
				log.Fatalf("uretprobe: %v", err)
			}
			links = append(links, l)
		}
	}
	if *match != "" {
		re := regexp.MustCompile(*match)
		f, err := elf.Open(*bin)
		if err != nil {
			log.Fatal(err)
		}
		syms, err := f.Symbols()
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		seen := map[string]bool{}
		for _, s := range syms {
			if elf.ST_TYPE(s.Info) != elf.STT_FUNC || s.Value == 0 || !re.MatchString(s.Name) || seen[s.Name] {
				continue
			}
			seen[s.Name] = true
			attach(s.Name, "on_enter", 0)
		}
	}
	attachDur := time.Since(t0)
	fmt.Fprintf(os.Stderr, "attached %d probes in %s\n", len(links), attachDur)
	defer func() {
		for _, l := range links {
			l.Close()
		}
	}()

	rd, err := ringbuf.NewReader(coll.Maps["events"])
	if err != nil {
		log.Fatal(err)
	}
	var w *json.Encoder
	if *outPath != "" {
		f, err := os.Create(*outPath)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		w = json.NewEncoder(f)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	go func() {
		select {
		case <-time.After(*dur):
		case <-stop:
		}
		rd.Close()
	}()

	open := map[uint64]uint64{}
	var lat []float64
	nEnter, nRet, nErr, unmatched, fieldErr := 0, 0, 0, 0, 0
	for {
		rec, err := rd.Read()
		if err != nil {
			if errors.Is(err, ringbuf.ErrClosed) {
				break
			}
			log.Fatal(err)
		}
		var e event
		raw := rec.RawSample
		if len(raw) < binary.Size(e) {
			raw = append(raw, make([]byte, binary.Size(e)-len(raw))...)
		}
		if err := binary.Read(bytes.NewReader(raw), binary.LittleEndian, &e); err != nil {
			log.Fatal(err)
		}
		o := map[string]any{"ts_ns": e.TS, "g": fmt.Sprintf("%x", e.G)}
		if e.Kind == 0 {
			nEnter++
			o["kind"] = "enter"
			if e.Len > 0 {
				o["key"] = string(e.Key[:e.Len])
			}
			for i, n := range fnames {
				fv := e.F[i]
				switch {
				case fv.Err >= 0:
					o[n] = fmt.Sprintf("<読めない段 %d>", fv.Err)
					fieldErr++
				case c.F[i].Kind == 0:
					l := fv.V
					if l > 40 {
						l = 40
					}
					o[n] = string(fv.S[:l])
				default:
					o[n] = fv.V
				}
			}
			if sy != nil {
				if e.NStack < 0 {
					stackFail++
					o["stack_err"] = e.NStack
				} else {
					n := int(e.NStack / 8)
					// stack[0] は probe の番地（関数の入口）。入口ではまだ自分のフレームを積んでいないので、
					// フレームポインタをたどる方法では呼び出し元が抜ける。[RSP] の戻り番地で補う。
					var frames []string
					for i, pc := range e.Stack[:n] {
						if i == 0 {
							frames = append(frames, sy.lookupPC(pc), sy.lookup(e.RetAddr)+" ([RSP] で補った)")
							continue
						}
						frames = append(frames, sy.lookup(pc))
					}
					o["stack"] = frames
					stackLens = append(stackLens, n)
				}
			}
			if *sym != "" && *match == "" {
				open[e.G] = e.TS
			}
		} else {
			nRet++
			o["kind"] = "ret"
			isErr := e.AX != 0
			o["err"] = isErr
			if isErr {
				nErr++
			}
			if t, ok := open[e.G]; ok {
				lat = append(lat, float64(e.TS-t)/1e3)
				delete(open, e.G)
			} else {
				unmatched++
			}
		}
		if w != nil {
			w.Encode(o)
		}
	}
	sort.Float64s(lat)
	pct := func(p float64) float64 {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(p*float64(len(lat)-1))]
	}
	sum := map[string]any{"probes": len(links), "attach_ms": attachDur.Milliseconds(), "enter": nEnter, "ret": nRet,
		"ret_err": nErr, "ret_without_enter": unmatched, "enter_without_ret": len(open), "field_read_errors": fieldErr,
		"stack_fail": stackFail, "stack_depths": depthSummary(stackLens), "lat_us_p50": pct(0.5), "lat_us_p99": pct(0.99), "lat_us_max": pct(1)}
	json.NewEncoder(os.Stdout).Encode(sum)
}
