package forkcapture

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// binaryPath は、スナップショット id と一緒に残すバイナリのパス。
func (c *Captures) binaryPath(id domain.CaptureID) string {
	return filepath.Join(c.cfg.Dir, string(id)+binSuffix)
}

// withBinary は、目録 m のスナップショットに、いま残っているバイナリのことを入れて返す。残っているかは、ビルドし直すと
// 変わることがあるので、目録には書かず、そのたびに見る。
func (c *Captures) withBinary(m meta) (domain.Capture, error) {
	x := m.Capture
	x.Binary, x.BinaryDiskUsage, x.Missing = "", 0, false
	info, err := os.Stat(c.binaryPath(x.ID))
	if err == nil {
		x.Binary, x.BinaryDiskUsage = agent.FileID(info), usedBytes(info)
		return x, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return x, fmt.Errorf("forkcapture: %w", err)
	}
	_, err = c.openableBinary(m)
	x.Missing = errors.Is(err, domain.ErrNotFound)
	return x, nil
}

// openableBinary は、目録 m のスナップショットを開くのに使うバイナリのパスを返す。一緒に残したものがなければ（残すように
// する前に取ったもの）、取ったときのビルドのものを使う。どちらもなければ domain.ErrNotFound を返す。
func (c *Captures) openableBinary(m meta) (string, error) {
	for _, path := range []string{c.binaryPath(m.Capture.ID), m.Binary} {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("forkcapture: capture %q cannot be opened because the binary it was taken from (%s) was removed when the component was built again: %w",
		m.Capture.ID, m.Binary, domain.ErrNotFound)
}

// keepMissingBinaries は、バイナリを一緒に残すようにする前に取ったスナップショットのうち、取ったときのビルドがまだある
// ものに、バイナリを残す。次にビルドし直すと、そのビルドは消えるため。目録を読めないものは、取ったときのビルドが分からないので、
// 残せなかったエラーに入れて、ほかを続ける。
func (c *Captures) keepMissingBinaries() error {
	ids, err := c.storedIDs()
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		m, err := readMeta(c.metaPath(id), id)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if path, err := c.openableBinary(m); err != nil || path != m.Binary {
			continue // もう開けないか、残してある。
		}
		if err := agent.KeepBinary(m.Binary, c.binaryPath(id)); err != nil {
			errs = append(errs, fmt.Errorf("forkcapture: keep the binary of %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// storedIDs は、ディレクトリに目録のファイルがあるスナップショットの ID を返す。並びは決めない。
func (c *Captures) storedIDs() ([]domain.CaptureID, error) {
	entries, err := os.ReadDir(c.cfg.Dir)
	if err != nil {
		return nil, fmt.Errorf("forkcapture: %w", err)
	}
	var out []domain.CaptureID
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), metaSuffix)
		if ok && !e.IsDir() && !strings.HasPrefix(id, ".") {
			out = append(out, domain.CaptureID(id))
		}
	}
	return out, nil
}

// usedBytes は、info のファイルがディスクで使っている大きさ。分からなければ、見かけの大きさで代える。
func usedBytes(info fs.FileInfo) int64 {
	if n := agent.DiskUsage(info); n > 0 {
		return n
	}
	return info.Size()
}
