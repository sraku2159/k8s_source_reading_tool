// Package fake は port.ComponentRuntime のフェイク実装。ビルドもプロセスの起動もせず、状態とログだけを動かす。
package fake

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const bufferSize = 1024

// Component はフェイクのコンポーネントの振る舞い。
type Component struct {
	Name domain.ComponentName
	// Args は、定義の引数（domain.ComponentDefinition.Args）にあたるもの。LaunchedArgs が返す。
	Args []string
	// BuildFails が true なら、どのソースコードでもビルドが失敗する。
	BuildFails bool
	// FailWhen が true を返すソースコードでは、ビルドが失敗する。テストが、特定のコミットや、特定の中身の
	// 作業ツリーでのビルドを失敗させるのに使う。ロックを持った状態で呼ぶので、Runtime を呼ばない。
	FailWhen func(src domain.BuildSource) bool
}

func (c Component) fails(src domain.BuildSource) bool {
	return c.BuildFails || c.FailWhen != nil && c.FailWhen(src)
}

type component struct {
	spec  Component
	state domain.ComponentState
	build domain.BuildStatus
	// built は、成功したビルドがあるかどうか。plan と settings は、最後に成功したビルドのもので、次の起動で使う。
	built    bool
	plan     domain.BuildPlan
	settings domain.Settings
	// binary は、最後に成功したビルドの Binary を起動用に複製した先（フェイク実装では、複製せずパスだけを決める）。
	// ビルドごとに違うパスにする。
	binary string
	// running は、動いているプロセスのバイナリ。動いているあいだにビルドし直しても変わらない。
	running string
	// loaded は、動いているプロセスが起動時に読み込んだ設定値。
	loaded domain.Settings
	pid    int
	// changes は、次の起動から定義の引数に加える変更。launched と launchedEnv は、動いているプロセスに渡した引数と環境変数。
	changes     domain.ArgChanges
	launched    []string
	launchedEnv []string
	// exitOnRelease なら、次に動かしたとき、準備の前に終わる（ExitOnNextRelease）。
	exitOnRelease bool
	logs          []domain.LogLine
	// data は、保存したデータと、それに書いたバージョン。フェイクのコンポーネントは、起動するとデータを書いたことにする。
	data domain.DataHistory
	// dataResets は ResetData でデータを消した回数。
	dataResets int
}

type logSub struct {
	name domain.ComponentName
	kind domain.LogKind
	ch   chan domain.LogLine
}

// Runtime は port.ComponentRuntime のフェイク実装。
type Runtime struct {
	mu         sync.Mutex
	components map[domain.ComponentName]*component
	nextPID    int
	builds     int
	stateSubs  map[chan domain.StateChange]struct{}
	logSubs    map[*logSub]struct{}
}

var _ port.ComponentRuntime = (*Runtime)(nil)

// New は components を管理する Runtime を返す。
func New(components ...Component) *Runtime {
	s := &Runtime{
		components: map[domain.ComponentName]*component{},
		nextPID:    1000,
		stateSubs:  map[chan domain.StateChange]struct{}{},
		logSubs:    map[*logSub]struct{}{},
	}
	for _, c := range components {
		s.components[c.Name] = &component{spec: c, state: domain.StateStopped, build: domain.BuildStatus{Phase: domain.BuildNone}}
	}
	return s
}

func (s *Runtime) get(name domain.ComponentName) (*component, error) {
	c, ok := s.components[name]
	if !ok {
		return nil, fmt.Errorf("fake runtime: component %q: %w", name, domain.ErrNotFound)
	}
	return c, nil
}

// notify は、コンポーネントの今のプロセスの状態とビルドの状態を流す。s.mu を持った状態で呼ぶ。
func (s *Runtime) notify(c *component, reason string) {
	s.publish(domain.StateChange{Component: c.spec.Name, State: c.state, Build: c.build, Time: time.Now(), Reason: reason})
}

// publish は change を流す。s.mu を持った状態で呼ぶ。
func (s *Runtime) publish(change domain.StateChange) {
	for ch := range s.stateSubs {
		select {
		case ch <- change:
		default:
			panic("fake runtime: state buffer is full; read States() in the test")
		}
	}
}

// setState は s.mu を持った状態で呼ぶ。
func (s *Runtime) setState(c *component, st domain.ComponentState, reason string) {
	c.state = st
	s.notify(c, reason)
}

// log は s.mu を持った状態で呼ぶ。
func (s *Runtime) log(c *component, kind domain.LogKind, text string) {
	line := domain.LogLine{Component: c.spec.Name, Kind: kind, Time: time.Now(), Text: text}
	c.logs = append(c.logs, line)
	for sub := range s.logSubs {
		if sub.name != line.Component || sub.kind != kind {
			continue
		}
		select {
		case sub.ch <- line:
		default:
			panic("fake runtime: log buffer is full; read Logs() in the test")
		}
	}
}

// Build は port.BuildRunner を満たす。
func (s *Runtime) Build(_ context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	s.beginBuild(c)
	// フェイク実装はコマンドを実行せず、ログに書くだけにする。
	s.log(c, domain.LogBuild, fmt.Sprintf("cd %s && %s # commit %s", plan.Command.Dir, strings.Join(plan.Command.Args, " "), plan.Source.Resolved.Commit))
	if c.spec.fails(plan.Source) {
		const reason = "build failed: fake compile error"
		s.failBuild(c, reason)
		return errors.New("fake runtime: " + reason)
	}
	c.plan = plan
	s.succeedBuild(c, plan.Binary, settings)
	return nil
}

// MarkBuildRunning は、componentruntime/process の同じ名前の操作のフェイク実装（ほかのコンテナでビルドを始めた）。
func (s *Runtime) MarkBuildRunning(_ context.Context, name domain.ComponentName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	s.beginBuild(c)
	return nil
}

// MarkBuildFailed は、componentruntime/process の同じ名前の操作のフェイク実装（ほかのコンテナでのビルドが失敗した）。
func (s *Runtime) MarkBuildFailed(_ context.Context, name domain.ComponentName, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	s.failBuild(c, reason)
	return nil
}

// InstallBuild は、componentruntime/process の同じ名前の操作のフェイク実装（ほかのコンテナがビルドした binary を取り込む）。
// フェイク実装は複製せず、Build と同じくビルドごとに違う起動用のパスを決める。BuiltFrom は、取り込んだビルドでは
// 空の domain.BuildSource を返す。
func (s *Runtime) InstallBuild(_ context.Context, name domain.ComponentName, binary string, settings domain.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(binary) {
		return fmt.Errorf("fake runtime: install a build of %q needs an absolute binary path: %w", name, domain.ErrInvalidArgument)
	}
	s.beginBuild(c)
	s.log(c, domain.LogBuild, "install a build: "+binary)
	c.plan = domain.BuildPlan{}
	s.succeedBuild(c, binary, settings)
	return nil
}

// beginBuild はビルドの状態を building にする。動いているコンポーネントは、ビルドのあいだも前のビルドで
// 動き続けるので、プロセスの状態を変えない。s.mu を持った状態で呼ぶ。
func (s *Runtime) beginBuild(c *component) {
	c.build = domain.BuildStatus{Phase: domain.BuildRunning, Time: time.Now()}
	if c.state == domain.StateRunning {
		s.notify(c, "")
	} else {
		s.setState(c, domain.StateBuilding, "")
	}
}

// failBuild はビルドの失敗を記録する。前に成功したビルドは使い続ける。s.mu を持った状態で呼ぶ。
func (s *Runtime) failBuild(c *component, reason string) {
	s.log(c, domain.LogBuild, reason)
	c.build = domain.BuildStatus{Phase: domain.BuildFailed, Time: time.Now(), Reason: reason}
	if c.state == domain.StateRunning {
		s.notify(c, reason)
	} else {
		s.setState(c, domain.StateFailed, reason)
	}
}

// succeedBuild は、binary の成功したビルドを次の起動に使う結果にする。s.mu を持った状態で呼ぶ。
func (s *Runtime) succeedBuild(c *component, binary string, settings domain.Settings) {
	c.built = true
	s.builds++
	c.binary = filepath.Join("/kaidoku-fake/builds", string(c.spec.Name), strconv.Itoa(s.builds), filepath.Base(binary))
	c.settings = cloneSettings(settings)
	c.build = domain.BuildStatus{Phase: domain.BuildSucceeded, Time: time.Now()}
	if c.state == domain.StateRunning {
		s.notify(c, "")
	} else {
		s.setState(c, domain.StateStopped, "")
	}
}

// Start は port.ProcessSupervisor を満たす。
func (s *Runtime) Start(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.start(name)
}

func (s *Runtime) start(name domain.ComponentName) (domain.Process, error) {
	p, err := s.startHeld(name)
	if err != nil {
		return domain.Process{}, err
	}
	return p, s.release(name)
}

// StartHeld は port.ProcessSupervisor を満たす。
func (s *Runtime) StartHeld(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startHeld(name)
}

func (s *Runtime) startHeld(name domain.ComponentName) (domain.Process, error) {
	c, err := s.get(name)
	if err != nil {
		return domain.Process{}, err
	}
	if !c.built {
		return domain.Process{}, fmt.Errorf("fake runtime: %q has no successful build: %w", name, domain.ErrNotReady)
	}
	if c.pid != 0 {
		return s.process(c), nil
	}
	// initializing を流す前に立てる（port.BuildRunner の LastBuild の doc）。
	c.build.StartedAfter = true
	s.setState(c, domain.StateInitializing, "")
	s.nextPID++
	c.pid, c.running = s.nextPID, c.binary
	c.launched = c.changes.Apply(c.spec.Args)
	c.launchedEnv = slices.Clone(c.changes.Env)
	c.loaded = cloneSettings(c.settings)
	return s.process(c), nil
}

// Release は port.ProcessSupervisor を満たす。ExitOnNextRelease を呼んであれば、プロセスが準備の前に終わったことにする。
// 取り消された ctx では、エージェント越しの呼び出しと同じく、待たせたままエラーを返す。
func (s *Runtime) Release(ctx context.Context, name domain.ComponentName) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("fake runtime: release %q: %w", name, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.release(name)
}

func (s *Runtime) release(name domain.ComponentName) error {
	c, err := s.get(name)
	if err != nil {
		return err
	}
	switch {
	case c.pid == 0:
		return fmt.Errorf("fake runtime: %q is not started: %w", name, domain.ErrNotReady)
	case c.state == domain.StateRunning:
		return nil
	}
	c.data.Present = true
	c.data.Incomplete = c.data.Incomplete || len(c.data.Writers) == 0
	s.log(c, domain.LogRun, "started with "+formatFlags(c.loaded.Flags))
	if c.exitOnRelease {
		c.exitOnRelease = false
		s.exit(c, 1)
		return fmt.Errorf("fake runtime: start %q: exited before it became ready", name)
	}
	s.setState(c, domain.StateRunning, "")
	return nil
}

// ExitOnNextRelease は、次の Release（Start と Restart の中のものも）で、name のプロセスが準備の前に終了コード1で
// 終わるようにする。起動してすぐ終わるコンポーネントにあたる。知らない名前には domain.ErrNotFound を返す。
func (s *Runtime) ExitOnNextRelease(name domain.ComponentName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	c.exitOnRelease = true
	return nil
}

// LastBuild は port.BuildRunner を満たす。
func (s *Runtime) LastBuild(_ context.Context, name domain.ComponentName) (domain.BuildStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return domain.BuildStatus{}, err
	}
	return c.build, nil
}

func (s *Runtime) process(c *component) domain.Process {
	return domain.Process{Component: c.spec.Name, PID: c.pid, BinaryPath: c.running}
}

// Stop は port.ProcessSupervisor を満たす。
func (s *Runtime) Stop(_ context.Context, name domain.ComponentName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stop(name)
}

func (s *Runtime) stop(name domain.ComponentName) error {
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if c.pid == 0 {
		return nil
	}
	s.setState(c, domain.StateShuttingDown, "")
	s.log(c, domain.LogRun, "shutting down")
	c.pid = 0
	s.setState(c, domain.StateStopped, "")
	return nil
}

// Exit は、動いている name のプロセスが、Stop を経ずに終了コード code で自分で終わったことにする。終わる前に、
// 動いているあいだのログ（domain.LogRun）に lines を書く（リーダーを失ったことを示すログなど）。テストが、
// プロセスが落ちたときの扱いを確かめるのに使う。動いていなければ domain.ErrNotReady を返す。
func (s *Runtime) Exit(name domain.ComponentName, code int, lines ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if c.state != domain.StateRunning {
		return fmt.Errorf("fake runtime: %q is not running: %w", name, domain.ErrNotReady)
	}
	for _, line := range lines {
		s.log(c, domain.LogRun, line)
	}
	s.exit(c, code)
	return nil
}

// exit は、c のプロセスが終了コード code で自分で終わったことにする。s.mu を持った状態で呼ぶ。
func (s *Runtime) exit(c *component, code int) {
	reason := fmt.Sprintf("exited: exit status %d", code)
	s.log(c, domain.LogRun, reason)
	c.pid = 0
	c.state = domain.StateFailed
	s.publish(domain.StateChange{Component: c.spec.Name, State: c.state, Build: c.build, Time: time.Now(), Reason: reason, Exit: &domain.ProcessExit{Code: code}})
}

// Restart は port.ProcessSupervisor を満たす。
func (s *Runtime) Restart(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.stop(name); err != nil {
		return domain.Process{}, err
	}
	return s.start(name)
}

// ResetData は port.DataResetter を満たす。データの中身は持たないので、あることと書いたバージョンを忘れ、消した回数を数える。
func (s *Runtime) ResetData(_ context.Context, name domain.ComponentName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if c.pid != 0 {
		return fmt.Errorf("fake runtime: %q is running: %w", name, domain.ErrNotReady)
	}
	c.data = domain.DataHistory{}
	c.dataResets++
	s.log(c, domain.LogRun, "data removed")
	return nil
}

// SetArgChanges は port.LaunchArgs を満たす。
func (s *Runtime) SetArgChanges(_ context.Context, name domain.ComponentName, changes domain.ArgChanges) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if err := changes.Validate(); err != nil {
		return fmt.Errorf("fake runtime: %q: %w", name, err)
	}
	c.changes = changes.Clone()
	return nil
}

// LaunchedArgs は、name を最後に起動したときに渡した引数（Component.Args に変更を加えたもの）を返す。
func (s *Runtime) LaunchedArgs(name domain.ComponentName) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.components[name]
	if !ok {
		return nil
	}
	return slices.Clone(c.launched)
}

// LaunchedEnv は、name を最後に起動したときに渡した環境変数（NAME=value）を返す。
func (s *Runtime) LaunchedEnv(name domain.ComponentName) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.components[name]
	if !ok {
		return nil
	}
	return slices.Clone(c.launchedEnv)
}

// RecordDataWriter は port.DataVersions を満たす。
func (s *Runtime) RecordDataWriter(_ context.Context, name domain.ComponentName, w domain.DataWriter) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	c.data = c.data.WithWriter(w)
	return nil
}

// DataHistory は port.DataVersions を満たす。
func (s *Runtime) DataHistory(_ context.Context, name domain.ComponentName) (domain.DataHistory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil || !c.data.Present {
		return domain.DataHistory{}, err
	}
	h := c.data
	h.Writers = slices.Clone(h.Writers)
	return h, nil
}

// BuiltFrom は、最後に成功したビルドのソースコードを返す。ビルドしていなければ false を返す。
func (s *Runtime) BuiltFrom(name domain.ComponentName) (domain.BuildSource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.components[name]
	if !ok || !c.built {
		return domain.BuildSource{}, false
	}
	return c.plan.Source, true
}

// DataResets は、ResetData でデータを消した回数を返す。
func (s *Runtime) DataResets(name domain.ComponentName) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.components[name]
	if !ok {
		return 0
	}
	return c.dataResets
}

// State は port.ProcessSupervisor を満たす。
func (s *Runtime) State(_ context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return "", err
	}
	return c.state, nil
}

// States は port.ProcessSupervisor を満たす。
func (s *Runtime) States(ctx context.Context) (<-chan domain.StateChange, error) {
	ch := make(chan domain.StateChange, bufferSize)
	s.mu.Lock()
	s.stateSubs[ch] = struct{}{}
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.stateSubs, ch)
		close(ch)
	}()
	return ch, nil
}

// Logs は port.LogSource を満たす。
func (s *Runtime) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return nil, err
	}
	sub := &logSub{name: name, kind: kind, ch: make(chan domain.LogLine, len(c.logs)+bufferSize)}
	for _, l := range c.logs {
		if l.Kind == kind {
			sub.ch <- l
		}
	}
	s.logSubs[sub] = struct{}{}
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.logSubs, sub)
		close(sub.ch)
	}()
	return sub.ch, nil
}

// Running は port.ProcessSupervisor を満たす。
func (s *Runtime) Running(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return domain.Process{}, err
	}
	if c.pid == 0 {
		return domain.Process{}, fmt.Errorf("fake runtime: %q is not running: %w", name, domain.ErrNotReady)
	}
	return s.process(c), nil
}

// LoadedSettings は port.ProcessSupervisor を満たす。
func (s *Runtime) LoadedSettings(_ context.Context, name domain.ComponentName) (domain.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return domain.Settings{}, err
	}
	if c.state != domain.StateRunning {
		return domain.Settings{}, fmt.Errorf("fake runtime: %q is not running: %w", name, domain.ErrNotReady)
	}
	return cloneSettings(c.loaded), nil
}

func cloneSettings(s domain.Settings) domain.Settings {
	return domain.Settings{Flags: maps.Clone(s.Flags), FeatureGates: maps.Clone(s.FeatureGates)}
}

func formatFlags(flags map[string]string) string {
	parts := make([]string, 0, len(flags))
	for k, v := range flags {
		parts = append(parts, fmt.Sprintf("--%s=%q", k, v))
	}
	sort.Strings(parts)
	if len(parts) == 0 {
		return "default flags"
	}
	return strings.Join(parts, " ")
}
