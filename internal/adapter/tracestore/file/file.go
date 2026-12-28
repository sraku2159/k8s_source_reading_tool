// Package file は port.TraceStore を、トレースごとのディレクトリと JSON Lines のファイルで満たす実装
// （docs/decisions/0001-tech-stack.md の「決めたこと」の9）。人が読めるように、1行に JSON のオブジェクトを1つ書く。
//
// 保存先のディレクトリの形は次のとおり。
//
//	<root>/
//	  <トレースの ID>/
//	    meta.json        形式の名前とバージョン、ID、作った時刻、TraceHeader。Create のときに1回だけ書く
//	    steps.jsonl      1行に1つの domain.Step。AppendStep のたびに末尾に足す
//	    values.jsonl     1行に1つのステップの値。steps.jsonl より先に足す
//	    snapshots.jsonl  1行に1つの domain.SnapshotMark。AppendSnapshot のたびに末尾に足す（バージョン 4 から）
//	    restarts.jsonl   1行に1つの domain.RestartMark。AppendRestart のたびに末尾に足す（バージョン 4 のうちにあとから足した。
//	                     ないトレースは、起動し直したマークがないものとして読む）
//	    accesses.jsonl   1行に1つの domain.TraceAccess。AppendAccess のたびに末尾に足す（バージョン 4 のうちにあとから足した。
//	                     ないトレースは、アクセスがないものとして読む）
//	    losses.jsonl     1行に1つの domain.TraceLoss。AppendLoss のたびに末尾に足す（バージョン 5 から。バージョン 4 までは、捨てた数を
//	                     steps.jsonl に捨てた数のステップとして書いていたので、読むときに domain.Trace.Losses に移す）
//	    result.json      domain.TraceResult。Finish のときに1回だけ書く。このファイルがあれば完了している
//	    capture-deletions.jsonl
//	                     1行に1つの domain.CaptureDeletion。AppendCaptureDeletion のたびに末尾に足す（バージョン 5 のうちにあとから
//	                     足した。初めて足すときに作る。ないトレースは、消した記録がないものとして読む）。ほかのファイルと違い、
//	                     完了したトレースと、バージョン 4 のトレースにも足す（result.json のマークを書き換えずに、マークが指す
//	                     スナップショットを消したことを残すため。バージョン 4 にも関数の入口のスナップショットのマークがある）
//	  .deleting-<トレースの ID>-<乱数>/  Delete が消している途中のトレース。一覧に出ない（delete.go）
//
// 中身は api/trace/v1/trace.proto のメッセージを protobuf の JSON の形（protojson）で書く（バージョン 5、
// docs/decisions/0012-portable-formats.md の決めたこと5）。ほかの言語でも、この定義から読める。
//
// 壊れたトレースを残さないために、次のように書く。
//   - ディレクトリは、隠しの一時ディレクトリに meta.json と空の .jsonl を書いてから、ID の名前に rename する。
//     一覧には、作っている途中のトレースが出ない。
//   - meta.json と result.json は、一時ファイルに書いて fsync してから rename する。
//   - .jsonl への追記は1回の write で1行を書く。途中で落ちて改行で終わらない末尾が残ったら、読むときは無視し、
//     次に追記するときに切り詰める。追記は性能のために fsync しない（落ちたときは最後の数行を失いうる）。
//   - 書き込み（AppendStep、Finish）は、トレースごとに meta.json の flock で排他にする。別の Store や別の
//     プロセスが同じ保存先に書いても、完了したトレースにステップが足されることはない。
//   - 読めないトレースは、読み出しでは消さず、書き換えもしない。List は、読めるトレースを domain.UnreadableError と一緒に返し、Get は
//     そのトレースの domain.UnreadableError を返す。途中の行が壊れているときに、その行を飛ばして読むことはしない（処理の流れが
//     途中で抜けたことに気づけなくなるため）。
//   - 読み出しはロックを取らない。Get は result.json を steps.jsonl より先に読み、完了したトレースでは
//     すべてのステップがそろった状態を返す。
//
// 形式を変えるときは formatVersion を上げる。知らないバージョンのトレースは、読まずにエラーを返す。
// 読める古いバージョンは codecs に並べる（バージョン 2 と 3 は domain の構造体を encoding/json でそのまま書いた形で、
// いまの Go の構造体で読む）。書くのはいつも formatVersion。古いバージョンのトレースは読むだけにし、書き足そうとしたら
// domain.ErrTraceFinished を返す（記録は1つのプロセスの中で終わるので、古いバージョンの記録の途中のトレースは、
// 途中で止まったもの。読むときは、途中で終わったトレース（domain.TraceResult.Interrupted）として返す）。testdata/golden の比較のテストで、形式が黙って変わらないことを確かめる。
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

	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/traceproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	formatName    = "kaidoku-dev/trace"
	formatVersion = 7

	metaFile     = "meta.json"
	stepsFile    = "steps.jsonl"
	valuesFile   = "values.jsonl"
	marksFile    = "snapshots.jsonl"
	restartsFile = "restarts.jsonl"
	accessesFile = "accesses.jsonl"
	lossesFile   = "losses.jsonl"
	resultFile   = "result.json"

	captureDeletionsFile = "capture-deletions.jsonl"

	// maxIDLen は、受け付ける ID の長さの上限。ディレクトリの名前に使うので、ファイルシステムの上限より短くする。
	maxIDLen = 128
)

// meta は meta.json の中身。バージョン 2 と 3 では、この構造体を encoding/json でそのまま書いた。
type meta struct {
	Format    string             `json:"format"`
	Version   int                `json:"version"`
	ID        domain.TraceID     `json:"id"`
	CreatedAt time.Time          `json:"createdAt"`
	Header    domain.TraceHeader `json:"header"`
}

// valuesLine は、バージョン 2 と 3 の values.jsonl の1行。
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
	removeLeftovers(root)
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
	for _, name := range []string{stepsFile, valuesFile, marksFile, restartsFile, accessesFile, lossesFile} {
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
		data, err := encodeMeta(meta{Format: formatName, Version: formatVersion, ID: id, CreatedAt: createdAt, Header: header})
		if err != nil {
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
		if err := atomicfile.Write(filepath.Join(tmp, metaFile), data); err != nil {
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
		if err := atomicfile.SyncDir(s.root); err != nil {
			return "", fmt.Errorf("file trace store: create: %w", err)
		}
		return id, nil
	}
	return "", fmt.Errorf("file trace store: create: could not choose a unique trace id")
}

// readMeta は meta.json を読み、形式とバージョンを確かめて、そのバージョンの読み方と一緒に返す。トレースがなければ
// domain.ErrNotFound を返す。
func (s *Store) readMeta(id domain.TraceID) (meta, codec, error) {
	if err := checkID(id); err != nil {
		return meta{}, codec{}, err
	}
	data, err := os.ReadFile(filepath.Join(s.dir(id), metaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return meta{}, codec{}, fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return meta{}, codec{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	// 形式の名前とバージョンは、どのバージョンでも同じ名前の項目にあるので、バージョンを決める前に読める。
	head, err := decodeJSON[struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
	}](data)
	if err != nil {
		return meta{}, codec{}, fmt.Errorf("file trace store: trace %q: %s: %w", id, metaFile, err)
	}
	c, ok := codecs[head.Version]
	if head.Format != formatName || !ok {
		return meta{}, codec{}, fmt.Errorf("file trace store: trace %q: unsupported format %q version %d (want %q version %v)", id, head.Format, head.Version, formatName, readableVersions())
	}
	m, err := c.meta(data)
	if err != nil {
		return meta{}, codec{}, fmt.Errorf("file trace store: trace %q: %s: %w", id, metaFile, err)
	}
	if m.ID != id {
		return meta{}, codec{}, fmt.Errorf("file trace store: trace %q: meta.json names trace %q", id, m.ID)
	}
	return m, c, nil
}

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

// lockForWrite は、トレースが formatVersion で書かれ、完了していないことを確かめてから、書き込みのロックを取る。
func (s *Store) lockForWrite(ctx context.Context, id domain.TraceID) (unlock func(), err error) {
	return s.lock(ctx, id, func(m meta, _ codec, finished bool) error {
		if m.Version != formatVersion {
			return fmt.Errorf("file trace store: trace %q: written in format version %d, which is read-only: %w", id, m.Version, domain.ErrTraceFinished)
		}
		if finished {
			return fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrTraceFinished)
		}
		return nil
	})
}

// lock は、トレースが存在し、writable がエラーを返さないことを確かめてから、書き込みのロックを取る。writable には、
// トレースの meta.json とバージョンの読み方と、完了しているかを渡す。完了しているかはロックを取ってから確かめる。
func (s *Store) lock(ctx context.Context, id domain.TraceID, writable func(m meta, c codec, finished bool) error) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m, c, err := s.readMeta(id)
	if err != nil {
		return nil, err
	}
	unlock, err = lockFile(filepath.Join(s.dir(id), metaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("file trace store: trace %q: lock: %w", id, err)
	}
	// ロックを待つあいだに Delete がディレクトリを移していれば、開いた meta.json は移った先のもの。
	if _, err := os.Stat(filepath.Join(s.dir(id), metaFile)); err != nil {
		unlock()
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
		}
		return nil, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	done, err := s.finished(id)
	if err == nil {
		err = writable(m, c, done)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// AppendStep は port.TraceStore を満たす。値を先に足し、ステップの行を足したところで、ステップが足されたことにする。
func (s *Store) AppendStep(ctx context.Context, id domain.TraceID, step domain.Step, values domain.StepValues) error {
	stepLine, err := marshalLine(traceproto.StepToProto(step))
	if err != nil {
		return fmt.Errorf("file trace store: trace %q: encode step: %w", id, err)
	}
	valLine, err := marshalLine(valuesLineToProto(step.ID, values))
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

// AppendSnapshot は port.TraceStore を満たす。
func (s *Store) AppendSnapshot(ctx context.Context, id domain.TraceID, mark domain.SnapshotMark) error {
	return s.appendMessage(ctx, id, marksFile, "snapshot mark", traceproto.SnapshotMarkToProto(mark))
}

// AppendRestart は port.TraceStore を満たす。
func (s *Store) AppendRestart(ctx context.Context, id domain.TraceID, mark domain.RestartMark) error {
	return s.appendMessage(ctx, id, restartsFile, "restart mark", traceproto.RestartMarkToProto(mark))
}

// AppendAccess は port.TraceStore を満たす。
func (s *Store) AppendAccess(ctx context.Context, id domain.TraceID, access domain.TraceAccess) error {
	return s.appendMessage(ctx, id, accessesFile, "access", traceproto.AccessToProto(access))
}

// AppendLoss は port.TraceStore を満たす。
func (s *Store) AppendLoss(ctx context.Context, id domain.TraceID, loss domain.TraceLoss) error {
	return s.appendMessage(ctx, id, lossesFile, "lost events", traceproto.LossToProto(loss))
}

// AppendCaptureDeletion は port.TraceStore を満たす。完了したトレースにも、消した記録を読めるバージョン（4 と 5）のトレースにも
// 足す。capture-deletions.jsonl がなければ作る。
func (s *Store) AppendCaptureDeletion(ctx context.Context, id domain.TraceID, deletion domain.CaptureDeletion) error {
	line, err := marshalLine(traceproto.CaptureDeletionToProto(deletion))
	if err != nil {
		return fmt.Errorf("file trace store: trace %q: encode capture deletion: %w", id, err)
	}
	unlock, err := s.lock(ctx, id, func(m meta, c codec, _ bool) error {
		if c.captureDeletion == nil {
			return fmt.Errorf("file trace store: trace %q: format version %d has no capture marks: %w", id, m.Version, domain.ErrTraceFinished)
		}
		return nil
	})
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(s.dir(id), captureDeletionsFile)
	if err := createIfMissing(path); err != nil {
		return fmt.Errorf("file trace store: trace %q: create %s: %w", id, captureDeletionsFile, err)
	}
	if err := appendLine(path, line); err != nil {
		return fmt.Errorf("file trace store: trace %q: append capture deletion: %w", id, err)
	}
	return nil
}

// appendMessage は、.jsonl（name）に msg の1行を足す。書けるのは formatVersion のトレースだけで、そのファイルは
// Create のときにどれも空で作る。
func (s *Store) appendMessage(ctx context.Context, id domain.TraceID, name, what string, msg proto.Message) error {
	line, err := marshalLine(msg)
	if err != nil {
		return fmt.Errorf("file trace store: trace %q: encode %s: %w", id, what, err)
	}
	unlock, err := s.lockForWrite(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := appendLine(filepath.Join(s.dir(id), name), line); err != nil {
		return fmt.Errorf("file trace store: trace %q: append %s: %w", id, what, err)
	}
	return nil
}

// Finish は port.TraceStore を満たす。
func (s *Store) Finish(ctx context.Context, id domain.TraceID, result domain.TraceResult) error {
	data, err := marshalDocument(traceproto.ResultToProto(result))
	if err != nil {
		return fmt.Errorf("file trace store: trace %q: encode result: %w", id, err)
	}
	unlock, err := s.lockForWrite(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := atomicfile.Write(filepath.Join(s.dir(id), resultFile), data); err != nil {
		return fmt.Errorf("file trace store: trace %q: finish: %w", id, err)
	}
	return nil
}

// Get は port.TraceStore を満たす。
func (s *Store) Get(ctx context.Context, id domain.TraceID) (domain.Trace, error) {
	if err := ctx.Err(); err != nil {
		return domain.Trace{}, err
	}
	l, err := s.load(id)
	if err != nil {
		return domain.Trace{}, s.unreadable(id, err)
	}
	stored, err := decodeLines(l.steps, l.codec.step)
	if err != nil {
		return domain.Trace{}, s.unreadable(id, fmt.Errorf("file trace store: trace %q: %s %w", id, stepsFile, err))
	}
	return withStoredSteps(l.trace, stored), nil
}

// unreadable は、トレース id を読めなかった理由 err を、domain.UnreadableError にして返す。トレースがなければ err をそのまま返す。
func (s *Store) unreadable(id domain.TraceID, err error) error {
	if errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return domain.NewUnreadableError([]domain.Unreadable{{Kind: domain.UnreadableTrace, ID: string(id), Path: s.dir(id), Err: err}})
}

// decodeLines は、.jsonl の行を decode で読む。エラーには、何行目かを付ける。
func decodeLines[T any](lines [][]byte, decode func([]byte) (T, error)) ([]T, error) {
	var out []T
	for i, line := range lines {
		v, err := decode(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// loaded は、load が読んだトレース。
type loaded struct {
	// trace は、ステップを除いたトレース（見出し、マーク、結果）。
	trace domain.Trace
	// steps は、steps.jsonl の行。一覧では解釈せずに数えるだけなので、読むのは呼び出し側に任せる。
	steps     [][]byte
	createdAt time.Time
	codec     codec
}

// load は、ステップを除いたトレースと、steps.jsonl の行と、作った時刻を返す。読むあいだに Delete がディレクトリを移すと、ファイルが
// ないというエラーになるので、読めなかったときは meta.json を見直し、もうなければ domain.ErrNotFound を返す（壊れているのではない）。
func (s *Store) load(id domain.TraceID) (loaded, error) {
	l, err := s.read(id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) && s.deleted(id) {
		return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	return l, err
}

// deleted は、トレース id の meta.json がないかを返す。
func (s *Store) deleted(id domain.TraceID) bool {
	_, err := os.Stat(filepath.Join(s.dir(id), metaFile))
	return errors.Is(err, fs.ErrNotExist)
}

// read は load の中身。
// 完了したトレースにはステップもマークも足されないので、result.json を先に読めば、ステップとマークはすべてそろっている。
func (s *Store) read(id domain.TraceID) (loaded, error) {
	m, c, err := s.readMeta(id)
	if err != nil {
		return loaded{}, err
	}
	t := domain.Trace{ID: id, Header: m.Header}
	data, err := os.ReadFile(filepath.Join(s.dir(id), resultFile))
	switch {
	case err == nil:
		result, err := c.result(data)
		if err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %s: %w", id, resultFile, err)
		}
		t.Result = &result
	case !errors.Is(err, fs.ErrNotExist):
		return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	case m.Version != formatVersion:
		// 書き足せないので、続きは記録されない。関連付けは残っていない。
		t.Result = &domain.TraceResult{Interrupted: true}
	}
	if c.mark != nil {
		lines, err := readLines(filepath.Join(s.dir(id), marksFile))
		if err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
		}
		if t.Snapshots, err = decodeLines(lines, c.mark); err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %s %w", id, marksFile, err)
		}
	}
	if c.restart != nil {
		lines, err := readLines(filepath.Join(s.dir(id), restartsFile))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
		}
		if t.Restarts, err = decodeLines(lines, c.restart); err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %s %w", id, restartsFile, err)
		}
	}
	if c.access != nil {
		lines, err := readLines(filepath.Join(s.dir(id), accessesFile))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
		}
		if t.Accesses, err = decodeLines(lines, c.access); err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %s %w", id, accessesFile, err)
		}
	}
	if c.loss != nil {
		lines, err := readLines(filepath.Join(s.dir(id), lossesFile))
		if err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
		}
		if t.Losses, err = decodeLines(lines, c.loss); err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %s %w", id, lossesFile, err)
		}
	}
	if c.captureDeletion != nil {
		lines, err := readLines(filepath.Join(s.dir(id), captureDeletionsFile))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
		}
		if t.CaptureDeletions, err = decodeLines(lines, c.captureDeletion); err != nil {
			return loaded{}, fmt.Errorf("file trace store: trace %q: %s %w", id, captureDeletionsFile, err)
		}
	}
	lines, err := readLines(filepath.Join(s.dir(id), stepsFile))
	if err != nil {
		return loaded{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	return loaded{trace: t, steps: lines, createdAt: m.CreatedAt, codec: c}, nil
}

// checkSteps は、記録の途中のトレース id のステップの行が JSON として読めるかを確かめる。壊れた行があると、途中で止まった記録を
// 次の起動で完了できない（usecase.Recorder.FinishInterrupted）ので、一覧に「記録中」と出し続けないように、読めないものとして返す。
func checkSteps(id domain.TraceID, lines [][]byte) error {
	for i, line := range lines {
		if !json.Valid(line) {
			return fmt.Errorf("file trace store: trace %q: %s line %d is not JSON", id, stepsFile, i+1)
		}
	}
	return nil
}

// List は port.TraceStore を満たす。StartedAt が同じなら、あとに作ったものを先にする。完了したトレースのステップの行は確かめないので、
// steps.jsonl の行だけが壊れた完了したトレースは一覧に出て、Get が何行目を読めないかを返す。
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
	var unreadable []domain.Unreadable
	for _, e := range entries {
		id := domain.TraceID(e.Name())
		// 作っている途中の隠しディレクトリや、名前が ID の形でないものは数えない。
		if !e.IsDir() || checkID(id) != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l, err := s.load(id)
		if err == nil && l.trace.Result == nil {
			err = checkSteps(id, l.steps)
		}
		if errors.Is(err, domain.ErrNotFound) {
			continue // meta.json のないディレクトリはトレースではない。
		}
		if err != nil {
			unreadable = append(unreadable, domain.Unreadable{Kind: domain.UnreadableTrace, ID: string(id), Path: s.dir(id), Err: err})
			continue
		}
		// ステップは解釈せずに行を数える（バージョン 4 までの捨てた数のステップも数える）。
		sum := l.trace.Summarize()
		sum.StepCount = len(l.steps)
		if filter.Matches(sum) {
			items = append(items, item{sum, l.createdAt})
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
	return out, domain.NewUnreadableError(unreadable)
}

// LoadValues は port.TraceStore を満たす。同じステップの ID の行が複数あれば、最後の行を返す。どのステップのものか分からない壊れた行は
// 飛ばして探し、見つからなければ、その行を読めないというエラーを返す（1行が壊れても、ほかのステップの値は読めるように）。
func (s *Store) LoadValues(ctx context.Context, id domain.TraceID, step domain.StepID) (domain.StepValues, error) {
	if err := ctx.Err(); err != nil {
		return domain.StepValues{}, err
	}
	_, c, err := s.readMeta(id)
	if err != nil {
		return domain.StepValues{}, err
	}
	lines, err := readLines(filepath.Join(s.dir(id), valuesFile))
	if err != nil && s.deleted(id) {
		return domain.StepValues{}, fmt.Errorf("file trace store: trace %q: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.StepValues{}, fmt.Errorf("file trace store: trace %q: %w", id, err)
	}
	missing := fmt.Errorf("file trace store: step %q of trace %q: %w", step, id, domain.ErrNotFound)
	for i := len(lines) - 1; i >= 0; i-- {
		// ステップの ID は、どのバージョンでも "step" の項目にあるので、値を解釈する前に比べる。
		head, err := decodeJSON[struct {
			Step domain.StepID `json:"step"`
		}](lines[i])
		if err != nil {
			missing = fmt.Errorf("file trace store: values of step %q were not found; trace %q: %s line %d: %w", step, id, valuesFile, i+1, err)
			continue
		}
		if head.Step != step {
			continue
		}
		v, err := c.values(lines[i])
		if err != nil {
			return domain.StepValues{}, fmt.Errorf("file trace store: trace %q: %s line %d: %w", id, valuesFile, i+1, err)
		}
		return v, nil
	}
	return domain.StepValues{}, missing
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

// encodeMeta は、meta.json の中身を formatVersion の形で作る。
func encodeMeta(m meta) ([]byte, error) {
	p, err := metaToProto(m)
	if err != nil {
		return nil, err
	}
	return marshalDocument(p)
}
