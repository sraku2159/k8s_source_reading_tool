package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// recordPlan は、記録を始めるときに何をどこにアタッチするか。planRecording が決め、attachPlan がこのとおりにアタッチする。
type recordPlan struct {
	// traced は、追跡をアタッチする対象（観測する箇所の定義があるもの）。
	traced []Target
	// fitted は、コンポーネントごとの、追跡の方式に渡す前の定義。定義のないコンポーネントも入れる。
	fitted map[domain.ComponentName]domain.FittedProbes
	// roles は、観測する箇所ごとの、イベントの扱い（Recording.roles の初めの値）。
	roles map[probeRef]probeRole
	// components は、接続の観測をアタッチするコンポーネント。定義があるかとは関係ない（RecorderConfig.Net）。
	components []domain.ComponentName
}

// planRecording は、targets と、それぞれの定義 fitted（targets と同じ並び）、記録のあいだにアタッチするすべての対象 all から、
// アタッチするものを決める。どの対象にも定義がなければ domain.ErrInvalidArgument を返す。純粋な関数。
func planRecording(targets, all []Target, fitted []domain.FittedProbes) (recordPlan, error) {
	plan := recordPlan{
		fitted:     map[domain.ComponentName]domain.FittedProbes{},
		roles:      map[probeRef]probeRole{},
		components: componentsOf(all),
	}
	for i, t := range targets {
		c := t.Process.Component
		plan.fitted[c] = fitted[i]
		if len(fitted[i].Probes) == 0 {
			continue
		}
		for _, p := range fitted[i].Probes {
			plan.roles[probeRef{c, p.ID}] = roleOf(p)
		}
		plan.traced = append(plan.traced, t)
	}
	if len(plan.traced) == 0 {
		return recordPlan{}, fmt.Errorf("record trace: no probes for any target: %w", domain.ErrInvalidArgument)
	}
	return plan, nil
}

// componentsOf は、targets のコンポーネントを、重ねずに最初に出た順で返す。
func componentsOf(targets []Target) []domain.ComponentName {
	var cs []domain.ComponentName
	for _, t := range targets {
		if c := t.Process.Component; !slices.Contains(cs, c) {
			cs = append(cs, c)
		}
	}
	return cs
}

// attachments は、記録を始めるときにアタッチしたもの。
type attachments struct {
	traces []tracedTarget
	// exited は、recordPlan.traced のうち、プロセスが終わっていたので飛ばした対象。
	exited []Target
	nets   []port.NetSession
	// fitted は、recordPlan.fitted から、追跡の方式が断った定義を外したもの。
	fitted map[domain.ComponentName]domain.FittedProbes
}

// tracedTarget は、追跡をアタッチした対象。
type tracedTarget struct {
	target  Target
	session port.TraceSession
}

// undo は、アタッチしたものを、追跡、接続の観測の順に外し、cause に外すときのエラーを足して返す。外せなかったものは left に残す。
func (a attachments) undo(ctx context.Context, left *leftAttachments, cause error) error {
	for _, t := range a.traces {
		cause = left.detachAfter(ctx, t.session, cause)
	}
	for _, s := range a.nets {
		cause = left.detachAfter(ctx, s, cause)
	}
	return cause
}

// attachPlan は、plan のとおりに、追跡をアタッチして観測する箇所を置き、そのあと接続の観測をアタッチする。どの箇所も観測できなければ
// エラーにする。ただし起動の記録（startup）では、続くコンポーネントで観測できることがあるので続ける。プロセスが終わっていた対象
// （domain.ErrProcessExited）は飛ばし（attachments.exited）、どれも終わっていれば domain.ErrComponentNotRunning を返す。ほかの理由で
// アタッチできないものが1つでもあれば、エラーにする。エラーのときも、そこまでにアタッチしたものを返すので、呼ぶ側が外す
// （attachments.undo）。
func (r *Recorder) attachPlan(ctx context.Context, plan recordPlan, startup bool) (attachments, error) {
	att := attachments{fitted: maps.Clone(plan.fitted)}
	observed := 0
	for _, t := range plan.traced {
		c := t.Process.Component
		s, err := r.tracer.Attach(ctx, t.Process)
		if errors.Is(err, domain.ErrProcessExited) {
			att.exited = append(att.exited, t)
			continue
		}
		if err != nil {
			return att, fmt.Errorf("attach to %s (pid %d): %w", c, t.Process.PID, err)
		}
		att.traces = append(att.traces, tracedTarget{target: t, session: s})
		placed, err := setProbes(ctx, s, att.fitted[c])
		if err != nil {
			return att, fmt.Errorf("set probes for %s: %w", c, err)
		}
		att.fitted[c] = placed
		observed += len(placed.Probes)
	}
	if len(att.traces) == 0 {
		return att, fmt.Errorf("record trace: the processes of all the components to observe (%s) have exited: %w", joinNames(componentsOf(att.exited)), domain.ErrComponentNotRunning)
	}
	if observed == 0 && !startup {
		return att, fmt.Errorf("record trace: the tracer can observe none of the probes: %w", newNotObservedError(allUnreadParts(att.fitted), nil))
	}
	for _, c := range plan.components {
		s, err := r.attachNet(ctx, c)
		if err != nil {
			return att, err
		}
		if s != nil {
			att.nets = append(att.nets, s)
		}
	}
	return att, nil
}

func joinNames(cs []domain.ComponentName) string {
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = string(c)
	}
	return strings.Join(names, ", ")
}

// without は、targets から exited のコンポーネントの対象を除いて返す。純粋な関数。
func without(targets, exited []Target) []Target {
	names := componentsOf(exited)
	return slices.DeleteFunc(slices.Clone(targets), func(t Target) bool { return slices.Contains(names, t.Process.Component) })
}

// attachNet は、コンポーネントに接続の観測をアタッチする。RecorderConfig.Net がないとき、アタッチする先がない
// （domain.ErrNotFound）ときは nil を返す。
func (r *Recorder) attachNet(ctx context.Context, c domain.ComponentName) (port.NetSession, error) {
	if r.net == nil {
		return nil, nil
	}
	s, err := r.net.Attach(ctx, c)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("attach net observer to %s: %w", c, err)
	}
	return s, nil
}
