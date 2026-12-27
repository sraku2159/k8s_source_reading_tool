package httpapi

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// domain と usecase の値から api/ui/v1 のメッセージへの変換。どれも入力だけで決まる関数。

func componentStateToProto(e usecase.ComponentStateEvent) *uiv1.ComponentState {
	return &uiv1.ComponentState{
		Component:  e.Component,
		State:      e.State,
		Process:    e.Process,
		Build:      e.Build,
		BuildError: e.BuildError,
		Time:       commonproto.TimeToProto(e.Time),
		Reason:     e.Reason,
		Edit:       e.Edit,
		Failure:    processFailureToProto(e.Failure),
		LaunchArgs: launchArgsToProto(e.LaunchArgs),
		StateError: e.StateError,
	}
}

func launchArgsToProto(e *usecase.LaunchArgsEvent) *uiv1.LaunchArgs {
	if e == nil {
		return nil
	}
	return &uiv1.LaunchArgs{
		Mode: e.Mode,
		Adjustments: commonproto.Map(e.Adjustments, func(a usecase.ArgAdjustmentEvent) *uiv1.ArgAdjustment {
			return &uiv1.ArgAdjustment{Action: a.Action, Arg: a.Arg, Reason: a.Reason}
		}),
		Undecided: commonproto.Map(e.Undecided, func(u usecase.UndecidedArgsEvent) *uiv1.UndecidedArgs {
			return &uiv1.UndecidedArgs{Action: u.Action, Args: u.Args, Reason: u.Reason, Cause: u.Cause}
		}),
		Settings: settingsEventToProto(e.Settings),
	}
}

func settingsEventToProto(e *usecase.SettingsEvent) *commonv1.Settings {
	if e == nil {
		return nil
	}
	return commonproto.SettingsToProto(domain.Settings{Flags: e.Flags, FeatureGates: e.FeatureGates})
}

// startSpecFromProto は、起動の要求を起動の指定に直す。知らない渡し方は domain.ErrInvalidArgument にする。
func startSpecFromProto(m *uiv1.StartClusterRequest) (domain.StartSpec, error) {
	spec := domain.StartSpec{
		Pins:          pinsFromProto(m),
		ResetData:     m.GetResetData(),
		ResetSettings: commonproto.Map(m.GetResetSettings(), func(name string) domain.ComponentName { return domain.ComponentName(name) }),
	}
	switch mode := m.GetLaunchMode(); mode {
	case uiv1.LaunchMode_LAUNCH_MODE_UNSPECIFIED:
	case uiv1.LaunchMode_LAUNCH_MODE_FITTED:
		spec.Launch = domain.LaunchFitted
	case uiv1.LaunchMode_LAUNCH_MODE_AS_DEFINED:
		spec.Launch = domain.LaunchAsDefined
	default:
		return domain.StartSpec{}, fmt.Errorf("launch mode %d: %w", mode, domain.ErrInvalidArgument)
	}
	return spec, nil
}

// launchModeToProto は、起動の引数の渡し方を返す。まだ起動していなければ UNSPECIFIED。
func launchModeToProto(m domain.LaunchMode) uiv1.LaunchMode {
	switch m {
	case domain.LaunchFitted:
		return uiv1.LaunchMode_LAUNCH_MODE_FITTED
	case domain.LaunchAsDefined:
		return uiv1.LaunchMode_LAUNCH_MODE_AS_DEFINED
	default:
		return uiv1.LaunchMode_LAUNCH_MODE_UNSPECIFIED
	}
}

func restoreProblemToProto(p usecase.RestoreProblem) *uiv1.RestoreProblem {
	return &uiv1.RestoreProblem{Component: string(p.Component), Cause: string(p.Cause), Detail: p.Detail}
}

func processFailureToProto(f *usecase.ProcessFailure) *uiv1.ProcessFailure {
	if f == nil {
		return nil
	}
	out := &uiv1.ProcessFailure{Reason: f.Reason, StartedAt: commonproto.TimeToProto(f.StartedAt), RetryAt: commonproto.TimeToProto(f.RetryAt)}
	if f.ExitCode != nil {
		out.ExitCode = proto.Int32(int32(*f.ExitCode))
	}
	return out
}

func componentStatesToProto(es []usecase.ComponentStateEvent) []*uiv1.ComponentState {
	return commonproto.Map(es, componentStateToProto)
}

func componentSourceToProto(s usecase.ComponentSource) *uiv1.ComponentSource {
	return &uiv1.ComponentSource{Component: string(s.Component), Source: preparedSourceToProto(s.Source)}
}

func componentSourcesToProto(ss []usecase.ComponentSource) []*uiv1.ComponentSource {
	return commonproto.Map(ss, componentSourceToProto)
}

func preparedSourceToProto(p domain.PreparedSource) *uiv1.PreparedSource {
	return &uiv1.PreparedSource{
		Name: string(p.Name),
		Rule: string(p.Rule),
		Build: &uiv1.BuildSource{
			Resolved:  commonproto.ResolvedSourceToProto(p.Build.Resolved),
			Dir:       p.Build.Dir,
			GoVersion: p.Build.GoVersion,
		},
		Dependency: dependencyEvidenceToProto(p.Dependency),
	}
}

func dependencyEvidenceToProto(d *domain.DependencyEvidence) *uiv1.DependencyEvidence {
	if d == nil {
		return nil
	}
	return &uiv1.DependencyEvidence{
		From:       string(d.From),
		FromCommit: d.FromCommit,
		Version: &uiv1.DependencyVersion{
			Name:    d.Version.Name,
			Version: d.Version.Version,
			File:    d.Version.File,
			Line:    int64(d.Version.Line),
		},
		Expected:       commonproto.SourceSpecToProto(d.Expected),
		ExpectedCommit: d.ExpectedCommit,
		Differs:        d.Differs,
		CheckError:     d.CheckError,
	}
}

// pinsFromProto は、起動の指定を domain.SourcePins にする。指定のない名前は持たない。
func pinsFromProto(r interface {
	GetPins() map[string]*commonv1.SourceSpec
	GetComponentPins() map[string]*commonv1.SourceSpec
}) domain.SourcePins {
	return domain.SourcePins{
		Sources:    specsFromProto[domain.SourceName](r.GetPins()),
		Components: specsFromProto[domain.ComponentName](r.GetComponentPins()),
	}
}

// specsFromProto は、名前ごとの参照先の指定を変換する。
func specsFromProto[K ~string](specs map[string]*commonv1.SourceSpec) map[K]domain.SourceSpec {
	out := make(map[K]domain.SourceSpec, len(specs))
	for name, p := range specs {
		out[K(name)] = commonproto.SourceSpecFromProto(p)
	}
	return out
}

func componentToProto(d domain.ComponentDefinition) *uiv1.Component {
	return &uiv1.Component{
		Name:        string(d.Name),
		DependsOn:   commonproto.Map(d.DependsOn, func(n domain.ComponentName) string { return string(n) }),
		Connections: commonproto.Map(d.Connections, connectionToProto),
	}
}

func connectionToProto(c domain.Connection) *uiv1.Connection {
	return &uiv1.Connection{To: string(c.To), Label: c.Label}
}

func componentsToProto(defs []domain.ComponentDefinition) []*uiv1.Component {
	return commonproto.Map(defs, componentToProto)
}

func settingsReportToProto(r usecase.ComponentSettingsReport) *uiv1.GetComponentSettingsResponse {
	return &uiv1.GetComponentSettingsResponse{
		Flags:          commonproto.Map(r.Flags, flagSettingToProto),
		FeatureGates:   commonproto.Map(r.FeatureGates, featureGateSettingToProto),
		Running:        r.Running,
		LongPauseFlags: r.LongPauseFlags,
	}
}

func flagSettingToProto(f usecase.FlagSetting) *uiv1.FlagSetting {
	return &uiv1.FlagSetting{
		Name:        f.Doc.Name,
		Type:        f.Doc.Type,
		Default:     f.Doc.Default,
		Description: f.Doc.Description,
		Section:     f.Doc.Section,
		Value:       f.Value,
		Loaded:      f.Loaded,
	}
}

func featureGateSettingToProto(g usecase.FeatureGateSetting) *uiv1.FeatureGateSetting {
	return &uiv1.FeatureGateSetting{
		Name:          g.Gate.Name,
		Default:       g.Gate.Default,
		Stage:         string(g.Gate.Stage),
		LockToDefault: g.Gate.LockToDefault,
		Kep:           kepToProto(g.Gate.KEP),
		Enabled:       g.Enabled,
		Loaded:        g.Loaded,
		Definition:    definitionToProto(g.Gate.Definition),
	}
}

// definitionToProto は定義の位置を返す。分からない（ゼロ値）なら nil。
func definitionToProto(p domain.Position) *uiv1.SourcePosition {
	if p == (domain.Position{}) {
		return nil
	}
	return &uiv1.SourcePosition{Path: p.File, Line: int64(p.Line), Column: int64(p.Column)}
}

func kepToProto(k *domain.KEP) *uiv1.KEP {
	if k == nil {
		return nil
	}
	return &uiv1.KEP{Number: int64(k.Number), Title: k.Title, Url: k.URL}
}

func logLineToProto(l domain.LogLine) *uiv1.LogLine {
	return &uiv1.LogLine{Time: commonproto.TimeToProto(l.Time), Text: l.Text}
}
