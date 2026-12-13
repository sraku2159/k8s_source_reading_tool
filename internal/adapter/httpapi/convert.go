package httpapi

import (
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
	}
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

// pinsFromProto は、起動の指定をソースの名前ごとの domain.SourceSpec にする。指定のない名前は持たない。
func pinsFromProto(pins map[string]*commonv1.SourceSpec) map[domain.SourceName]domain.SourceSpec {
	out := make(map[domain.SourceName]domain.SourceSpec, len(pins))
	for name, p := range pins {
		out[domain.SourceName(name)] = commonproto.SourceSpecFromProto(p)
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
