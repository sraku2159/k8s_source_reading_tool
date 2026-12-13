package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// lastBuildFile は、最後に成功したビルドの記録のファイルの名前。<Dir>/<コンポーネント>/ の下に置く（builds の
// 下に置くと、古い複製の片付けで消える）。
const lastBuildFile = "last-build.json"

// lastBuild は、最後に成功したビルドの記録。エージェントを起動し直しても（同じ置き場で New し直しても）、前の
// ビルドの複製で起動でき、LastBuild が前の成功を返すように、置き場に残す（#385）。
// このパッケージの中だけで読み書きするファイルで、ほかの言語の実装と共有する約束ではない。
type lastBuild struct {
	// Binary は、成功したビルドの複製の絶対パス（<Dir>/<コンポーネント>/builds/build-*/<バイナリ>）。
	Binary       string            `json:"binary"`
	Flags        map[string]string `json:"flags,omitempty"`
	FeatureGates map[string]bool   `json:"featureGates,omitempty"`
	// Time は、ビルドを終えた時刻。
	Time time.Time `json:"time"`
}

// settings は、記録の設定値を返す。
func (b lastBuild) settings() domain.Settings {
	return cloneSettings(domain.Settings{Flags: b.Flags, FeatureGates: b.FeatureGates})
}

// encodeLastBuild は、成功したビルドの記録をファイルの中身にする。
func encodeLastBuild(binary string, settings domain.Settings, at time.Time) ([]byte, error) {
	return json.MarshalIndent(lastBuild{
		Binary:       binary,
		Flags:        settings.Flags,
		FeatureGates: settings.FeatureGates,
		Time:         at.UTC(),
	}, "", "  ")
}

// decodeLastBuild は、ファイルの中身 data を記録として読む。複製のパスが builds（そのコンポーネントの複製を
// 置くディレクトリ）のすぐ下のディレクトリの中のファイルでなければ断る（記録が書き換えられても、置き場の外の
// ファイルを起動しないため）。
func decodeLastBuild(data []byte, builds string) (lastBuild, error) {
	var b lastBuild
	if err := json.Unmarshal(data, &b); err != nil {
		return lastBuild{}, err
	}
	if !filepath.IsAbs(b.Binary) || filepath.Clean(b.Binary) != b.Binary {
		return lastBuild{}, fmt.Errorf("binary %q is not a clean absolute path", b.Binary)
	}
	dir := filepath.Dir(b.Binary)
	if filepath.Dir(dir) != filepath.Clean(builds) || !strings.HasPrefix(filepath.Base(dir), "build-") {
		return lastBuild{}, fmt.Errorf("binary %q is not a copy under %s", b.Binary, builds)
	}
	return b, nil
}

// saveLastBuild は、コンポーネント name の成功したビルドの記録を書く。途中で落ちても壊れた記録を残さないよう、
// 一時ファイルに書いてから名前を変える。
func (r *Runtime) saveLastBuild(name domain.ComponentName, binary string, settings domain.Settings, at time.Time) error {
	data, err := encodeLastBuild(binary, settings, at)
	if err != nil {
		return err
	}
	dir := r.componentDir(name)
	tmp, err := os.CreateTemp(dir, lastBuildFile+".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, lastBuildFile))
}

// loadLastBuild は、コンポーネント name の成功したビルドの記録を読む。記録がないときは ok が false で err が
// nil。記録が読めない、複製のパスがおかしい、複製のファイルがないときは、ok が false で err にその理由を返す。
func (r *Runtime) loadLastBuild(name domain.ComponentName) (b lastBuild, ok bool, err error) {
	data, err := os.ReadFile(filepath.Join(r.componentDir(name), lastBuildFile))
	if errors.Is(err, os.ErrNotExist) {
		return lastBuild{}, false, nil
	}
	if err != nil {
		return lastBuild{}, false, err
	}
	b, err = decodeLastBuild(data, filepath.Join(r.componentDir(name), "builds"))
	if err != nil {
		return lastBuild{}, false, err
	}
	info, err := os.Stat(b.Binary)
	if err != nil {
		return lastBuild{}, false, err
	}
	if !info.Mode().IsRegular() {
		return lastBuild{}, false, fmt.Errorf("%s is not a regular file", b.Binary)
	}
	return b, true, nil
}
