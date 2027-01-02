package main

import (
	"path/filepath"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/toolsettings"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// openToolSettings は、画面の「ツールの設定」で変えた設定を残すファイルを返す（docs/decisions/0040-tool-settings.md）。作業用の
// ディレクトリに置くので、バックエンドを作り直しても残る。
func openToolSettings(workDir string) *toolsettings.File {
	return toolsettings.Open(filepath.Join(workDir, "tool-settings.json"))
}

// saveTraceRetention は、トレースを残す時間 after を残す。ファイルを読めなくなっていたら、作り直す（ほかの設定は、読めないあいだ
// デフォルトを使っていたので、デフォルトになる）。
func saveTraceRetention(file *toolsettings.File, after time.Duration) error {
	if _, err := file.Load(); err != nil {
		return file.Replace(toolsettings.Settings{TraceRetention: after})
	}
	return file.Update(func(s *toolsettings.Settings) { s.TraceRetention = after })
}

// newNumberSettings は、file に残す、整数1つで決まる設定を組み立てる。読めないときは、newTraceRetention が
// ログに書き、画面にも出る。
func newNumberSettings(file *toolsettings.File) (*usecase.NumberSettings, error) {
	return usecase.NewNumberSettings(usecase.NumberSettingsConfig{
		Load: func() (map[usecase.NumberSettingID]int, error) {
			s, err := file.Load()
			return renameKeys[usecase.NumberSettingID](s.Numbers), err
		},
		Update: func(change func(map[usecase.NumberSettingID]int)) error {
			return file.Update(func(s *toolsettings.Settings) {
				numbers := renameKeys[usecase.NumberSettingID](s.Numbers)
				change(numbers)
				s.Numbers = renameKeys[string](numbers)
			})
		},
	})
}

// renameKeys は、キーの型を To に変えた m のコピーを返す。m が nil でも、空の map を返す。
func renameKeys[To, From ~string](m map[From]int) map[To]int {
	out := make(map[To]int, len(m))
	for k, v := range m {
		out[To(k)] = v
	}
	return out
}
