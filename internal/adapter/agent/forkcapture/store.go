package forkcapture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// スナップショット1つは、縮めたコアダンプ（<ID>.core.zst）、開くときに使うバイナリ（<ID>.bin）、目録（<ID>.json）の3つの
// ファイル。目録は最後に書くので、目録のあるスナップショットはコアダンプも揃っている。バイナリは、取ったときのビルドへの
// ハードリンク（agent.KeepBinary）。コンポーネントをビルドし直すと前のビルドは消えるが、リンクがあるあいだは中身が残る。
// バイナリを残すようにする前（#976）に取ったものには、<ID>.bin がないことがある。
const (
	coreSuffix = ".core.zst"
	binSuffix  = ".bin"
	metaSuffix = ".json"
	// tmpSuffix は、名前を変える前の目録に付ける。
	tmpSuffix = ".tmp"
)

// meta は目録のファイルの中身。
type meta struct {
	Capture domain.Capture `json:"capture"`
	// Binary は、スナップショットを取ったプロセスのバイナリの、取ったときのパス。ビルドし直すと消える。
	Binary string `json:"binary"`
}

// zstdLevel は縮める強さ。zstd の -3 にあたる（実験 0024 で、1つ 0.5〜0.6 秒で約 1/8 になった強さ）。
const zstdLevel = zstd.SpeedDefault

// store は、止まっているスナップショット child のコアダンプを取ってスナップショットを捨て、縮めて置き、バイナリを残し、目録を
// 書く。返す Capture には、ディスクで使う大きさとバイナリのことを入れる。失敗してもスナップショットは捨て、置いたファイルは消す。
func (c *Captures) store(ctx context.Context, x domain.Capture, binary string, child int) (domain.Capture, error) {
	if err := agent.KeepBinary(binary, c.binaryPath(x.ID)); err != nil {
		_ = c.cfg.Discard(child)
		return x, fmt.Errorf("forkcapture: keep the binary: %w", err)
	}
	stored, err := c.storeDump(ctx, x, binary, child)
	if err != nil {
		_ = os.Remove(c.binaryPath(x.ID))
		return x, err
	}
	return stored, nil
}

// storeDump は、store のうち、バイナリを残したあとの処理。
func (c *Captures) storeDump(ctx context.Context, x domain.Capture, binary string, child int) (domain.Capture, error) {
	tmp, err := os.MkdirTemp(c.cfg.Dir, dumpPrefix)
	if err != nil {
		_ = c.cfg.Discard(child)
		return x, fmt.Errorf("forkcapture: %w", err)
	}
	defer os.RemoveAll(tmp)
	raw := filepath.Join(tmp, "core")
	err = c.cfg.Dumper.Dump(ctx, child, raw)
	if derr := c.cfg.Discard(child); err == nil && derr != nil {
		err = fmt.Errorf("forkcapture: discard the copy %d: %w", child, derr)
	}
	if err != nil {
		return x, err
	}
	core := filepath.Join(c.cfg.Dir, string(x.ID)+coreSuffix)
	if err := compressFile(raw, core); err != nil {
		_ = os.Remove(core)
		return x, err
	}
	info, err := os.Stat(core)
	if err != nil {
		return x, fmt.Errorf("forkcapture: %w", err)
	}
	x.DiskUsage = usedBytes(info)
	m := meta{Capture: x, Binary: binary}
	if err := writeMeta(filepath.Join(c.cfg.Dir, string(x.ID)+metaSuffix), m); err != nil {
		_ = os.Remove(core)
		return x, err
	}
	return c.withBinary(m)
}

// compressFile は src を zstd で縮めて dst（0600）に書く。
func compressFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	defer func() {
		if cerr := out.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("forkcapture: %w", cerr)
		}
	}()
	w, err := zstd.NewWriter(out, zstd.WithEncoderLevel(zstdLevel), zstd.WithEncoderConcurrency(1))
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	if _, err := io.Copy(w, in); err != nil {
		_ = w.Close()
		return fmt.Errorf("forkcapture: compress: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("forkcapture: compress: %w", err)
	}
	return nil
}

// decompressFile は src の zstd を伸ばして dst（0600）に書く。
func decompressFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	defer func() {
		if cerr := out.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("forkcapture: %w", cerr)
		}
	}()
	r, err := zstd.NewReader(in, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	defer r.Close()
	if _, err := io.Copy(out, r); err != nil {
		return fmt.Errorf("forkcapture: decompress: %w", err)
	}
	return nil
}

// writeMeta は目録を一時ファイルに書いてから名前を変える（読み手が書きかけを見ないように）。
func writeMeta(path string, m meta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	tmp := path + tmpSuffix
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("forkcapture: %w", err)
	}
	return nil
}

func readMeta(path string) (meta, error) {
	var m meta
	b, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("forkcapture: %s: %w", filepath.Base(path), err)
	}
	return m, nil
}

// paths はスナップショット id の目録とコアダンプのパス。ファイルの名前にできない ID は domain.ErrNotFound（そういうスナップショットはない）。
func (c *Captures) paths(id domain.CaptureID) (metaPath, corePath string, err error) {
	s := string(id)
	if s == "" || strings.HasPrefix(s, ".") || strings.ContainsAny(s, `/\`) || strings.ContainsRune(s, 0) {
		return "", "", fmt.Errorf("forkcapture: capture %q: %w", id, domain.ErrNotFound)
	}
	return filepath.Join(c.cfg.Dir, s+metaSuffix), filepath.Join(c.cfg.Dir, s+coreSuffix), nil
}

// lookup はスナップショット id の目録を読む。目録がなければ domain.ErrNotFound。
func (c *Captures) lookup(id domain.CaptureID) (meta, string, error) {
	mp, cp, err := c.paths(id)
	if err != nil {
		return meta{}, "", err
	}
	m, err := readMeta(mp)
	if errors.Is(err, fs.ErrNotExist) {
		return meta{}, "", fmt.Errorf("forkcapture: capture %q: %w", id, domain.ErrNotFound)
	}
	return m, cp, err
}

// List は port.CaptureStore を満たす。
func (c *Captures) List(context.Context) ([]domain.Capture, error) {
	metas, err := c.readMetas()
	if err != nil {
		return nil, err
	}
	var out []domain.Capture
	for _, m := range metas {
		x, err := c.withBinary(m)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b domain.Capture) int { return a.At.Compare(b.At) })
	return out, nil
}

// Open は port.CaptureStore を満たす。コアダンプを一時ファイルに伸ばして開き、ビューを閉じると一時ファイルを消す。
func (c *Captures) Open(ctx context.Context, id domain.CaptureID) (port.SnapshotView, error) {
	m, core, err := c.lookup(id)
	if err != nil {
		return nil, err
	}
	binary, err := c.openableBinary(m)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(c.cfg.Dir, openPrefix)
	if err != nil {
		return nil, fmt.Errorf("forkcapture: %w", err)
	}
	raw := filepath.Join(tmp, "core")
	if err := decompressFile(core, raw); err != nil {
		_ = os.RemoveAll(tmp)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("forkcapture: capture %q has no core: %w", id, domain.ErrNotFound)
		}
		return nil, err
	}
	v, err := c.cfg.Opener.OpenDump(ctx, raw, binary)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	return &openView{SnapshotView: v, tmp: tmp}, nil
}

// openView は、閉じたときに伸ばしたコアダンプを消すビュー。
type openView struct {
	port.SnapshotView
	tmp  string
	once sync.Once
	err  error
}

func (v *openView) Close(ctx context.Context) error {
	v.once.Do(func() {
		v.err = v.SnapshotView.Close(ctx)
		if err := os.RemoveAll(v.tmp); v.err == nil && err != nil {
			v.err = fmt.Errorf("forkcapture: %w", err)
		}
	})
	return v.err
}

// Delete は port.CaptureStore を満たす。目録を先に消す（消し終える前に見られても、一覧には出ない）。同じビルドの最後の
// スナップショットを消すと、残していたバイナリの分の空きも戻る。
func (c *Captures) Delete(_ context.Context, id domain.CaptureID) error {
	mp, cp, err := c.paths(id)
	if err != nil {
		return err
	}
	if err := os.Remove(mp); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("forkcapture: capture %q: %w", id, domain.ErrNotFound)
	} else if err != nil {
		return fmt.Errorf("forkcapture: %w", err)
	}
	var errs []error
	for _, path := range []string{cp, c.binaryPath(id)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("forkcapture: %w", err))
		}
	}
	return errors.Join(errs...)
}
