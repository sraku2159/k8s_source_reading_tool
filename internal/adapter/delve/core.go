package delve

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/go-delve/delve/service/api"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gobinary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// goroutinePage は、Goroutines が1回の ListGoroutines で読む goroutine の数。
const goroutinePage = 1024

// CoreOpener は、コアダンプを dlv core で開く（agent.DumpOpener を満たす。判断の記録 0011 の「決めたこと」の2）。
// ダンプは箱の中に置き、箱のエージェントが開く。ダンプとバイナリは、このプロセスから読めるパスで渡す。
type CoreOpener struct {
	cfg Config
}

// NewCoreOpener は CoreOpener を返す。cfg のゼロ値の項目には既定値を使う（Config）。
func NewCoreOpener(cfg Config) *CoreOpener { return &CoreOpener{cfg: cfg} }

// OpenDump は、binary（ダンプを取ったプロセスのバイナリ）と core（そのコアダンプ）を dlv core で開く。
// どちらかのファイルがなければ domain.ErrNotFound を返す。dlv の版は binary の Go の版から選ぶ（Debugger と同じ）。
func (o *CoreOpener) OpenDump(ctx context.Context, core, binary string) (port.SnapshotView, error) {
	for _, f := range []string{core, binary} {
		if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("delve: dump file %s: %w", f, domain.ErrNotFound)
		}
	}
	info, err := gobinary.ReadInfo(binary)
	if err != nil {
		return nil, fmt.Errorf("delve: read the Go version of %s: %w", binary, err)
	}
	srv, err := launch(ctx, o.cfg, info, "core", binary, core)
	if err != nil {
		return nil, fmt.Errorf("delve: open dump %s: %w", core, err)
	}
	return &coreView{srv: srv, tree: srv.sourceTree(), refs: map[domain.ValueRef]valueRef{}}, nil
}

// coreView は port.SnapshotView を満たす。ダンプは動かないので、参照は閉じるまで使える。
type coreView struct {
	srv  *server
	tree sourcepath.Tree

	// mu はすべての操作を1つずつにする（1本の接続で dlv に送るため）。refs と nextRef と closed も守る。
	mu      sync.Mutex
	closed  bool
	refs    map[domain.ValueRef]valueRef
	nextRef int
}

// Goroutines は port.SnapshotView を満たす。
func (v *coreView) Goroutines(context.Context) ([]domain.Goroutine, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.ready(); err != nil {
		return nil, err
	}
	var out []domain.Goroutine
	for start := 0; ; {
		gs, next, err := v.srv.client.ListGoroutines(start, goroutinePage)
		if err != nil {
			return nil, fmt.Errorf("delve: list goroutines: %w", err)
		}
		for _, g := range gs {
			out = append(out, convertGoroutine(v.tree, g))
		}
		if next <= 0 {
			break
		}
		start = next
	}
	slices.SortFunc(out, func(a, b domain.Goroutine) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// convertGoroutine は Delve の goroutine を domain.Goroutine にする。Current は、ランタイムの中にいるときに
// そこを呼んだ自分たちのコードの位置（UserCurrentLoc）にする。
func convertGoroutine(tree sourcepath.Tree, g *api.Goroutine) domain.Goroutine {
	out := domain.Goroutine{ID: domain.GoroutineID(g.ID), Current: convertLocation(tree, g.UserCurrentLoc)}
	if g.StartLoc.Function != nil {
		out.Start = g.StartLoc.Function.Name()
	}
	return out
}

func convertLocation(tree sourcepath.Tree, l api.Location) domain.Frame {
	fr := domain.Frame{File: tree.Rel(l.File), Line: l.Line}
	if l.Function != nil {
		fr.Function = l.Function.Name()
	}
	return fr
}

// Stack は port.SnapshotView を満たす。
func (v *coreView) Stack(_ context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.ready(); err != nil {
		return nil, nil, err
	}
	return readStack(v.srv.client, v.tree, g, depth, v.refFunc(int64(g)))
}

// LoadValue は port.SnapshotView を満たす。
func (v *coreView) LoadValue(_ context.Context, ref domain.ValueRef) (domain.Value, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.ready(); err != nil {
		return domain.Value{}, err
	}
	r, ok := v.refs[ref]
	if !ok {
		return domain.Value{}, fmt.Errorf("delve: value %q: %w", ref, domain.ErrNotFound)
	}
	return loadValue(v.srv.client, ref, r, v.refFunc(r.goroutine))
}

// Close は port.SnapshotView を満たす。dlv を終わらせ、ソケットのディレクトリを消す。2回目以降は何もしない。
func (v *coreView) Close(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	v.closed = true
	v.refs = nil
	return v.srv.close(ctx)
}

func (v *coreView) ready() error {
	if v.closed {
		return fmt.Errorf("delve: the dump is closed: %w", domain.ErrNotReady)
	}
	return nil
}

// refFunc は、goroutine g のスコープで続きを読む参照を作る関数を返す。mu を持って使う。
func (v *coreView) refFunc(g int64) refFunc {
	return func(val *api.Variable, expr string) domain.ValueRef {
		v.nextRef++
		ref := domain.ValueRef("v" + strconv.Itoa(v.nextRef))
		v.refs[ref] = valueRef{name: val.Name, expr: expr, goroutine: g}
		return ref
	}
}
