// lspbench は gopls を LSP で起動し、最初の読み込みの時間とメモリ、問い合わせの応答時間と答えを測る。
//
//	lspbench -root ~/src/kaidoku/kubernetes-v1.36.0 -queries queries.json -out result.json
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"kaidoku-dev/experiments/code-nav/internal/lsp"
	"kaidoku-dev/experiments/code-nav/internal/query"
)

type config struct {
	gopls      string
	root       string
	queries    string
	out        string
	cache      string
	repeat     int
	goos       string
	tags       string
	dirFilters string
	waitDiag   bool
	timeout    time.Duration
}

func main() {
	var c config
	flag.StringVar(&c.gopls, "gopls", "gopls", "gopls の実行ファイル")
	flag.StringVar(&c.root, "root", "", "Kubernetes の作業ツリー")
	flag.StringVar(&c.queries, "queries", "queries.json", "問い合わせのファイル")
	flag.StringVar(&c.out, "out", "", "結果の JSON の出力先（空なら標準出力）")
	flag.StringVar(&c.cache, "cache", "", "GOPLSCACHE に渡すディレクトリ（空なら既定の場所）")
	flag.IntVar(&c.repeat, "repeat", 5, "問い合わせごとの回数")
	flag.StringVar(&c.goos, "goos", "linux", "build.env の GOOS")
	flag.StringVar(&c.tags, "tags", "selinux,notest", "ビルドタグ")
	flag.StringVar(&c.dirFilters, "directory-filters", "", "directoryFilters（カンマ区切り）")
	flag.BoolVar(&c.waitDiag, "wait-diag", true, "読み込みのあとの全体の診断が終わるのを待ってから問い合わせる")
	flag.DurationVar(&c.timeout, "timeout", 60*time.Minute, "全体の制限時間")
	flag.Parse()
	if c.root == "" {
		log.Fatal("-root is required")
	}
	res, err := run(c)
	if err != nil {
		log.Fatal(err)
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	if c.out == "" {
		os.Stdout.Write(append(b, '\n'))
	} else if err := os.WriteFile(c.out, append(b, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
	printSummary(res)
}

// Result は1回の計測の結果である。
type Result struct {
	Root        string           `json:"root"`
	GoplsCache  string           `json:"goplsCache"`
	Settings    map[string]any   `json:"settings"`
	InitMs      int64            `json:"initializeMs"`
	LoadMs      int64            `json:"loadMs"`
	DiagMs      int64            `json:"diagMs,omitempty"`
	RSSAtLoadMB int64            `json:"rssAtLoadMB"`
	RSSAtDiagMB int64            `json:"rssAtDiagMB,omitempty"`
	RSSEndMB    int64            `json:"rssAfterQueriesMB"`
	PeakRSSMB   int64            `json:"peakSampledRssMB"`
	MaxRSSMB    int64            `json:"maxrssMB"`
	CacheMB     int64            `json:"cacheMB"`
	Diagnostics int              `json:"publishDiagnostics"`
	Queries     []QueryResult    `json:"queries"`
	Progress    []progressRecord `json:"progress"`
}

// QueryResult は1つの問い合わせの結果である。
type QueryResult struct {
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	FirstMs  float64      `json:"firstMs"`
	RestMs   []float64    `json:"restMs"`
	MedianMs float64      `json:"restMedianMs"`
	MaxMs    float64      `json:"restMaxMs"`
	Answers  []string     `json:"answers"`
	Callers  []string     `json:"callers,omitempty"`
	Check    query.Result `json:"check"`
	Error    string       `json:"error,omitempty"`
}

type progressRecord struct {
	AtMs    int64  `json:"atMs"`
	Kind    string `json:"kind"`
	Title   string `json:"title,omitempty"`
	Message string `json:"message,omitempty"`
}

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

type location struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

type callItem struct {
	Name           string   `json:"name"`
	URI            string   `json:"uri"`
	Range          lspRange `json:"range"`
	SelectionRange lspRange `json:"selectionRange"`
}

func uriOf(path string) string { return "file://" + path }

func pathOf(uri string) string { return strings.TrimPrefix(uri, "file://") }

func run(c config) (*Result, error) {
	root, err := filepath.Abs(c.root)
	if err != nil {
		return nil, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, err
	}
	qs, err := query.Load(c.queries)
	if err != nil {
		return nil, err
	}
	settings := map[string]any{
		"buildFlags":              []string{"-tags=" + c.tags},
		"env":                     map[string]string{"GOOS": c.goos},
		"verboseWorkDoneProgress": true,
	}
	if c.dirFilters != "" {
		settings["directoryFilters"] = strings.Split(c.dirFilters, ",")
	}
	res := &Result{Root: root, GoplsCache: c.cache, Settings: settings}

	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	cmd := exec.Command(c.gopls, "serve")
	cmd.Dir = root
	cmd.Env = os.Environ()
	if c.cache != "" {
		cmd.Env = append(cmd.Env, "GOPLSCACHE="+c.cache)
	}
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sampler := startSampler(cmd.Process.Pid)

	var (
		mu         sync.Mutex
		t0         = time.Now()
		titles     = map[string]string{}
		loadDone   = make(chan struct{})
		diagDone   = make(chan struct{})
		loadOnce   sync.Once
		diagOnce   sync.Once
		diagnostic int
	)
	handlers := lsp.Handlers{
		Notify: func(method string, params json.RawMessage) {
			mu.Lock()
			defer mu.Unlock()
			switch method {
			case "textDocument/publishDiagnostics":
				diagnostic++
			case "$/progress":
				var p struct {
					Token any `json:"token"`
					Value struct {
						Kind    string `json:"kind"`
						Title   string `json:"title"`
						Message string `json:"message"`
					} `json:"value"`
				}
				if json.Unmarshal(params, &p) != nil {
					return
				}
				tok := fmt.Sprint(p.Token)
				if p.Value.Kind == "begin" {
					titles[tok] = p.Value.Title
				}
				title := titles[tok]
				if p.Value.Kind != "report" {
					res.Progress = append(res.Progress, progressRecord{time.Since(t0).Milliseconds(), p.Value.Kind, title, p.Value.Message})
				}
				if p.Value.Kind == "end" {
					switch {
					case title == "Setting up workspace":
						loadOnce.Do(func() { close(loadDone) })
					case strings.Contains(strings.ToLower(title), "diagnos"):
						diagOnce.Do(func() { close(diagDone) })
					}
				}
			}
		},
		Request: func(method string, params json.RawMessage) (any, error) {
			if method == "workspace/configuration" {
				var p struct {
					Items []json.RawMessage `json:"items"`
				}
				_ = json.Unmarshal(params, &p)
				out := make([]any, len(p.Items))
				for i := range out {
					out[i] = settings
				}
				return out, nil
			}
			return nil, nil
		},
	}
	conn := lsp.NewConn(stdout, stdin, handlers)

	initParams := map[string]any{
		"processId":             os.Getpid(),
		"rootUri":               uriOf(root),
		"workspaceFolders":      []map[string]string{{"uri": uriOf(root), "name": filepath.Base(root)}},
		"initializationOptions": settings,
		"capabilities": map[string]any{
			"window":    map[string]any{"workDoneProgress": true},
			"workspace": map[string]any{"configuration": true, "workspaceFolders": true},
			"textDocument": map[string]any{
				"definition":         map[string]any{"linkSupport": false},
				"implementation":     map[string]any{"linkSupport": false},
				"references":         map[string]any{},
				"callHierarchy":      map[string]any{},
				"publishDiagnostics": map[string]any{},
			},
		},
	}
	if err := conn.Call(ctx, "initialize", initParams, nil); err != nil {
		return nil, fmt.Errorf("initialize: %w", err)
	}
	res.InitMs = time.Since(t0).Milliseconds()
	t0 = time.Now()
	if err := conn.Notify("initialized", map[string]any{}); err != nil {
		return nil, err
	}
	select {
	case <-loadDone:
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for load: %w", ctx.Err())
	}
	res.LoadMs = time.Since(t0).Milliseconds()
	res.RSSAtLoadMB = sampler.current() / 1024
	log.Printf("loaded in %dms, rss %dMB", res.LoadMs, res.RSSAtLoadMB)
	if c.waitDiag {
		select {
		case <-diagDone:
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for diagnostics: %w", ctx.Err())
		}
		res.DiagMs = time.Since(t0).Milliseconds()
		res.RSSAtDiagMB = sampler.current() / 1024
		log.Printf("diagnosed in %dms, rss %dMB", res.DiagMs, res.RSSAtDiagMB)
	}

	for _, q := range qs {
		qr := runQuery(ctx, conn, root, q, c.repeat)
		log.Printf("%s: first %.0fms, median %.0fms, found %d/%d, got %d %s", qr.Name, qr.FirstMs, qr.MedianMs, qr.Check.Found, qr.Check.Want, qr.Check.Got, qr.Error)
		res.Queries = append(res.Queries, qr)
	}
	res.RSSEndMB = sampler.current() / 1024

	_ = conn.Call(ctx, "shutdown", nil, nil)
	_ = conn.Notify("exit", nil)
	_ = conn.Close()
	_ = cmd.Wait()
	res.PeakRSSMB = sampler.stop() / 1024
	if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		maxrss := int64(ru.Maxrss)
		if runtime.GOOS == "darwin" {
			maxrss /= 1024 // darwin は byte、linux は KB
		}
		res.MaxRSSMB = maxrss / 1024
	}
	if c.cache != "" {
		res.CacheMB = dirSize(c.cache) >> 20
	}
	mu.Lock()
	res.Diagnostics = diagnostic
	mu.Unlock()
	return res, nil
}

func runQuery(ctx context.Context, conn *lsp.Conn, root string, q query.Query, repeat int) QueryResult {
	qr := QueryResult{Name: q.Name, Kind: q.Kind}
	path := filepath.Join(root, q.File)
	text, err := os.ReadFile(path)
	if err != nil {
		qr.Error = err.Error()
		return qr
	}
	doc := map[string]any{"uri": uriOf(path)}
	_ = conn.Notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uriOf(path), "languageId": "go", "version": 1, "text": string(text)},
	})
	pos := position{Line: q.Line - 1, Character: q.Col - 1}
	for i := 0; i < repeat; i++ {
		start := time.Now()
		answers, callers, err := ask(ctx, conn, root, q.Kind, doc, pos)
		ms := float64(time.Since(start).Microseconds()) / 1000
		if err != nil {
			qr.Error = err.Error()
			return qr
		}
		if i == 0 {
			qr.FirstMs = ms
			qr.Answers = slices.Compact(slices.Sorted(slices.Values(answers)))
			qr.Callers = callers
			qr.Check = q.Compare(answers)
		} else {
			qr.RestMs = append(qr.RestMs, ms)
		}
	}
	if len(qr.RestMs) > 0 {
		s := slices.Sorted(slices.Values(qr.RestMs))
		qr.MedianMs = s[len(s)/2]
		qr.MaxMs = s[len(s)-1]
	}
	_ = conn.Notify("textDocument/didClose", map[string]any{"textDocument": doc})
	return qr
}

func ask(ctx context.Context, conn *lsp.Conn, root, kind string, doc map[string]any, pos position) ([]string, []string, error) {
	params := map[string]any{"textDocument": doc, "position": pos}
	var locs []location
	switch kind {
	case query.KindDefinition:
		if err := conn.Call(ctx, "textDocument/definition", params, &locs); err != nil {
			return nil, nil, err
		}
	case query.KindImplementation:
		if err := conn.Call(ctx, "textDocument/implementation", params, &locs); err != nil {
			return nil, nil, err
		}
	case query.KindReferences:
		params["context"] = map[string]any{"includeDeclaration": false}
		if err := conn.Call(ctx, "textDocument/references", params, &locs); err != nil {
			return nil, nil, err
		}
	case query.KindIncomingCalls:
		var items []json.RawMessage
		if err := conn.Call(ctx, "textDocument/prepareCallHierarchy", params, &items); err != nil {
			return nil, nil, err
		}
		if len(items) == 0 {
			return nil, nil, nil
		}
		var calls []struct {
			From       callItem   `json:"from"`
			FromRanges []lspRange `json:"fromRanges"`
		}
		if err := conn.Call(ctx, "callHierarchy/incomingCalls", map[string]any{"item": items[0]}, &calls); err != nil {
			return nil, nil, err
		}
		var out, callers []string
		for _, c := range calls {
			callers = append(callers, c.From.Name+" "+query.Loc(pathOf(c.From.URI), root, c.From.SelectionRange.Start.Line))
			for _, r := range c.FromRanges {
				out = append(out, query.Loc(pathOf(c.From.URI), root, r.Start.Line))
			}
		}
		return out, callers, nil
	default:
		return nil, nil, fmt.Errorf("unknown kind %q", kind)
	}
	var out []string
	for _, l := range locs {
		out = append(out, query.Loc(pathOf(l.URI), root, l.Range.Start.Line))
	}
	return out, nil, nil
}

type sampler struct {
	mu   sync.Mutex
	last int64
	peak int64
	done chan struct{}
	wg   sync.WaitGroup
}

// startSampler は pid の RSS（KB）を0.5秒ごとに ps で読む。
func startSampler(pid int) *sampler {
	s := &sampler{done: make(chan struct{})}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
			if err == nil {
				if kb, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
					s.mu.Lock()
					s.last = kb
					s.peak = max(s.peak, kb)
					s.mu.Unlock()
				}
			}
			select {
			case <-s.done:
				return
			case <-t.C:
			}
		}
	}()
	return s
}

func (s *sampler) current() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *sampler) stop() int64 {
	close(s.done)
	s.wg.Wait()
	return s.peak
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

func printSummary(r *Result) {
	fmt.Fprintf(os.Stderr, "load %dms diag %dms | rss load %dMB diag %dMB end %dMB peak %dMB maxrss %dMB | cache %dMB\n",
		r.LoadMs, r.DiagMs, r.RSSAtLoadMB, r.RSSAtDiagMB, r.RSSEndMB, r.PeakRSSMB, r.MaxRSSMB, r.CacheMB)
	for _, q := range r.Queries {
		fmt.Fprintf(os.Stderr, "%-34s first %8.1fms median %7.1fms max %7.1fms found %d/%d got %d missing %v %s\n",
			q.Name, q.FirstMs, q.MedianMs, q.MaxMs, q.Check.Found, q.Check.Want, q.Check.Got, q.Check.Missing, q.Error)
	}
}
