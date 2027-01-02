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
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
)

// version は、ファイルの形のバージョン。意味を変えるときに上げる。項目を足すだけなら上げない。
const version = 1

// File は、残す先のファイルのパス。親のディレクトリは作っておく。
type File string

// Settings は、画面で保存した設定。ゼロ値の項目は、保存していないことを表す。
type Settings struct {
	// TraceRetention は、トレースを残す時間。
	TraceRetention time.Duration
}

// record は、ファイルの中身。時間は、人が読めるように time.Duration の文字列の形（例: 720h0m0s）で書く。
type record struct {
	Version        int    `json:"version"`
	TraceRetention string `json:"traceRetention,omitempty"`
}

// Save は、s を、前の中身と置き換えて残す。
func (f File) Save(s Settings) error {
	r := record{Version: version}
	if s.TraceRetention != 0 {
		r.TraceRetention = s.TraceRetention.String()
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("tool settings: %w", err)
	}
	if err := atomicfile.Write(string(f), data); err != nil {
		return fmt.Errorf("tool settings: %w", err)
	}
	return nil
}

// Load は、残したものを返す。まだなければゼロ値を返す。読めない形ならエラーを返す。
func (f File) Load() (Settings, error) {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("tool settings: %w", err)
	}
	s, err := decode(data)
	if err != nil {
		return Settings{}, fmt.Errorf("tool settings: %s: %w", f, err)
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
	if r.TraceRetention == "" {
		return Settings{}, nil
	}
	after, err := time.ParseDuration(r.TraceRetention)
	if err != nil {
		return Settings{}, fmt.Errorf("traceRetention: %w", err)
	}
	return Settings{TraceRetention: after}, nil
}
