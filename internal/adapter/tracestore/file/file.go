// Package file は port.TraceStore を、トレースごとのディレクトリと JSON Lines のファイルで満たす実装
// （docs/decisions/0001-tech-stack.md の「決めたこと」の9）。人が読めるように、1行に JSON のオブジェクトを1つ書く。
//
// 保存先のディレクトリの形は次のとおり。
//
//	<root>/
//	  <トレースの ID>/
//	    meta.json     形式の名前と版、ID、作った時刻、TraceHeader。Create のときに1回だけ書く
//	    steps.jsonl   1行に1つの domain.Step。AppendStep のたびに末尾に足す
//	    values.jsonl  1行に1つの {"step": StepID, "values": domain.StepValues}。steps.jsonl より先に足す
//	    result.json   domain.TraceResult。Finish のときに1回だけ書く。このファイルがあれば完了している
//
// 壊れたトレースを残さないために、次のように書く。
//   - ディレクトリは、隠しの一時ディレクトリに meta.json と空の .jsonl を書いてから、ID の名前に rename する。
//     一覧には、作っている途中のトレースが出ない。
//   - meta.json と result.json は、一時ファイルに書いて fsync してから rename する。
//   - .jsonl への追記は1回の write で1行を書く。途中で落ちて改行で終わらない末尾が残ったら、読むときは無視し、
//     次に追記するときに切り詰める。追記は性能のために fsync しない（落ちたときは最後の数行を失いうる）。
//   - 書き込み（AppendStep、Finish）は、トレースごとに meta.json の flock で排他にする。別の Store や別の
//     プロセスが同じ保存先に書いても、完了したトレースにステップが足されることはない。
//   - 読み出しはロックを取らない。Get は result.json を steps.jsonl より先に読み、完了したトレースでは
//     すべてのステップがそろった状態を返す。
//
// 形式を変えるときは formatVersion を上げる。知らない版のトレースは、読まずにエラーを返す。
// 読める古い版は readableVersions に並べる。版 2 は版 3 から domain.Value.Unreadable を除いた形なので、そのまま
// 読む（すべての値を読めた値として読む）。書くのはいつも formatVersion。
// 中身の JSON は domain の型を encoding/json でそのまま書くので、domain のフィールドの名前を変えると
// 形式も変わる（testdata/golden の比較のテストで気づけるようにしてある）。
package file

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	formatName    = "kaidoku-dev/trace"
	formatVersion = 3

	metaFile   = "meta.json"
	stepsFile  = "steps.jsonl"
	valuesFile = "values.jsonl"
	resultFile = "result.json"

	// maxIDLen は、受け付ける ID の長さの上限。ディレクトリの名前に使うので、ファイルシステムの上限より短くする。
	maxIDLen = 128
)

// meta は meta.json の中身。
type meta struct {
	Format    string             `json:"format"`
	Version   int                `json:"version"`
	ID        domain.TraceID     `json:"id"`
	CreatedAt time.Time          `json:"createdAt"`
	Header    domain.TraceHeader `json:"header"`
}

// valuesLine は values.jsonl の1行。
type valuesLine struct {
	Step   domain.StepID     `json:"step"`
	Values domain.StepValues `json:"values"`
}

// Store は port.TraceStore のファイルによる実装。同じ root を指す Store どうしは、同じトレースを読み書きする。
type Store struct {
	root string
	now  func() time.Time
}

var _ port.TraceStore = (*Store)(nil)

// New は、root（絶対パス）の下にトレースを保存する Store を返す。root がなければ作る。
func New(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("file trace store: root %q is not an absolute path: %w", root, domain.ErrInvalidPath)
	}
	root = filepath.Clean(root)
	// トレースの値には、コンポーネントのメモリにあった認証情報が入りうるので、本人だけが読めるようにする。
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("file trace store: create root: %w", err)
	}
	return &Store{root: root, now: time.Now}, nil
}

// checkID は、ID をパスに使ってよいかを確かめる。英数字と . _ - だけからなり、. で始まらないものに限る。
// 受け付けない ID のトレースは存在しえないので、domain.ErrNotFound と domain.ErrInvalidArgument の両方で返す。
func checkID(id domain.TraceID) error {
	s := string(id)
	ok := s != "" && len(s) <= maxIDLen && s[0] != '.'
	for i := 0; ok && i < len(s); i++ {
		c := s[i]
		ok = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
	}
	if !ok {
		return fmt.Errorf("file trace store: trace id %q: %w (%w)", id, domain.ErrNotFound, domain.ErrInvalidArgument)
	}
	return nil
}

func (s *Store) dir(id domain.TraceID) string { return filepath.Join(s.root, string(id)) }

func newID(startedAt time.Time) (domain.TraceID, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return domain.TraceID(startedAt.UTC().Format("20060102T150405.000Z") + "-" + hex.EncodeToString(b[:])), nil
}

// Create は port.TraceStore を満たす。ID は送信した時刻と乱数からなり、ディレクトリの名前で時刻の順に並ぶ。
func (s *Store) Create(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(s.root, ".creating-")
	if err != nil {
		return "", fmt.Errorf("file trace store: create: %w", err)
	}
	renamed := false
	defer func() {
		if !renamed {
			os.RemoveAll(tmp)
		}
	}()
	for _, name := range []string{stepsFile, valuesFile} {
		if err := os.WriteFile(filepath.Join(tmp, name), nil, 0o600); err != nil {
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
	}
	createdAt := s.now()
	for range 5 {
		id, err := newID(header.StartedAt)
		if err != nil {
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
		m := meta{Format: formatName, Version: formatVersion, ID: id, CreatedAt: createdAt, Header: header}
		if err := writeJSONAtomic(tmp, metaFile, m); err != nil {
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
		// 空でないディレクトリへの rename は失敗するので、ID が重なっても既存のトレースを上書きしない。
		if err := os.Rename(tmp, s.dir(id)); err != nil {
			if _, statErr := os.Stat(s.dir(id)); statErr == nil {
				continue
			}
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
		renamed = true
		if err := syncDir(s.root); err != nil {
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
		return id, nil
	}
	return "", fmt.Errorf("file trace store: create: could not choose a unique trace id")
}

// readMeta は meta.json を読み、形式と版を確かめる。トレースがなければ domain.ErrNotFound を返す。
func (s *Store) readMeta(id domain.TraceID) (meta, error) {
	if err := checkID(id); err != nil {
		return meta{}, err
	}
	var m meta
	found, err := readJSON(filepath.Join(s.dir(id), metaFile), &m)
	if err != nil {
		return meta{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	if !found {
		return meta{}, fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	if m.Format != formatName || !slices.Contains(readableVersions, m.Version) {
		return meta{}, fmt.Errorf("file trace store: trace %q: unsupported format %q version %d (want %q version %v)", id, m.Format, m.Version, formatName, readableVersions)
	}
	if m.ID != id {
		return meta{}, fmt.Errorf("file trace store: trace %q: meta.json names trace %q", id, m.ID)
	}
	return m, nil
}

// readableVersions は、読める形式の版。版を上げるときは、古い版を読めるならここに残し、読めないなら除く。
var readableVersions = []int{2, formatVersion}

func (s *Store) finished(id domain.TraceID) (bool, error) {
	_, err := os.Stat(filepath.Join(s.dir(id), resultFile))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
}

// lockForWrite は、トレースが存在して完了していないことを確かめてから、書き込みのロックを取る。
func (s *Store) lockForWrite(ctx context.Context, id domain.TraceID) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := s.readMeta(id); err != nil {
		return nil, err
	}
	unlock, err = lockFile(filepath.Join(s.dir(id), metaFile))
	if err != nil {
		return nil, fmt.Errorf("file trace store: trace %q: lock: %w", id, err)
	}
	done, err := s.finished(id)
	if err == nil && done {
		err = fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrTraceFinished)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// AppendStep は port.TraceStore を満たす。値を先に足し、ステップの行を足したところで、ステップが足されたことにする。
func (s *Store) AppendStep(ctx context.Context, id domain.TraceID, step domain.Step, values domain.StepValues) error {
	stepLine, err := json.Marshal(step)
	if err != nil {
		return fmt.Errorf("file trace store: trace %q: encode step: %w", id, err)
	}
	valLine, err := json.Marshal(valuesLine{Step: step.ID, Values: values})
	if err != nil {
		return fmt.Errorf("file trace store: trace %q: encode values: %w", id, err)
	}
	unlock, err := s.lockForWrite(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := appendLine(filepath.Join(s.dir(id), valuesFile), valLine); err != nil {
		return fmt.Errorf("file trace store: trace %q: append values: %w", id, err)
	}
	if err := appendLine(filepath.Join(s.dir(id), stepsFile), stepLine); err != nil {
		return fmt.Errorf("file trace store: trace %q: append step: %w", id, err)
	}
	return nil
}

// AppendSnapshot は port.TraceStore を満たす。版 3 の形式には印を書く場所がないので、版 4 にするまで
// （#156）は、トレースがあり完了していなければ domain.ErrNotReady を返す。
func (s *Store) AppendSnapshot(ctx context.Context, id domain.TraceID, _ domain.SnapshotMark) error {
	unlock, err := s.lockForWrite(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	return fmt.Errorf("file trace store: trace %q: snapshot marks need format version 4: %w", id, domain.ErrNotReady)
}

// Finish は port.TraceStore を満たす。
func (s *Store) Finish(ctx context.Context, id domain.TraceID, result domain.TraceResult) error {
	unlock, err := s.lockForWrite(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := writeJSONAtomic(s.dir(id), resultFile, result); err != nil {
		return fmt.Errorf("file trace store: trace %q: finish: %w", id, err)
	}
	return nil
}

// Get は port.TraceStore を満たす。
func (s *Store) Get(ctx context.Context, id domain.TraceID) (domain.Trace, error) {
	if err := ctx.Err(); err != nil {
		return domain.Trace{}, err
	}
	t, lines, _, err := s.load(id)
	if err != nil {
		return domain.Trace{}, err
	}
	for i, line := range lines {
		var st domain.Step
		if err := json.Unmarshal(line, &st); err != nil {
			return domain.Trace{}, fmt.Errorf("file trace store: trace %q: %s line %d: %w", id, stepsFile, i+1, err)
		}
		t.Steps = append(t.Steps, st)
	}
	return t, nil
}

// load は、ステップを除いたトレースと、steps.jsonl の行と、作った時刻を返す。
// 完了したトレースにはステップが足されないので、result.json を先に読めば、ステップはすべてそろっている。
func (s *Store) load(id domain.TraceID) (domain.Trace, [][]byte, time.Time, error) {
	m, err := s.readMeta(id)
	if err != nil {
		return domain.Trace{}, nil, time.Time{}, err
	}
	t := domain.Trace{ID: id, Header: m.Header}
	var result domain.TraceResult
	found, err := readJSON(filepath.Join(s.dir(id), resultFile), &result)
	if err != nil {
		return domain.Trace{}, nil, time.Time{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	if found {
		t.Result = &result
	}
	lines, err := readLines(filepath.Join(s.dir(id), stepsFile))
	if err != nil {
		return domain.Trace{}, nil, time.Time{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	return t, lines, m.CreatedAt, nil
}

// List は port.TraceStore を満たす。StartedAt が同じなら、あとに作ったものを先にする。
func (s *Store) List(ctx context.Context, filter domain.TraceFilter) ([]domain.TraceSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, fmt.Errorf("file trace store: list: %w", err)
	}
	type item struct {
		summary   domain.TraceSummary
		createdAt time.Time
	}
	var items []item
	for _, e := range entries {
		id := domain.TraceID(e.Name())
		// 作っている途中の隠しディレクトリや、名前が ID の形でないものは数えない。
		if !e.IsDir() || checkID(id) != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		t, lines, createdAt, err := s.load(id)
		if errors.Is(err, domain.ErrNotFound) {
			continue // meta.json のないディレクトリはトレースではない。
		}
		if err != nil {
			return nil, err
		}
		// ステップは解釈せずに行を数える。
		sum := t.Summarize()
		sum.StepCount = len(lines)
		if filter.Matches(sum) {
			items = append(items, item{sum, createdAt})
		}
	}
	slices.SortFunc(items, func(x, y item) int {
		if c := y.summary.StartedAt.Compare(x.summary.StartedAt); c != 0 {
			return c
		}
		if c := y.createdAt.Compare(x.createdAt); c != 0 {
			return c
		}
		return strings.Compare(string(y.summary.ID), string(x.summary.ID))
	})
	out := make([]domain.TraceSummary, len(items))
	for i, it := range items {
		out[i] = it.summary
	}
	return out, nil
}

// LoadValues は port.TraceStore を満たす。同じステップの ID の行が複数あれば、最後の行を返す。
func (s *Store) LoadValues(ctx context.Context, id domain.TraceID, step domain.StepID) (domain.StepValues, error) {
	if err := ctx.Err(); err != nil {
		return domain.StepValues{}, err
	}
	if _, err := s.readMeta(id); err != nil {
		return domain.StepValues{}, err
	}
	lines, err := readLines(filepath.Join(s.dir(id), valuesFile))
	if err != nil {
		return domain.StepValues{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	for i := len(lines) - 1; i >= 0; i-- {
		var head struct {
			Step domain.StepID `json:"step"`
		}
		if err := json.Unmarshal(lines[i], &head); err != nil {
			return domain.StepValues{}, fmt.Errorf("file trace store: trace %q: %s line %d: %w", id, valuesFile, i+1, err)
		}
		if head.Step != step {
			continue
		}
		var v valuesLine
		if err := json.Unmarshal(lines[i], &v); err != nil {
			return domain.StepValues{}, fmt.Errorf("file trace store: trace %q: %s line %d: %w", id, valuesFile, i+1, err)
		}
		return v.Values, nil
	}
	return domain.StepValues{}, fmt.Errorf("file trace store: step %q of trace %q: %w", step, id, domain.ErrNotFound)
}

// readLines は、改行で終わる行を返す。改行で終わらない末尾（追記の途中か、落ちて残った書きかけ）は含めない。
func readLines(path string) ([][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil, nil
	}
	return bytes.Split(data[:end], []byte{'\n'}), nil
}

// readJSON は path の JSON を v に読む。ファイルがなければ false を返す。
func readJSON(path string, v any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return true, nil
}
