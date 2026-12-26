package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// 読む画面でソースを書き換えて動かし直すための型（docs/decisions/0029-source-edit-versions.md）。
// 書き換えは変更ごとにバージョンとして残し、ビルドでは go build -overlay で元のソースに重ねる。元のソースは書き換えない。

// EditVersionID は書き換えのバージョンの ID。NewEditVersionID で、バージョンの中身（参照先、元のコミット、ファイルとその中身）から作る。
type EditVersionID string

// EditAuthorKind は、バージョンを作ったのが人かエージェントか。
type EditAuthorKind string

const (
	// EditByHuman は、人が読む画面で書き換えたバージョン。
	EditByHuman EditAuthorKind = "human"
	// EditByAgent は、エージェントが書き換えたバージョン。
	EditByAgent EditAuthorKind = "agent"
)

// EditedFile は、元のコミットから中身を変えた1つのファイル。Path はリポジトリからの相対パスで、CleanRepoPath を通る。
type EditedFile struct {
	Path    string
	Content []byte
}

// EditVersion は書き換えのバージョン。Files は前のバージョンとの違いではなく、元のコミットから変えたファイルすべてなので、
// どのバージョンも単独でビルドに重ねられる。
type EditVersion struct {
	ID EditVersionID
	// Source は書き換えた参照先、Commit は元のコミット（完全な形）。
	Source SourceName
	Commit string
	// Parent は前のバージョン。最初のバージョンは空。
	Parent EditVersionID
	Files  []EditedFile
	// Author はバージョンを作ったのが人かエージェントか、Note はその一言（任意）。
	Author    EditAuthorKind
	Note      string
	CreatedAt time.Time
}

// NewEditVersionID は、参照先、元のコミット、ファイルとその中身からバージョンの ID を作る。ファイルの順は問わない。
// 前のバージョン、作った人、一言、時刻は含めないので、同じ中身のバージョンは同じ ID になる。
func NewEditVersionID(source SourceName, commit string, files []EditedFile) EditVersionID {
	sorted := slices.SortedFunc(slices.Values(files), func(a, b EditedFile) int { return strings.Compare(a.Path, b.Path) })
	h := sha256.New()
	// 長さを前に書いて区切り、別の中身が同じ並びのバイトにならないようにする。
	write := func(b []byte) { fmt.Fprintf(h, "%d:", len(b)); h.Write(b) }
	write([]byte(source))
	write([]byte(commit))
	for _, f := range sorted {
		write([]byte(f.Path))
		write(f.Content)
	}
	return EditVersionID(hex.EncodeToString(h.Sum(nil)))
}

// ValidateContent は、バージョンの中身（ID と時刻を除く）を確かめる。保存先が ID を決める前のバージョンに使う。
// Source と Commit が空でなく、Files が1つ以上で、どのパスも CleanRepoPath を通り、同じパスが2つなく、
// Author が EditByHuman か EditByAgent であること。満たさないときは ErrInvalidArgument か ErrInvalidPath を返す。
func (v EditVersion) ValidateContent() error {
	if v.Source == "" {
		return fmt.Errorf("%w: edit version has no source", ErrInvalidArgument)
	}
	if v.Commit == "" {
		return fmt.Errorf("%w: edit version of %s has no commit", ErrInvalidArgument, v.Source)
	}
	if v.Author != EditByHuman && v.Author != EditByAgent {
		return fmt.Errorf("%w: edit version of %s has author %q", ErrInvalidArgument, v.Source, v.Author)
	}
	if len(v.Files) == 0 {
		return fmt.Errorf("%w: edit version of %s has no files", ErrInvalidArgument, v.Source)
	}
	seen := map[string]bool{}
	for _, f := range v.Files {
		p, err := CleanRepoPath(f.Path)
		if err != nil {
			return err
		}
		if p != f.Path {
			return fmt.Errorf("%w: edit version of %s has an unclean path %q", ErrInvalidPath, v.Source, f.Path)
		}
		if seen[p] {
			return fmt.Errorf("%w: edit version of %s has two files at %s", ErrInvalidArgument, v.Source, p)
		}
		seen[p] = true
	}
	return nil
}

// Validate は保存したバージョンを確かめる。ValidateContent に加えて、ID が中身から作ったもの（NewEditVersionID）で、
// 時刻があること。
func (v EditVersion) Validate() error {
	if err := v.ValidateContent(); err != nil {
		return err
	}
	if v.ID != NewEditVersionID(v.Source, v.Commit, v.Files) {
		return fmt.Errorf("%w: edit version %s does not match its content", ErrInvalidArgument, v.ID)
	}
	if v.CreatedAt.IsZero() {
		return fmt.Errorf("%w: edit version %s has no time", ErrInvalidArgument, v.ID)
	}
	return nil
}

// File は、バージョンの中で p のファイルを返す。中身はコピーして返す。
func (v EditVersion) File(p string) (EditedFile, bool) {
	i := slices.IndexFunc(v.Files, func(f EditedFile) bool { return f.Path == p })
	if i < 0 {
		return EditedFile{}, false
	}
	return EditedFile{Path: v.Files[i].Path, Content: slices.Clone(v.Files[i].Content)}, true
}

// OverlayFile は、ビルドに重ねる1つのファイル。Path はリポジトリからの相対パス、File は書き換えた中身を置いた、
// ビルドを行うマシンの中の絶対パス。
type OverlayFile struct {
	Path string
	File string
}

// GoOverlayJSON は、go build -overlay に渡す JSON（{"Replace": {元のファイルの絶対パス: 重ねるファイルの絶対パス}}）を作る。
// dir はビルドを行うディレクトリ（BuildSource.Dir）で、絶対パス。dir か File が絶対パスでないとき、Path が
// CleanRepoPath を通らないとき、同じ Path が2つあるときは ErrInvalidPath か ErrInvalidArgument を返す。
func GoOverlayJSON(dir string, files []OverlayFile) ([]byte, error) {
	if !path.IsAbs(dir) {
		return nil, fmt.Errorf("%w: build directory %q is not absolute", ErrInvalidPath, dir)
	}
	replace := make(map[string]string, len(files))
	for _, f := range files {
		p, err := CleanRepoPath(f.Path)
		if err != nil {
			return nil, err
		}
		if !path.IsAbs(f.File) {
			return nil, fmt.Errorf("%w: overlay file %q is not absolute", ErrInvalidPath, f.File)
		}
		original := path.Join(dir, p)
		if _, ok := replace[original]; ok {
			return nil, fmt.Errorf("%w: two overlay files for %s", ErrInvalidArgument, p)
		}
		replace[original] = path.Clean(f.File)
	}
	// encoding/json は map のキーを並べて書くので、同じ入力には同じ JSON を返す。
	return json.Marshal(struct {
		Replace map[string]string
	}{replace})
}

// ParseGoOverlayJSON は、GoOverlayJSON が dir に対して作った JSON を読み、重ねるファイルを Path の順に返す。元のファイルが dir の
// 中になければ ErrInvalidPath を返す。
func ParseGoOverlayJSON(dir string, b []byte) ([]OverlayFile, error) {
	var overlay struct{ Replace map[string]string }
	if err := json.Unmarshal(b, &overlay); err != nil {
		return nil, fmt.Errorf("read the overlay: %w", err)
	}
	files := make([]OverlayFile, 0, len(overlay.Replace))
	for original, file := range overlay.Replace {
		rel, ok := strings.CutPrefix(original, path.Clean(dir)+"/")
		if !ok {
			return nil, fmt.Errorf("%w: overlaid file %q is not in %q", ErrInvalidPath, original, dir)
		}
		files = append(files, OverlayFile{Path: rel, File: file})
	}
	slices.SortFunc(files, func(a, b OverlayFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}
