// Package fake は port.ComponentSupervisor の偽の実装。ビルドもプロセスの起動もせず、状態とログだけを動かす。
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
	// BuildFails が true なら、ビルドが失敗する。
	BuildFails bool
}

type component struct {
	spec  Component
	state domain.ComponentState
	built bool
	// source と settings は、最後に成功したビルドのもの。次の起動で使う。
	source   domain.BuildSource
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

// Supervisor は port.ComponentSupervisor の偽の実装。
type Supervisor struct {
	mu         sync.Mutex
	components map[domain.ComponentName]*component
	nextPID    int
	stateSubs  map[chan domain.StateChange]struct{}
	logSubs    map[*logSub]struct{}
}

var _ port.ComponentSupervisor = (*Supervisor)(nil)

// New は components を管理する Supervisor を返す。
func New(components ...Component) *Supervisor {
	s := &Supervisor{
		components: map[domain.ComponentName]*component{},
		nextPID:    1000,
		stateSubs:  map[chan domain.StateChange]struct{}{},
		logSubs:    map[*logSub]struct{}{},
	}
	for _, c := range components {
		s.components[c.Name] = &component{spec: c, state: domain.StateStopped}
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

// setState は s.mu を持った状態で呼ぶ。
func (s *Supervisor) setState(c *component, st domain.ComponentState, reason string) {
	c.state = st
	change := domain.StateChange{Component: c.spec.Name, State: st, Time: time.Now(), Reason: reason}
	for ch := range s.stateSubs {
		select {
		case ch <- change:
		default:
			panic("fake supervisor: state buffer is full; read States() in the test")
		}
	}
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

// Build は port.ComponentSupervisor を満たす。
func (s *Supervisor) Build(_ context.Context, name domain.ComponentName, src domain.BuildSource, settings domain.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return err
	}
	// 動いているコンポーネントは、ビルドのあいだも前のビルドで動き続けるので、状態を変えない。
	running := c.state == domain.StateRunning
	if !running {
		s.setState(c, domain.StateBuilding, "")
	}
	s.log(c, domain.LogBuild, fmt.Sprintf("cd %s && mise exec go@%s -- make WHAT=cmd/%s DBG=1 # commit %s", src.Dir, src.GoVersion, name, src.Resolved.Commit))
	if c.spec.BuildFails {
		s.log(c, domain.LogBuild, "build failed: fake compile error")
		if !running {
			s.setState(c, domain.StateFailed, "build failed")
			c.built = false
		}
		return errors.New("fake supervisor: build failed")
	}
	c.built = true
	c.source = src
	c.settings = cloneSettings(settings)
	if !running {
		s.setState(c, domain.StateStopped, "")
	}
	return nil
}

// Start は port.ComponentSupervisor を満たす。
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
		return domain.Process{}, fmt.Errorf("fake supervisor: %q is not built: %w", name, domain.ErrNotReady)
	}
	if c.state == domain.StateRunning {
		return s.process(c), nil
	}
	s.setState(c, domain.StateInitializing, "")
	s.nextPID++
	c.pid = s.nextPID
	c.loaded = cloneSettings(c.settings)
	s.log(c, domain.LogRun, "started with "+formatFlags(c.loaded.Flags))
	s.setState(c, domain.StateRunning, "")
	return s.process(c), nil
}

func (s *Supervisor) process(c *component) domain.Process {
	return domain.Process{Component: c.spec.Name, PID: c.pid, BinaryPath: "/fake/bin/" + string(c.spec.Name)}
}

// Stop は port.ComponentSupervisor を満たす。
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

// Restart は port.ComponentSupervisor を満たす。
func (s *Supervisor) Restart(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.stop(name); err != nil {
		return domain.Process{}, err
	}
	return s.start(name)
}

// ResetData は port.ComponentSupervisor を満たす。偽のコンポーネントはデータを持たないので、消した回数だけを数える。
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
	return c.source, true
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

// State は port.ComponentSupervisor を満たす。
func (s *Supervisor) State(_ context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.get(name)
	if err != nil {
		return "", err
	}
	return c.state, nil
}

// States は port.ComponentSupervisor を満たす。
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

// Logs は port.ComponentSupervisor を満たす。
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

// LoadedSettings は port.ComponentSupervisor を満たす。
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
