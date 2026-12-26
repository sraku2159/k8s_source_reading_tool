// Package releasetags は、確かめた正式リリースのタグ（usecase.ReleaseTags）を1つのファイルに残し、バックエンドを作り直したあとや、
// GitHub につながらないときにも、前の一覧を出せるようにする（usecase.ReleaseListConfig の Saved と Save）。
//
// 消しても、次に一覧を開いたときに確かめ直すだけで済む。
package releasetags

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// version は、ファイルの形のバージョン。意味を変えるときに上げる。
const version = 1

// File は、残す先のファイルのパス。親のディレクトリは作っておく。
type File string

// record は、ファイルの中身。このパッケージの中だけで読み書きし、ほかの言語の実装と共有する約束ではない。
type record struct {
	Version      int          `json:"version"`
	Repositories []repository `json:"repositories"`
}

type repository struct {
	Location  string    `json:"location"`
	CheckedAt time.Time `json:"checkedAt"`
	Tags      []tag     `json:"tags"`
}

type tag struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

// Save は、all を、前の中身と置き換えて残す。
func (f File) Save(all []usecase.ReleaseTags) error {
	out := record{Version: version, Repositories: make([]repository, 0, len(all))}
	for _, r := range all {
		tags := make([]tag, 0, len(r.Tags))
		for _, t := range r.Tags {
			tags = append(tags, tag(t))
		}
		out.Repositories = append(out.Repositories, repository{Location: r.Location, CheckedAt: r.CheckedAt, Tags: tags})
	}
	data, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("release tags: %w", err)
	}
	if err := atomicfile.Write(string(f), data); err != nil {
		return fmt.Errorf("release tags: %w", err)
	}
	return nil
}

// Load は、残したものを返す。まだなければ空を返す。読めない形ならエラーを返す。
func (f File) Load() ([]usecase.ReleaseTags, error) {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("release tags: %w", err)
	}
	var in record
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("release tags: %s: %w", f, err)
	}
	if in.Version != version {
		return nil, fmt.Errorf("release tags: %s: version %d is not supported (want %d)", f, in.Version, version)
	}
	out := make([]usecase.ReleaseTags, 0, len(in.Repositories))
	for _, r := range in.Repositories {
		tags := make([]domain.SourceTag, 0, len(r.Tags))
		for _, t := range r.Tags {
			tags = append(tags, domain.SourceTag(t))
		}
		out = append(out, usecase.ReleaseTags{Location: r.Location, CheckedAt: r.CheckedAt, Tags: tags})
	}
	return out, nil
}
