// Package toolsettings は、設定のページで変えたツール全体の設定（docs/decisions/0040-tool-settings.md）を1つの JSON のファイルに残し、
// バックエンドを起動し直したあとにも読めるようにする。ファイルは作業用のディレクトリ（共有ボリューム）に置き、ほかのコンテナからも
// 読めるので、認証情報は入れない。
//
// ファイルは置き換えの形で書く（atomicfile）ので、書いている途中で落ちても、前の内容のまま残る。
package toolsettings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
)

// version は、ファイルの形のバージョン。意味を変えるときに上げる。項目を足すだけなら上げない。
const version = 1

// File は、設定を残すファイル。複数の goroutine から使ってよい。
type File struct {
	path string
	// mu は、Update が読んでから書くまでのあいだ、ほかの Update を待たせる。
	mu sync.Mutex
}

// Open は、path（親のディレクトリは作っておく）に設定を残す File を返す。読み書きはまだしない。
func Open(path string) *File { return &File{path: path} }

// Settings は、画面で保存した設定。ゼロ値の項目は、保存していないことを表す。
type Settings struct {
	// TraceRetention は、トレースを残す時間。
	TraceRetention time.Duration
	// Numbers は、整数1つで決まる設定の、名前から値。
	Numbers map[string]int
}

// record は、ファイルの中身。時間は、人が読めるように time.Duration の文字列の形（例: 720h0m0s）で書く。
type record struct {
	Version        int            `json:"version"`
	TraceRetention string         `json:"traceRetention,omitempty"`
	Numbers        map[string]int `json:"numbers,omitempty"`
}

// Update は、残した設定を change で変えて残す。ほかの項目は変えない。残した設定を読めなければ、何も変えずにエラーを返す。
func (f *File) Update(change func(*Settings)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.Load()
	if err != nil {
		return err
	}
	change(&s)
	return f.write(s)
}

// Replace は、残した設定を読まずに、s だけを残す。読めなくなったファイルを作り直すのに使う。
func (f *File) Replace(s Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.write(s)
}

func (f *File) write(s Settings) error {
	r := record{Version: version, Numbers: s.Numbers}
	if s.TraceRetention != 0 {
		r.TraceRetention = s.TraceRetention.String()
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("tool settings: %w", err)
	}
	if err := atomicfile.Write(f.path, data); err != nil {
		return fmt.Errorf("tool settings: %w", err)
	}
	return nil
}

// Load は、残したものを返す。まだなければゼロ値を返す。読めない形ならエラーを返す。
func (f *File) Load() (Settings, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("tool settings: %w", err)
	}
	s, err := decode(data)
	if err != nil {
		return Settings{}, fmt.Errorf("tool settings: %s: %w", f.path, err)
	}
	return s, nil
}

func decode(data []byte) (Settings, error) {
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return Settings{}, err
	}
	if r.Version != version {
		return Settings{}, fmt.Errorf("version %d is not supported (want %d)", r.Version, version)
	}
	s := Settings{Numbers: r.Numbers}
	if r.TraceRetention == "" {
		return s, nil
	}
	after, err := time.ParseDuration(r.TraceRetention)
	if err != nil {
		return Settings{}, fmt.Errorf("traceRetention: %w", err)
	}
	s.TraceRetention = after
	return s, nil
}
