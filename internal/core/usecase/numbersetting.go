package usecase

import (
	"errors"
	"fmt"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ツール全体の設定のうち、整数1つで決まるもの（docs/decisions/0040-tool-settings.md）。画面で保存した値、デフォルトの順に使う。
// 使う側は、使うときに NumberSettings から読むので、起動し直さなくても反映される。

// NumberSettingID は、整数の設定の名前。保存するファイルの項目の名前にも使うので、変えない。
type NumberSettingID string

const (
	// SettingQuietPeriod は、新しいステップが届かなくなってから、記録を終えるまでの秒数（TracingConfig.QuietPeriod）。
	SettingQuietPeriod NumberSettingID = "quiet-period-seconds"
	// SettingMaxDuration は、記録の長さの上限の分数（TracingConfig.MaxDuration）。
	SettingMaxDuration NumberSettingID = "max-duration-minutes"
	// SettingCaptureBudget は、コンポーネントごとに残すスナップショットの大きさの上限の GiB（RecorderConfig.CaptureBudget）。
	SettingCaptureBudget NumberSettingID = "capture-budget-gib"
	// SettingCaptureLimit は、詳しく記録する関数を足すときの、スナップショットを取る回数の初めの値（domain.DetailedFunction.Limit）。
	SettingCaptureLimit NumberSettingID = "capture-limit"
	// SettingOverheadRuns は、追跡のオーバーヘッドを測るときに送る回数の初めの値（OverheadRequest.Runs）。
	SettingOverheadRuns NumberSettingID = "overhead-runs"
	// SettingReleaseInterval は、正式リリースのタグを確かめ直すまでの時間数（ReleaseListConfig.Interval）。
	SettingReleaseInterval NumberSettingID = "release-check-hours"
	// SettingRestartLimit は、リーダーを失ったコンポーネントを、1分のあいだに起動し直す回数の上限（LeaderLossConfig.RestartLimit）。
	SettingRestartLimit NumberSettingID = "leader-loss-restarts"
)

// NumberSettingRange は、整数の設定のデフォルトと、保存できる範囲（両端を含む）。
type NumberSettingRange struct {
	Default, Min, Max int
}

// numberSettings は、整数の設定のすべて。
var numberSettings = map[NumberSettingID]NumberSettingRange{
	SettingQuietPeriod:     {Default: int(DefaultQuietPeriod / time.Second), Min: 1, Max: 300},
	SettingMaxDuration:     {Default: int(DefaultMaxDuration / time.Minute), Min: 1, Max: 60},
	SettingCaptureBudget:   {Default: int(DefaultCaptureBudget >> 30), Min: 1, Max: 100},
	SettingCaptureLimit:    {Default: domain.DefaultCaptureLimit, Min: 1, Max: domain.MaxCaptureLimit},
	SettingOverheadRuns:    {Default: DefaultOverheadRuns, Min: 1, Max: MaxOverheadRuns},
	SettingReleaseInterval: {Default: int(ReleaseCheckInterval / time.Hour), Min: 1, Max: 720},
	SettingRestartLimit:    {Default: DefaultRestartLimit, Min: 0, Max: 10},
}

// contains は、v が保存できる値かを返す。
func (r NumberSettingRange) contains(v int) bool { return r.Min <= v && v <= r.Max }

// NumberSetting は、整数の設定1つの、いまの状態。
type NumberSetting struct {
	NumberSettingRange
	Value int
	// Saved は、画面で保存した値を使っていること。false ならデフォルト。
	Saved bool
}

// NumberSettingsConfig は NumberSettings の入力。どちらも要る。
type NumberSettingsConfig struct {
	// Load は、画面で保存した値を返す。知らない名前と、範囲の外の値は使わない。
	Load func() (map[NumberSettingID]int, error)
	// Update は、保存した値を change で変えて残す。保存した値を読めなければ、何も変えずにエラーを返す。
	Update func(change func(map[NumberSettingID]int)) error
}

// NumberSettings は、整数の設定を読み書きする。値は持たず、読むたびに Load を呼ぶ。複数の goroutine から使ってよい。nil なら、どれも
// デフォルトを返す。
type NumberSettings struct {
	cfg NumberSettingsConfig
}

// NewNumberSettings は NumberSettings を返す。
func NewNumberSettings(cfg NumberSettingsConfig) (*NumberSettings, error) {
	if cfg.Load == nil || cfg.Update == nil {
		return nil, errors.New("number settings: Load and Update are required")
	}
	return &NumberSettings{cfg: cfg}, nil
}

// All は、整数の設定のすべての、いまの状態を返す。保存した値を読めなければ、どれもデフォルトの状態と、その理由のエラーを返す。
func (s *NumberSettings) All() (map[NumberSettingID]NumberSetting, error) {
	saved, err := s.cfg.Load()
	out := make(map[NumberSettingID]NumberSetting, len(numberSettings))
	for id, r := range numberSettings {
		v, ok := saved[id]
		out[id] = r.setting(v, ok)
	}
	return out, err
}

// setting は、保存した値が saved のときの状態を返す。保存していないか、範囲の外なら、デフォルトを使う。
func (r NumberSettingRange) setting(saved int, ok bool) NumberSetting {
	if !ok || !r.contains(saved) {
		return NumberSetting{NumberSettingRange: r, Value: r.Default}
	}
	return NumberSetting{NumberSettingRange: r, Value: saved, Saved: true}
}

// Set は、id の値を v に変えて残す。知らない id か、範囲の外の v なら domain.ErrInvalidArgument、残せなければ domain.ErrNotReady を
// 返し、前の値のままにする。
func (s *NumberSettings) Set(id NumberSettingID, v int) error {
	r, ok := numberSettings[id]
	if !ok {
		return fmt.Errorf("number setting %q is unknown: %w", id, domain.ErrInvalidArgument)
	}
	if !r.contains(v) {
		return fmt.Errorf("%s %d is out of %d..%d: %w", id, v, r.Min, r.Max, domain.ErrInvalidArgument)
	}
	return s.update(func(saved map[NumberSettingID]int) { saved[id] = v })
}

// Reset は、id の保存した値をやめて、デフォルトに戻す。エラーは Set と同じ。
func (s *NumberSettings) Reset(id NumberSettingID) error {
	if _, ok := numberSettings[id]; !ok {
		return fmt.Errorf("number setting %q is unknown: %w", id, domain.ErrInvalidArgument)
	}
	return s.update(func(saved map[NumberSettingID]int) { delete(saved, id) })
}

func (s *NumberSettings) update(change func(map[NumberSettingID]int)) error {
	if err := s.cfg.Update(change); err != nil {
		return fmt.Errorf("save the number settings: %w: %w", domain.ErrNotReady, err)
	}
	return nil
}

// value は、id のいまの値を返す。保存した値を読めなければ、デフォルトを返す（理由は All が返す）。
func (s *NumberSettings) value(id NumberSettingID) int {
	r := numberSettings[id]
	if s == nil {
		return r.Default
	}
	saved, err := s.cfg.Load()
	if err != nil {
		return r.Default
	}
	v, ok := saved[id]
	return r.setting(v, ok).Value
}

// RecordingLimits は、記録を自動で終えるまでの2つの時間（TracingConfig.Limits）。
func (s *NumberSettings) RecordingLimits() (quiet, longest time.Duration) {
	return time.Duration(s.value(SettingQuietPeriod)) * time.Second, time.Duration(s.value(SettingMaxDuration)) * time.Minute
}

// CaptureBudget は、コンポーネントごとに残すスナップショットの大きさの上限（バイト）。
func (s *NumberSettings) CaptureBudget() int64 { return int64(s.value(SettingCaptureBudget)) << 30 }

// CaptureLimit は、詳しく記録する関数を足すときの、スナップショットを取る回数の初めの値。
func (s *NumberSettings) CaptureLimit() int { return s.value(SettingCaptureLimit) }

// OverheadRuns は、追跡のオーバーヘッドを測るときに送る回数の初めの値。
func (s *NumberSettings) OverheadRuns() int { return s.value(SettingOverheadRuns) }

// ReleaseInterval は、正式リリースのタグを確かめ直すまでの時間。
func (s *NumberSettings) ReleaseInterval() time.Duration {
	return time.Duration(s.value(SettingReleaseInterval)) * time.Hour
}

// RestartLimit は、リーダーを失ったコンポーネントを、DefaultRestartWindow のあいだに起動し直す回数の上限。0 なら起動し直さない。
func (s *NumberSettings) RestartLimit() int { return s.value(SettingRestartLimit) }
