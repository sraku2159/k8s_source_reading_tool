//go:build linux

// ebpftrace は案C（自作の eBPF）の試作。funcs/<数>/<プロセス>.json の位置に uprobe を置き、
// 命中したときに BPF のプログラムで値を読んで ring buffer に書く。ユーザー空間では記録を
// ファイルに書き、件数を数える。
//
//	sudo ebpftrace -mode deep -funcs funcs/10 -target kube-apiserver=<pid> -target ... \
//	     -out <dir> -label-file <file>
//
// SIGUSR1 を受けると、-label-file に書かれたラベルで、その時点の命中回数などを
// <dir>/snapshots.tsv に1行ずつ書く。SIGINT か SIGTERM で uprobe を外して終わる。
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
	"github.com/cilium/ebpf/rlimit"
	"golang.org/x/sys/unix"

	"kaidoku-dev/experiments/tracing-overhead/internal/ebpfrec"
	"kaidoku-dev/experiments/tracing-overhead/internal/sites"
)

type targets []string

func (t *targets) String() string     { return strings.Join(*t, ",") }
func (t *targets) Set(v string) error { *t = append(*t, v); return nil }

// probe は追跡の位置1つ。番号（cookie）は probes の添字。
type probe struct {
	proc string
	fn   string
	ret  bool
}

type target struct {
	name string
	pid  int
	set  sites.Set
	bin  *sites.Binary
}

func main() {
	mode := flag.String("mode", "args", "count、args、deep のどれか")
	funcsDir := flag.String("funcs", "", "funcs/<数> のディレクトリ")
	out := flag.String("out", ".", "記録を書くディレクトリ")
	labelFile := flag.String("label-file", "", "SIGUSR1 のときに読むラベルのファイル")
	validate := flag.String("validate", `\.syncDeployment$`, "値を読んで validate.jsonl に書く関数（正規表現）")
	ringSize := flag.Int("ringbuf", 64<<20, "ring buffer の大きさ（バイト）")
	var tgs targets
	flag.Var(&tgs, "target", "<プロセスの名前>=<pid>（繰り返し指定する）")
	flag.Parse()
	if err := run(ebpfrec.Mode(*mode), *funcsDir, *out, *labelFile, *validate, *ringSize, tgs); err != nil {
		log.Fatal(err)
	}
}

func run(mode ebpfrec.Mode, funcsDir, out, labelFile, validate string, ringSize int, tgs targets) error {
	if mode != ebpfrec.Count && mode != ebpfrec.Args && mode != ebpfrec.Deep {
		return fmt.Errorf("unknown mode %q", mode)
	}
	valRe, err := regexp.Compile(validate)
	if err != nil {
		return err
	}
	setup := time.Now()
	var ts []*target
	var probes []probe
	goidOffset := uint64(0)
	for i, tg := range tgs {
		name, pidStr, ok := strings.Cut(tg, "=")
		if !ok {
			return fmt.Errorf("bad -target %q", tg)
		}
		pid, err := strconv.Atoi(pidStr)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(filepath.Join(funcsDir, name+".json"))
		if err != nil {
			return err
		}
		var set sites.Set
		if err := json.Unmarshal(b, &set); err != nil {
			return err
		}
		if i == 0 {
			goidOffset = set.GoidOffset
		} else if set.GoidOffset != goidOffset {
			return fmt.Errorf("goid offset differs between binaries: %d and %d", goidOffset, set.GoidOffset)
		}
		t := &target{name: name, pid: pid, set: set}
		// スタックの PC を関数の名前に変えるのは deep のときだけなので、そのときだけバイナリを読む。
		if mode == ebpfrec.Deep {
			if t.bin, err = sites.Open(set.Binary); err != nil {
				return err
			}
		}
		ts = append(ts, t)
		for _, fn := range set.Funcs {
			probes = append(probes, probe{proc: name, fn: fn.Name})
			for range fn.Rets {
				probes = append(probes, probe{proc: name, fn: fn.Name, ret: true})
			}
		}
	}

	if err := rlimit.RemoveMemlock(); err != nil {
		return err
	}
	stats, err := ebpf.EnableStats(uint32(unix.BPF_STATS_RUN_TIME))
	if err != nil {
		return fmt.Errorf("enable stats: %w", err)
	}
	defer stats.Close()

	counts, err := ebpf.NewMap(&ebpf.MapSpec{Name: "counts", Type: ebpf.PerCPUArray, KeySize: 4, ValueSize: 8, MaxEntries: uint32(len(probes))})
	if err != nil {
		return fmt.Errorf("counts map: %w", err)
	}
	defer counts.Close()
	lost, err := ebpf.NewMap(&ebpf.MapSpec{Name: "lost", Type: ebpf.PerCPUArray, KeySize: 4, ValueSize: 8, MaxEntries: 1})
	if err != nil {
		return fmt.Errorf("lost map: %w", err)
	}
	defer lost.Close()
	var events *ebpf.Map
	if mode != ebpfrec.Count {
		events, err = ebpf.NewMap(&ebpf.MapSpec{Name: "events", Type: ebpf.RingBuf, MaxEntries: uint32(ringSize)})
		if err != nil {
			return fmt.Errorf("events map: %w", err)
		}
		defer events.Close()
	}
	prog, err := ebpf.NewProgramWithOptions(&ebpf.ProgramSpec{
		Name:         "trace_" + string(mode),
		Type:         ebpf.Kprobe,
		Instructions: buildProgram(mode, counts, lost, events, goidOffset),
		License:      "GPL",
	}, ebpf.ProgramOptions{LogLevel: ebpf.LogLevelBranch})
	if err != nil {
		var ve *ebpf.VerifierError
		if errors.As(err, &ve) {
			log.Printf("verifier: %+v", ve)
		}
		return fmt.Errorf("load program: %w", err)
	}
	defer prog.Close()

	// 位置ごとに uprobe を置く。位置はシンボルからのオフセットで渡し、ファイルのオフセットへの
	// 変換は cilium/ebpf に任せる。
	var links []link.Link
	defer func() {
		for _, l := range links {
			l.Close()
		}
	}()
	cookie := uint64(0)
	for _, t := range ts {
		ex, err := link.OpenExecutable(t.set.Binary)
		if err != nil {
			return err
		}
		for _, fn := range t.set.Funcs {
			pcs := append([]uint64{fn.Probe}, fn.Rets...)
			for _, pc := range pcs {
				l, err := ex.Uprobe(fn.Name, prog, &link.UprobeOptions{PID: t.pid, Offset: pc - fn.Entry, Cookie: cookie})
				if err != nil {
					return fmt.Errorf("%s %s+%#x: %w", t.name, fn.Name, pc-fn.Entry, err)
				}
				links = append(links, l)
				cookie++
			}
		}
	}
	log.Printf("ready mode=%s probes=%d setup=%s", mode, len(links), time.Since(setup))

	var received, written atomic.Uint64
	var wg sync.WaitGroup
	var rd *ringbuf.Reader
	if events != nil {
		rd, err = ringbuf.NewReader(events)
		if err != nil {
			return err
		}
		evf, err := os.Create(filepath.Join(out, "events.bin"))
		if err != nil {
			return err
		}
		valf, err := os.Create(filepath.Join(out, "validate.jsonl"))
		if err != nil {
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer evf.Close()
			defer valf.Close()
			consume(rd, mode, probes, ts, valRe, evf, valf, &received, &written)
		}()
	}

	snapf, err := os.Create(filepath.Join(out, "snapshots.tsv"))
	if err != nil {
		return err
	}
	defer snapf.Close()
	snapshot := func(label string) {
		perProc, total := readCounts(counts, probes)
		lostN := sumPerCPU(lost, 0)
		st, _ := prog.Stats()
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, t := range ts {
			fmt.Fprintf(snapf, "%s\t%s\t%s\thits\t%d\n", label, now, t.name, perProc[t.name])
		}
		fmt.Fprintf(snapf, "%s\t%s\tall\thits\t%d\n", label, now, total)
		fmt.Fprintf(snapf, "%s\t%s\tall\tlost\t%d\n", label, now, lostN)
		fmt.Fprintf(snapf, "%s\t%s\tall\treceived\t%d\n", label, now, received.Load())
		if st != nil {
			fmt.Fprintf(snapf, "%s\t%s\tall\tbpf_run_cnt\t%d\n", label, now, st.RunCount)
			fmt.Fprintf(snapf, "%s\t%s\tall\tbpf_run_time_ns\t%d\n", label, now, st.Runtime.Nanoseconds())
			fmt.Fprintf(snapf, "%s\t%s\tall\tbpf_recursion_misses\t%d\n", label, now, st.RecursionMisses)
		}
		snapf.Sync()
	}

	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGUSR1, syscall.SIGINT, syscall.SIGTERM)
	for s := range sig {
		if s == syscall.SIGUSR1 {
			label := "unlabeled"
			if b, err := os.ReadFile(labelFile); err == nil {
				label = strings.TrimSpace(string(b))
			}
			snapshot(label)
			continue
		}
		break
	}
	// uprobe を外してから、ring buffer に残った記録を読み切る。
	for _, l := range links {
		l.Close()
	}
	links = nil
	time.Sleep(500 * time.Millisecond)
	if rd != nil {
		rd.Close()
		wg.Wait()
	}
	snapshot("stop")
	_, total := readCounts(counts, probes)
	log.Printf("stopped hits=%d received=%d written=%d lost=%d", total, received.Load(), written.Load(), sumPerCPU(lost, 0))
	return nil
}

func consume(rd *ringbuf.Reader, mode ebpfrec.Mode, probes []probe, ts []*target, valRe *regexp.Regexp,
	evf, valf *os.File, received, written *atomic.Uint64) {
	w := bufio.NewWriterSize(evf, 1<<20)
	defer w.Flush()
	vw := bufio.NewWriter(valf)
	defer vw.Flush()
	venc := json.NewEncoder(vw)
	byName := map[string]*target{}
	for _, t := range ts {
		byName[t.name] = t
	}
	var rec ringbuf.Record
	for {
		if err := rd.ReadInto(&rec); err != nil {
			if !errors.Is(err, ringbuf.ErrClosed) {
				log.Printf("ringbuf: %v", err)
			}
			return
		}
		received.Add(1)
		if _, err := w.Write(rec.RawSample); err == nil {
			written.Add(1)
		}
		r, err := ebpfrec.Decode(rec.RawSample, mode)
		if err != nil || r.Cookie >= uint64(len(probes)) {
			continue
		}
		p := probes[r.Cookie]
		if !valRe.MatchString(p.fn) {
			continue
		}
		venc.Encode(validation(r, p, byName[p.proc], mode))
	}
}

// Validation は、値を読めているかを確かめるための記録。案A の dlvtrace の validate.jsonl と同じ形。
type Validation struct {
	Proc   string   `json:"proc"`
	Func   string   `json:"func"`
	Return bool     `json:"return"`
	Goid   uint64   `json:"goid"`
	Tid    uint32   `json:"tid"`
	Key    string   `json:"key,omitempty"`
	Stack  []string `json:"stack,omitempty"`
	Errors []string `json:"errors,omitempty"`
}

func validation(r ebpfrec.Record, p probe, t *target, mode ebpfrec.Mode) Validation {
	v := Validation{Proc: p.proc, Func: p.fn, Return: p.ret, Goid: r.Goid, Tid: r.Tid}
	if mode != ebpfrec.Deep || p.ret {
		return v
	}
	// syncDeployment(ctx context.Context, key string) のレシーバは R0、ctx は R1 と R2、
	// key は R3（ポインタ）と R4（長さ）に入る（ABIInternal）。
	if strings.HasSuffix(p.fn, ".syncDeployment") {
		s, trunc, err := r.String(3, 4)
		if err != nil {
			v.Errors = append(v.Errors, err.Error())
		} else if trunc {
			v.Errors = append(v.Errors, "key truncated")
		}
		v.Key = s
	}
	if r.StackErr != 0 {
		v.Errors = append(v.Errors, fmt.Sprintf("bpf_get_stack: errno %d", r.StackErr))
	}
	for _, pc := range r.Stack {
		name := fmt.Sprintf("%#x", pc)
		// スタックの2つ目以降は戻り先なので、呼び出しの命令の位置（pc-4）で関数を引く。
		look := pc
		if len(v.Stack) > 0 {
			look = pc - 4
		}
		if fn := t.bin.FuncAt(look); fn != nil {
			name = fn.Name
		}
		v.Stack = append(v.Stack, name)
	}
	return v
}

func readCounts(m *ebpf.Map, probes []probe) (map[string]uint64, uint64) {
	per := map[string]uint64{}
	var total uint64
	for i, p := range probes {
		n := sumPerCPU(m, uint32(i))
		per[p.proc] += n
		total += n
	}
	return per, total
}

func sumPerCPU(m *ebpf.Map, key uint32) uint64 {
	var vals []uint64
	if err := m.Lookup(key, &vals); err != nil {
		return 0
	}
	var s uint64
	for _, v := range vals {
		s += v
	}
	return s
}
