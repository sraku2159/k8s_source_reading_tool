package process

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// dataVersionsFile は、データに書いたバージョンの記録のファイルの名前。<Dir>/<コンポーネント>/ の下の、データの
// ディレクトリの隣に置く。データのディレクトリの中は、コンポーネント（etcd など）が自分のものとして使うので置かない。
const dataVersionsFile = "data-versions.json"

// dataVersions は、記録のファイルの形。データがあるかは書かず、ディレクトリを見て決める。
// このパッケージの中だけで読み書きするファイルで、ほかの言語の実装と共有する約束ではない。
type dataVersions struct {
	Incomplete bool         `json:"incomplete,omitempty"`
	Writers    []dataWriter `json:"writers"`
}

type dataWriter struct {
	Source string    `json:"source"`
	Ref    string    `json:"ref,omitempty"`
	Commit string    `json:"commit"`
	Time   time.Time `json:"time"`
}

func encodeDataVersions(h domain.DataHistory) ([]byte, error) {
	f := dataVersions{Incomplete: h.Incomplete, Writers: make([]dataWriter, 0, len(h.Writers))}
	for _, w := range h.Writers {
		f.Writers = append(f.Writers, dataWriter{Source: string(w.Source), Ref: w.Ref, Commit: w.Commit, Time: w.Time.UTC()})
	}
	return json.MarshalIndent(f, "", "  ")
}

// decodeDataVersions は、データがあるときの、記録のファイルの中身 data を読む。
func decodeDataVersions(data []byte) (domain.DataHistory, error) {
	var f dataVersions
	if err := json.Unmarshal(data, &f); err != nil {
		return domain.DataHistory{}, err
	}
	h := domain.DataHistory{Present: true, Incomplete: f.Incomplete || len(f.Writers) == 0}
	for _, w := range f.Writers {
		h.Writers = append(h.Writers, domain.DataWriter{Source: domain.SourceName(w.Source), Ref: w.Ref, Commit: w.Commit, Time: w.Time})
	}
	return h, nil
}

// keepsData は、def の起動の引数がデータのディレクトリ（{{data}}）を使うかを返す。使わなければ、データを持たない。
func keepsData(def domain.ComponentDefinition) bool {
	return slices.ContainsFunc(def.Args, func(arg string) bool {
		return slices.ContainsFunc(placeholder.FindAllString(arg, -1), func(m string) bool {
			return strings.TrimSpace(m[2:len(m)-2]) == "data"
		})
	})
}

// dataComponent は、name のコンポーネントと、いまの定義でデータを置くか（keepsData）を返す。
func (r *Runtime) dataComponent(ctx context.Context, name domain.ComponentName) (*component, bool, error) {
	c, err := r.component(name)
	if err != nil {
		return nil, false, err
	}
	def, err := r.cfg.Catalog.Get(ctx, name)
	if err != nil {
		return nil, false, fmt.Errorf("process runtime: definition of %q: %w", name, err)
	}
	return c, keepsData(def), nil
}

// RecordDataWriter は port.DataVersions を満たす。
func (r *Runtime) RecordDataWriter(ctx context.Context, name domain.ComponentName, w domain.DataWriter) error {
	c, keeps, err := r.dataComponent(ctx, name)
	if err != nil || !keeps {
		return err
	}
	c.dataMu.Lock()
	defer c.dataMu.Unlock()
	h, err := r.loadDataHistory(c)
	if err != nil {
		return fmt.Errorf("process runtime: read the data versions of %q: %w", name, err)
	}
	data, err := encodeDataVersions(h.WithWriter(w))
	if err != nil {
		return fmt.Errorf("process runtime: record the data version of %q: %w", name, err)
	}
	if err := os.MkdirAll(r.componentDir(name), 0o755); err != nil {
		return fmt.Errorf("process runtime: record the data version of %q: %w", name, err)
	}
	if err := atomicfile.Write(r.dataVersionsPath(name), data); err != nil {
		return fmt.Errorf("process runtime: record the data version of %q: %w", name, err)
	}
	return nil
}

// DataHistory は port.DataVersions を満たす。
func (r *Runtime) DataHistory(ctx context.Context, name domain.ComponentName) (domain.DataHistory, error) {
	c, keeps, err := r.dataComponent(ctx, name)
	if err != nil || !keeps {
		return domain.DataHistory{}, err
	}
	c.dataMu.Lock()
	defer c.dataMu.Unlock()
	h, err := r.loadDataHistory(c)
	if err != nil {
		return domain.DataHistory{}, fmt.Errorf("process runtime: read the data versions of %q: %w", name, err)
	}
	return h, nil
}

func (r *Runtime) dataVersionsPath(name domain.ComponentName) string {
	return filepath.Join(r.componentDir(name), dataVersionsFile)
}

// loadDataHistory は、c のデータと記録を読む。記録のファイルがないか、形がおかしければ、書いたバージョンは分からない
// とする（形がおかしいことはログに残す）。c.dataMu を持って呼ぶ。
func (r *Runtime) loadDataHistory(c *component) (domain.DataHistory, error) {
	present, err := hasEntries(r.dataDir(c.def.Name))
	if err != nil || !present {
		return domain.DataHistory{}, err
	}
	unknown := domain.DataHistory{Present: true, Incomplete: true}
	data, err := os.ReadFile(r.dataVersionsPath(c.def.Name))
	if errors.Is(err, os.ErrNotExist) {
		return unknown, nil
	}
	if err != nil {
		return domain.DataHistory{}, err
	}
	h, err := decodeDataVersions(data)
	if err != nil {
		r.mu.Lock()
		r.log(c, domain.LogRun, "ignore the record of the data versions: "+err.Error())
		r.mu.Unlock()
		return unknown, nil
	}
	return h, nil
}

// hasEntries は、ディレクトリ dir に何かあるかを返す。dir がなければ false。
func hasEntries(dir string) (bool, error) {
	d, err := os.Open(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer d.Close()
	names, err := d.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	return len(names) > 0, err
}
