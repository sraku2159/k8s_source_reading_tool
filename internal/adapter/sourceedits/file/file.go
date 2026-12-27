// Package file は port.SourceEdits を、参照先ごとのディレクトリとファイルで満たす実装
// （docs/decisions/0029-source-edit-versions.md の「保存先の adapter」）。
//
// 保存先のディレクトリの形は次のとおり。形式は api/sourceedit/v1/sourceedit.proto に書いてある。
//
//	<root>/
//	  <参照先>/
//	    .lock                  Save と Delete の排他に使う空のファイル（flock）
//	    versions/<バージョンの ID>.json バージョンの情報（中身を除く）。Save のときに1回だけ書く
//	    blobs/<sha256>          書き換えたファイルの中身。同じ中身は1つだけ置く
//
// 壊れたバージョンを残さないために、次のように書く。
//   - Save は、中身を blobs に書いてから versions の JSON を書く。どちらも一時ファイルに書いて fsync してから
//     rename する（atomicfile）。途中で落ちても、一覧に出るバージョンの中身はそろっている。
//   - Save と Delete は、参照先ごとに .lock の flock で排他にする。別の Store や別のプロセスが同じ保存先に
//     書いても、Delete がほかのバージョンの使う中身を消すことはない。
//   - 読み出し（Get、List、Export）はロックを取らない。Get は中身の SHA-256 と大きさを確かめ、合わなければエラーを返す。
//   - バージョンの情報の source がそれを置いたディレクトリの名前と違えば、そのバージョンは読まずにエラーを返す。
//   - 読めないバージョンは消さず、書き換えもしない。List は、読めるバージョンを domain.UnreadableError と一緒に返す。ただし、同じ中身を
//     もう一度 Save すると、壊れた情報と中身を書き直す（いまより新しい形式のものは書き直さず、エラーを返す）。
//   - Delete は、バージョンの情報を消せたら成功にする。どのバージョンも使わなくなった中身を消すのはそのあとで、消せなかった中身は
//     次の Delete で消す。
//
// 形式を変えるときは formatVersion を上げる。知らないバージョンのファイルは、読まずにエラーを返す。
package file

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	sourceeditv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/sourceedit/v1"
)

const (
	formatName    = "kaidoku-dev/source-edit"
	formatVersion = 1

	lockFileName = ".lock"
	versionsDir  = "versions"
	blobsDir     = "blobs"
	versionExt   = ".json"

	// maxSourceLen は、受け付ける参照先の名前の長さの上限。ディレクトリの名前に使うので、ファイルシステムの上限より短くする。
	maxSourceLen = 128
)

var authors = map[domain.EditAuthorKind]sourceeditv1.Author{
	domain.EditByHuman: sourceeditv1.Author_AUTHOR_HUMAN,
	domain.EditByAgent: sourceeditv1.Author_AUTHOR_AGENT,
}

// Store は port.SourceEdits のファイルによる実装。同じ root を指す Store どうしは、同じバージョンを読み書きする。
type Store struct {
	root string
	now  func() time.Time
}

var _ port.SourceEdits = (*Store)(nil)

// New は、root（絶対パス）の下にバージョンを保存する Store を返す。root がなければ作る。
func New(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("file source edits: root %q is not an absolute path: %w", root, domain.ErrInvalidPath)
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("file source edits: create root: %w", err)
	}
	return &Store{root: root, now: time.Now}, nil
}

// checkSource は、参照先の名前をディレクトリの名前に使ってよいかを確かめる。空、. で始まるもの（一時ファイルと .lock に
// 重ならないように）、/ と \ と NUL を含むもの、長すぎるものは受け付けない。
func checkSource(s domain.SourceName) error {
	n := string(s)
	if n == "" || len(n) > maxSourceLen || n[0] == '.' || strings.ContainsAny(n, "/\\\x00") {
		return fmt.Errorf("file source edits: source %q: %w", s, domain.ErrInvalidArgument)
	}
	return nil
}

// validID は、id が domain.NewEditVersionID の形（SHA-256 の16進数の小文字）かを返す。そうでない ID のバージョンは存在しえない。
func validID(id domain.EditVersionID) bool {
	return len(id) == sha256.Size*2 && !strings.ContainsFunc(string(id), func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
	})
}

func (s *Store) sourceDir(source domain.SourceName) string {
	return filepath.Join(s.root, string(source))
}

func versionPath(dir string, id domain.EditVersionID) string {
	return filepath.Join(dir, versionsDir, string(id)+versionExt)
}

func notFound(id domain.EditVersionID) error {
	return fmt.Errorf("file source edits: version %q: %w", id, domain.ErrNotFound)
}

// Save は port.SourceEdits.Save を満たす。
func (s *Store) Save(ctx context.Context, v domain.EditVersion) (domain.EditVersionID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := v.ValidateContent(); err != nil {
		return "", err
	}
	if err := checkSource(v.Source); err != nil {
		return "", err
	}
	dir := s.sourceDir(v.Source)
	for _, d := range []string{versionsDir, blobsDir} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return "", fmt.Errorf("file source edits: create %s: %w", d, err)
		}
	}
	unlock, err := lock(dir)
	if err != nil {
		return "", err
	}
	defer unlock()

	if v.Parent != "" {
		_, parent, err := s.readMeta(v.Parent)
		if err != nil {
			return "", err
		}
		if parent.GetSource() != string(v.Source) || parent.GetCommit() != v.Commit {
			return "", fmt.Errorf("file source edits: parent %s is a version of %s at %s, not %s at %s: %w",
				v.Parent, parent.GetSource(), parent.GetCommit(), v.Source, v.Commit, domain.ErrInvalidArgument)
		}
	}
	files := make([]*sourceeditv1.File, len(v.Files))
	for i, f := range v.Files {
		sum := sha256.Sum256(f.Content)
		hash := hex.EncodeToString(sum[:])
		if err := writeBlob(filepath.Join(dir, blobsDir, hash), f.Content); err != nil {
			return "", err
		}
		files[i] = &sourceeditv1.File{Path: f.Path, Sha256: hash, Size: int64(len(f.Content))}
	}
	id := domain.NewEditVersionID(v.Source, v.Commit, v.Files)
	if saved, err := savedAs(dir, id, files); err != nil {
		return "", err
	} else if saved {
		return id, nil
	}
	seq, err := nextSeq(dir)
	if err != nil {
		return "", err
	}
	m := &sourceeditv1.Version{
		Format: formatName, Version: formatVersion,
		Id: string(id), Source: string(v.Source), Commit: v.Commit, Parent: string(v.Parent),
		Files: files, Author: authors[v.Author], Note: v.Note,
		CreatedAt: timestamppb.New(s.now()), Seq: seq,
	}
	data, err := protojson.MarshalOptions{Multiline: true}.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("file source edits: encode version: %w", err)
	}
	if err := atomicfile.Write(versionPath(dir, id), data); err != nil {
		return "", fmt.Errorf("file source edits: write version: %w", err)
	}
	return id, nil
}

// savedAs は、バージョン id が、中身のファイル files を指して残っているかを返す。情報のファイルが壊れていれば、同じ中身から作り直せる
// ので、残っていないものとして false を返す（Save が書き直す）。いまより新しい形式のものと、読む権限がないなど、壊れているとは
// 言えないものは、書き直すと残した人やメモを失うので、エラーを返す。
func savedAs(dir string, id domain.EditVersionID, files []*sourceeditv1.File) (bool, error) {
	path := versionPath(dir, id)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("file source edits: %w", err)
	}
	m, err := decodeMeta(dir, path, data)
	if newer, ok := errors.AsType[newerFormatError](err); ok {
		return false, newer
	}
	return err == nil && slices.EqualFunc(m.GetFiles(), files, func(a, b *sourceeditv1.File) bool {
		return a.GetPath() == b.GetPath() && a.GetSha256() == b.GetSha256() && a.GetSize() == b.GetSize()
	}), nil
}

// nextSeq は、残っているバージョンのどれよりも大きい番号を返す。同じ時刻に残したバージョンを並べるのに使う。ロックを持って呼ぶ。
// 使うのは残っているバージョンどうしの並びだけなので、最後に使った番号は残さず、バージョンの情報から毎回求める
// （前は .seq に残していて、それが壊れると Save がずっと失敗した）。読めないバージョンは並びに出ないので数えない。
func nextSeq(dir string) (int64, error) {
	metas, _, err := domain.SplitUnreadable(readMetas(dir))
	if err != nil {
		return 0, err
	}
	var last int64
	for _, m := range metas {
		last = max(last, m.GetSeq())
	}
	return last + 1, nil
}

// writeBlob は、中身のファイルがないか、中身が名前のハッシュと合わなくなっていれば（壊れている）、書く。
func writeBlob(path string, content []byte) error {
	if stored, err := os.ReadFile(path); err == nil && bytes.Equal(stored, content) {
		return nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("file source edits: %w", err)
	}
	if err := atomicfile.Write(path, content); err != nil {
		return fmt.Errorf("file source edits: write content: %w", err)
	}
	return nil
}

// readMeta は、どの参照先にあるかを問わずバージョンの情報を読み、それを置いた参照先のディレクトリと一緒に返す。
func (s *Store) readMeta(id domain.EditVersionID) (string, *sourceeditv1.Version, error) {
	if !validID(id) {
		return "", nil, notFound(id)
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return "", nil, fmt.Errorf("file source edits: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() || checkSource(domain.SourceName(e.Name())) != nil {
			continue
		}
		dir := filepath.Join(s.root, e.Name())
		m, err := readMetaFile(dir, versionPath(dir, id))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return dir, m, err
	}
	return "", nil, notFound(id)
}

// readMetaFile は、参照先のディレクトリ dir にあるバージョンの情報のファイルを1つ読み、形式とバージョン、ID、参照先、作者を確かめる。
// ファイルがなければ fs.ErrNotExist を包んで返す。
func readMetaFile(dir, path string) (*sourceeditv1.Version, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeMeta(dir, path, data)
}

// newerFormatError は、バージョンの情報 path が、このツールの知らない新しい形式で書かれていること。
type newerFormatError struct {
	path    string
	version int32
}

func (e newerFormatError) Error() string {
	return fmt.Sprintf("file source edits: %s has format %q version %d, want %q version %d", e.path, formatName, e.version, formatName, formatVersion)
}

// decodeMeta は、dir にあるバージョンの情報のファイル path の中身 data を読み、readMetaFile のとおりに確かめる。
func decodeMeta(dir, path string, data []byte) (*sourceeditv1.Version, error) {
	m := new(sourceeditv1.Version)
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("file source edits: decode %s: %w", path, err)
	}
	if m.GetFormat() == formatName && m.GetVersion() > formatVersion {
		return nil, newerFormatError{path: path, version: m.GetVersion()}
	}
	if m.GetFormat() != formatName || m.GetVersion() != formatVersion {
		return nil, fmt.Errorf("file source edits: %s has format %q version %d, want %q version %d",
			path, m.GetFormat(), m.GetVersion(), formatName, formatVersion)
	}
	if want := strings.TrimSuffix(filepath.Base(path), versionExt); m.GetId() != want {
		return nil, fmt.Errorf("file source edits: %s has id %q", path, m.GetId())
	}
	// 大文字と小文字を区別しないファイルシステムでは、別の名前で同じディレクトリを開けるので、名前どおりに比べる。
	if m.GetSource() != filepath.Base(dir) {
		return nil, fmt.Errorf("file source edits: %s has source %q, want %q", path, m.GetSource(), filepath.Base(dir))
	}
	if authorOf(m) == "" {
		return nil, fmt.Errorf("file source edits: version %s has author %v", m.GetId(), m.GetAuthor())
	}
	return m, nil
}

// authorOf は、バージョンの作者の種類を返す。知らない値なら空。
func authorOf(m *sourceeditv1.Version) domain.EditAuthorKind {
	for k, a := range authors {
		if a == m.GetAuthor() {
			return k
		}
	}
	return ""
}

// readMetas は、参照先のディレクトリ dir にあるバージョンの情報をすべて読む。一時ファイルと、ID の形でない名前は読まない。
// 読めないものがあれば、読めたものを domain.UnreadableError と一緒に返す。
func readMetas(dir string) ([]*sourceeditv1.Version, error) {
	entries, err := os.ReadDir(filepath.Join(dir, versionsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("file source edits: %w", err)
	}
	var metas []*sourceeditv1.Version
	var unreadable []domain.Unreadable
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), versionExt)
		if !ok || !validID(domain.EditVersionID(id)) {
			continue
		}
		path := filepath.Join(dir, versionsDir, e.Name())
		m, err := readMetaFile(dir, path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // 読むあいだに Delete で消えた
		}
		if err != nil {
			unreadable = append(unreadable, domain.Unreadable{Kind: domain.UnreadableEdit, ID: id, Path: path, Err: err})
			continue
		}
		metas = append(metas, m)
	}
	return metas, domain.NewUnreadableError(unreadable)
}

// fromMeta は、バージョンの情報を中身のない domain.EditVersion にする。
func fromMeta(m *sourceeditv1.Version) domain.EditVersion {
	files := make([]domain.EditedFile, len(m.GetFiles()))
	for i, f := range m.GetFiles() {
		files[i] = domain.EditedFile{Path: f.GetPath()}
	}
	return domain.EditVersion{
		ID: domain.EditVersionID(m.GetId()), Source: domain.SourceName(m.GetSource()), Commit: m.GetCommit(),
		Parent: domain.EditVersionID(m.GetParent()), Files: files, Author: authorOf(m), Note: m.GetNote(),
		CreatedAt: m.GetCreatedAt().AsTime(),
	}
}

// Get は port.SourceEdits.Get を満たす。
func (s *Store) Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error) {
	if err := ctx.Err(); err != nil {
		return domain.EditVersion{}, err
	}
	dir, m, err := s.readMeta(id)
	if err != nil {
		return domain.EditVersion{}, err
	}
	v := fromMeta(m)
	for i, f := range m.GetFiles() {
		content, err := readBlob(dir, f)
		if errors.Is(err, fs.ErrNotExist) {
			if _, statErr := os.Stat(versionPath(dir, id)); errors.Is(statErr, fs.ErrNotExist) {
				return domain.EditVersion{}, notFound(id) // 読むあいだに Delete で消えた
			}
		}
		if err != nil {
			return domain.EditVersion{}, err
		}
		v.Files[i].Content = content
	}
	if err := v.Validate(); err != nil {
		return domain.EditVersion{}, fmt.Errorf("file source edits: stored version %s: %w", id, err)
	}
	return v, nil
}

// readBlob は中身のファイルを読み、SHA-256 と大きさがバージョンの情報と合うかを確かめる。
func readBlob(dir string, f *sourceeditv1.File) ([]byte, error) {
	if !validID(domain.EditVersionID(f.GetSha256())) {
		return nil, fmt.Errorf("file source edits: file %s has hash %q", f.GetPath(), f.GetSha256())
	}
	content, err := os.ReadFile(filepath.Join(dir, blobsDir, f.GetSha256()))
	if err != nil {
		return nil, fmt.Errorf("file source edits: read content of %s: %w", f.GetPath(), err)
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != f.GetSha256() || int64(len(content)) != f.GetSize() {
		return nil, fmt.Errorf("file source edits: content of %s does not match its hash or size", f.GetPath())
	}
	return content, nil
}

// List は port.SourceEdits.List を満たす。
func (s *Store) List(ctx context.Context, source domain.SourceName) ([]domain.EditVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if checkSource(source) != nil {
		return nil, nil // 受け付けない名前の参照先には、バージョンがない
	}
	metas, unreadable, err := domain.SplitUnreadable(readMetas(s.sourceDir(source)))
	if err != nil {
		return nil, err
	}
	// 新しいものから。同じ時刻なら、後に残したもの（seq の大きいもの）から。
	slices.SortFunc(metas, func(a, b *sourceeditv1.Version) int {
		if c := b.GetCreatedAt().AsTime().Compare(a.GetCreatedAt().AsTime()); c != 0 {
			return c
		}
		return int(b.GetSeq() - a.GetSeq())
	})
	list := make([]domain.EditVersion, len(metas))
	for i, m := range metas {
		list[i] = fromMeta(m)
	}
	return list, domain.NewUnreadableError(unreadable)
}

// Delete は port.SourceEdits.Delete を満たす。バージョンの情報を消してから、どのバージョンも使わなくなった中身を消す。
func (s *Store) Delete(ctx context.Context, id domain.EditVersionID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, _, err := s.readMeta(id)
	if err != nil {
		return err
	}
	unlock, err := lock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(versionPath(dir, id)); errors.Is(err, fs.ErrNotExist) {
		return notFound(id) // ロックを待つあいだに別の Delete が消した
	} else if err != nil {
		return fmt.Errorf("file source edits: delete version: %w", err)
	}
	if err := atomicfile.SyncDir(filepath.Join(dir, versionsDir)); err != nil {
		return fmt.Errorf("file source edits: %w", err)
	}
	// バージョンはもう消えているので、中身を消せなくても成功にする。残った中身は次の Delete で消す。
	if err := removeUnusedBlobs(dir); err != nil {
		slog.Warn("file source edits: unused contents remain", "dir", dir, "err", err)
	}
	return nil
}

// removeUnusedBlobs は、残っているバージョンのどれも使わない中身のファイルを消す。ロックを持って呼ぶ。
// 読めないバージョンの情報が1つでもあれば、そのバージョンが使う中身を消さないように、何も消さずにエラーを返す。
func removeUnusedBlobs(dir string) error {
	metas, err := readMetas(dir)
	if err != nil {
		return err
	}
	used := make(map[string]bool)
	for _, m := range metas {
		for _, f := range m.GetFiles() {
			used[f.GetSha256()] = true
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, blobsDir))
	if err != nil {
		return fmt.Errorf("file source edits: %w", err)
	}
	for _, e := range entries {
		if used[e.Name()] || !validID(domain.EditVersionID(e.Name())) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, blobsDir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("file source edits: delete content: %w", err)
		}
	}
	return nil
}

// Export は port.SourceEdits.Export を満たす。ファイルは dir の中に「バージョンの中の順番＋元の拡張子」の名前で書く。
func (s *Store) Export(ctx context.Context, id domain.EditVersionID, dir string) ([]domain.OverlayFile, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("file source edits: export dir %q is not an absolute path: %w", dir, domain.ErrInvalidPath)
	}
	v, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("file source edits: create export dir: %w", err)
	}
	out := make([]domain.OverlayFile, len(v.Files))
	for i, f := range v.Files {
		file := filepath.Join(dir, strconv.Itoa(i)+filepath.Ext(f.Path))
		if err := os.WriteFile(file, f.Content, 0o644); err != nil {
			return nil, fmt.Errorf("file source edits: export %s: %w", f.Path, err)
		}
		out[i] = domain.OverlayFile{Path: f.Path, File: file}
	}
	return out, nil
}
