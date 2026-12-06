// Package fake は port.ProcessSupervisor の偽の実装。状態を共有する port.BuildRunner、port.LogSource、
// port.DataResetter もあわせて満たす（port の BuildRunner の doc）。ビルドもプロセスの起動もせず、状態とログだけを
// 動かす。
package fake

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const bufferSize = 1024

// Component は偽のコンポーネントの振る舞い。
type Component struct {
	Name domain.ComponentName
	// BuildFails が true なら、どのソースコードでもビルドが失敗する。
	BuildFails bool
	// FailWhen が true を返すソースコードでは、ビルドが失敗する。テストが、特定のコミットや、特定の中身の
	// 作業ツリーでのビルドを失敗させるのに使う。ロックを持った状態で呼ぶので、Supervisor を呼ばない。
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
	// loaded は、動いているプロセスが起動時に読み込んだ設定値。
	loaded domain.Settings
	pid    int
	logs   []domain.LogLine
	// dataResets は ResetData でデータを消した回数。
	dataResets int
}

type logSub struct {
	name domain.ComponentName
	kind domain.LogKind
	ch   chan domain.LogLine
}

// Supervisor は port.ProcessSupervisor、port.BuildRunner、port.LogSource、port.DataResetter の偽の実装。
type Supervisor struct {
	mu         sync.Mutex
	components map[domain.ComponentName]*component
	nextPID    int
	stateSubs  map[chan domain.StateChange]struct{}
	logSubs    map[*logSub]struct{}
}

var (
	_ port.ProcessSupervisor = (*Supervisor)(nil)
	_ port.BuildRunner       = (*Supervisor)(nil)
	_ port.LogSource         = (*Supervisor)(nil)
	_ port.DataResetter      = (*Supervisor)(nil)
)

// New は components を管理する Supervisor を返す。
func New(components ...Component) *Supervisor {
	s := &Supervisor{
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

func (s *Supervisor) get(name domain.ComponentName) (*component, error) {
	c, ok := s.components[name]
	if !ok {
		return nil, fmt.Errorf("fake supervisor: component %q: %w", name, domain.ErrNotFound)
	}
	return c, nil
}

// notify は、コンポーネントの今のプロセスの状態とビルドの状態を流す。s.mu を持った状態で呼ぶ。
func (s *Supervisor) notify(c *component, reason string) {
	change := domain.StateChange{Component: c.spec.Name, State: c.state, Build: c.build, Time: time.Now(), Reason: reason}
	for ch := range s.stateSubs {
		select {
		case ch <- change:
		default:
			panic("fake supervisor: state buffer is full; read States() in the test")
		}
	}
}

// setState は s.mu を持った状態で呼ぶ。
func (s *Supervisor) setState(c *component, st domain.ComponentState, reason string) {
	c.state = st
	s.notify(c, reason)
}

// log は s.mu を持った状態で呼ぶ。
func (s *Supervisor) log(c *component, kind domain.LogKind, text string) {
	line := domain.LogLine{Component: c.spec.Name, Kind: kind, Time: time.Now(), Text: text}
	c.logs = append(c.logs, line)
	for sub := range s.logSubs {
		if sub.name != line.Component || sub.kind != kind {
			continue
		}
		select {
		case sub.ch <- line:
		default:
			panic("fake supervisor: log buffer is full; read Logs() in the test")
		}
	}
}

// Build は port.BuildRunner を満たす。
func (s *Supervisor) Build(_ context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	// 動いているコンポーネントは、ビルドのあいだも前のビルドで動き続けるので、プロセスの状態を変えない。
	running := c.state == domain.StateRunning
	c.build = domain.BuildStatus{Phase: domain.BuildRunning, Time: time.Now()}
	if running {
		s.notify(c, "")
	} else {
		s.setState(c, domain.StateBuilding, "")
	}
	// 偽の実装はコマンドを実行せず、ログに書くだけにする。
	s.log(c, domain.LogBuild, fmt.Sprintf("cd %s && %s # commit %s", plan.Command.Dir, strings.Join(plan.Command.Args, " "), plan.Source.Resolved.Commit))
	if c.spec.fails(plan.Source) {
		const reason = "build failed: fake compile error"
		s.log(c, domain.LogBuild, reason)
		c.build = domain.BuildStatus{Phase: domain.BuildFailed, Time: time.Now(), Reason: reason}
		if running {
			s.notify(c, reason)
		} else {
			s.setState(c, domain.StateFailed, reason)
		}
		return errors.New("fake supervisor: " + reason)
	}
	c.built = true
	c.plan = plan
	c.settings = cloneSettings(settings)
	c.build = domain.BuildStatus{Phase: domain.BuildSucceeded, Time: time.Now()}
	if running {
		s.notify(c, "")
	} else {
		s.setState(c, domain.StateStopped, "")
	}
	return nil
}

// Start は port.ProcessSupervisor を満たす。
func (s *Supervisor) Start(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.start(name)
}

func (s *Supervisor) start(name domain.ComponentName) (domain.Process, error) {
	c, err := s.get(name)
	if err != nil {
		return domain.Process{}, err
	}
	if !c.built {
		return domain.Process{}, fmt.Errorf("fake supervisor: %q has no successful build: %w", name, domain.ErrNotReady)
	}
	if c.state == domain.StateRunning {
		return s.process(c), nil
	}
	// initializing を流す前に立てる（port.BuildRunner の LastBuild の doc）。
	c.build.StartedAfter = true
	s.setState(c, domain.StateInitializing, "")
	s.nextPID++
	c.pid = s.nextPID
	c.loaded = cloneSettings(c.settings)
	s.log(c, domain.LogRun, "started with "+formatFlags(c.loaded.Flags))
	s.setState(c, domain.StateRunning, "")
	return s.process(c), nil
}

// LastBuild は port.BuildRunner を満たす。
func (s *Supervisor) LastBuild(_ context.Context, name domain.ComponentName) (domain.BuildStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return domain.BuildStatus{}, err
	}
	return c.build, nil
}

func (s *Supervisor) process(c *component) domain.Process {
	return domain.Process{Component: c.spec.Name, PID: c.pid, BinaryPath: c.plan.Binary}
}

// Stop は port.ProcessSupervisor を満たす。
func (s *Supervisor) Stop(_ context.Context, name domain.ComponentName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stop(name)
}

func (s *Supervisor) stop(name domain.ComponentName) error {
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if c.state != domain.StateRunning {
		return nil
	}
	s.setState(c, domain.StateShuttingDown, "")
	s.log(c, domain.LogRun, "shutting down")
	c.pid = 0
	s.setState(c, domain.StateStopped, "")
	return nil
}

// Restart は port.ProcessSupervisor を満たす。
func (s *Supervisor) Restart(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.stop(name); err != nil {
		return domain.Process{}, err
	}
	return s.start(name)
}

// ResetData は port.DataResetter を満たす。偽のコンポーネントはデータを持たないので、消した回数だけを数える。
func (s *Supervisor) ResetData(_ context.Context, name domain.ComponentName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	if c.state == domain.StateRunning {
		return fmt.Errorf("fake supervisor: %q is running: %w", name, domain.ErrNotReady)
	}
	c.dataResets++
	s.log(c, domain.LogRun, "data removed")
	return nil
}

// BuiltFrom は、最後に成功したビルドのソースコードを返す。ビルドしていなければ false を返す。
func (s *Supervisor) BuiltFrom(name domain.ComponentName) (domain.BuildSource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.components[name]
	if !ok || !c.built {
		return domain.BuildSource{}, false
	}
	return c.plan.Source, true
}

// DataResets は、ResetData でデータを消した回数を返す。
func (s *Supervisor) DataResets(name domain.ComponentName) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.components[name]
	if !ok {
		return 0
	}
	return c.dataResets
}

// State は port.ProcessSupervisor を満たす。
func (s *Supervisor) State(_ context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return "", err
	}
	return c.state, nil
}

// States は port.ProcessSupervisor を満たす。
func (s *Supervisor) States(ctx context.Context) (<-chan domain.StateChange, error) {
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
func (s *Supervisor) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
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

// LoadedSettings は port.ProcessSupervisor を満たす。
func (s *Supervisor) LoadedSettings(_ context.Context, name domain.ComponentName) (domain.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return domain.Settings{}, err
	}
	if c.state != domain.StateRunning {
		return domain.Settings{}, fmt.Errorf("fake supervisor: %q is not running: %w", name, domain.ErrNotReady)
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
