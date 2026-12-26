package httpapi

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Features は、選んだ参照先で使える機能の一覧（usecase.FeatureView が満たす、#844）。
type Features interface {
	List(ctx context.Context) ([]usecase.ComponentFeatures, error)
}

var _ Features = (*usecase.FeatureView)(nil)

// Definitions は、外の定義の報告と、ディレクトリの読み直し（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）。
type Definitions interface {
	// Report は、最後に読んだディレクトリの報告を返す。
	Report() (domain.DefinitionReport, error)
	// Reload は、ディレクトリを読み直して、その報告を返す。
	Reload() (domain.DefinitionReport, error)
}

// VersionSkews は、バージョンの組み合わせが公式の範囲に入るかを調べる（usecase.SkewView が満たす、#841）。
type VersionSkews interface {
	// Started は、最後の起動で選んだ参照先を調べる。
	Started(ctx context.Context) ([]domain.SkewResult, error)
	// Planned は、pins を指定して起動したときの参照先を調べる。
	Planned(ctx context.Context, pins domain.SourcePins) ([]domain.SkewResult, error)
}

var _ VersionSkews = (*usecase.SkewView)(nil)

// FeatureConfig は、使える機能、外の定義、バージョンの組み合わせ（FeatureService）に使うもの。
type FeatureConfig struct {
	// List は、選んだ参照先で使える機能の一覧。nil なら failed_precondition を返す。
	List Features
	// Definitions は、外の定義の報告と読み直し。nil なら failed_precondition を返す。
	Definitions Definitions
	// VersionSkews は、バージョンの組み合わせが公式の範囲に入るかを調べる。nil なら failed_precondition を返す。
	VersionSkews VersionSkews
}

// featureService は FeatureService の実装。
type featureService struct{ cfg FeatureConfig }

var _ uiv1connect.FeatureServiceHandler = featureService{}

var (
	errNoFeatures    = fmt.Errorf("the feature list is not configured: %w", domain.ErrNotReady)
	errNoSkews       = fmt.Errorf("the version skew check is not configured: %w", domain.ErrNotReady)
	errNoDefinitions = fmt.Errorf("definitions are not configured: %w", domain.ErrNotReady)
)

// ListFeatures は uiv1connect.FeatureServiceHandler を満たす。
func (s featureService) ListFeatures(ctx context.Context, _ *connect.Request[uiv1.ListFeaturesRequest]) (*connect.Response[uiv1.ListFeaturesResponse], error) {
	if s.cfg.List == nil {
		return nil, toConnectError(errNoFeatures)
	}
	list, err := s.cfg.List.List(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListFeaturesResponse{Components: commonproto.Map(list, componentFeaturesToProto)}), nil
}

// GetDefinitions は uiv1connect.FeatureServiceHandler を満たす。
func (s featureService) GetDefinitions(context.Context, *connect.Request[uiv1.GetDefinitionsRequest]) (*connect.Response[uiv1.GetDefinitionsResponse], error) {
	report, err := s.report(Definitions.Report)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.GetDefinitionsResponse{Report: report}), nil
}

// ReloadDefinitions は uiv1connect.FeatureServiceHandler を満たす。
func (s featureService) ReloadDefinitions(context.Context, *connect.Request[uiv1.ReloadDefinitionsRequest]) (*connect.Response[uiv1.ReloadDefinitionsResponse], error) {
	report, err := s.report(Definitions.Reload)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.ReloadDefinitionsResponse{Report: report}), nil
}

// report は、read で得た報告を API の形で返す。
func (s featureService) report(read func(Definitions) (domain.DefinitionReport, error)) (*uiv1.DefinitionReport, error) {
	if s.cfg.Definitions == nil {
		return nil, toConnectError(errNoDefinitions)
	}
	r, err := read(s.cfg.Definitions)
	if err != nil {
		return nil, toConnectError(err)
	}
	return &uiv1.DefinitionReport{
		Dir:    r.Dir,
		Kinds:  commonproto.Map(r.Kinds, definitionKindReportToProto),
		Unused: commonproto.Map(r.Unused, definitionErrorToProto),
	}, nil
}

func componentFeaturesToProto(c usecase.ComponentFeatures) *uiv1.ComponentFeatures {
	out := &uiv1.ComponentFeatures{Component: string(c.Component), Features: commonproto.Map(c.Features, featureStatusToProto)}
	if c.Source.Build.Resolved.Commit != "" {
		out.Source = preparedSourceToProto(c.Source)
	}
	return out
}

func featureStatusToProto(f domain.FeatureStatus) *uiv1.FeatureStatus {
	return &uiv1.FeatureStatus{
		Feature:     string(f.Feature),
		State:       string(f.State),
		Candidate:   f.Candidate,
		Description: f.Use.Description,
		NonDefault:  f.Use.NonDefault,
		Missing:     commonproto.Map(f.Missing, missingFactToProto),
	}
}

func missingFactToProto(r domain.ConditionResult) *uiv1.MissingFact {
	return &uiv1.MissingFact{
		Fact:   string(r.Condition.Fact),
		Op:     string(r.Condition.Op),
		Value:  r.Condition.Value,
		State:  r.State.String(),
		Actual: r.ShownActual(),
	}
}

func definitionKindReportToProto(r domain.DefinitionKindReport) *uiv1.DefinitionKindReport {
	return &uiv1.DefinitionKindReport{
		Kind: string(r.Kind),
		Files: commonproto.Map(r.Files, func(f domain.DefinitionFile) *uiv1.DefinitionFile {
			return &uiv1.DefinitionFile{Path: f.Path, Sha256: f.SHA256}
		}),
		Replaced: r.Replaced,
		Added:    r.Added,
		Errors:   commonproto.Map(r.Errors, definitionErrorToProto),
	}
}

func definitionErrorToProto(e domain.DefinitionError) *uiv1.DefinitionError {
	return &uiv1.DefinitionError{Kind: string(e.Kind), File: e.File, Field: e.Field, Reason: e.Reason}
}

// CheckVersionSkew は uiv1connect.FeatureServiceHandler を満たす。
func (s featureService) CheckVersionSkew(ctx context.Context, req *connect.Request[uiv1.CheckVersionSkewRequest]) (*connect.Response[uiv1.CheckVersionSkewResponse], error) {
	if s.cfg.VersionSkews == nil {
		return nil, toConnectError(errNoSkews)
	}
	results, err := s.checkVersionSkew(ctx, req.Msg.GetPlan())
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.CheckVersionSkewResponse{Results: commonproto.Map(results, skewResultToProto)}), nil
}

func (s featureService) checkVersionSkew(ctx context.Context, plan *uiv1.StartPlan) ([]domain.SkewResult, error) {
	if plan == nil {
		return s.cfg.VersionSkews.Started(ctx)
	}
	return s.cfg.VersionSkews.Planned(ctx, pinsFromProto(plan))
}

func skewResultToProto(r domain.SkewResult) *uiv1.VersionSkew {
	return &uiv1.VersionSkew{
		Component:        string(r.Component),
		Reference:        string(r.Reference),
		ComponentVersion: componentVersionToProto(r.ComponentVersion),
		ReferenceVersion: componentVersionToProto(r.ReferenceVersion),
		State:            string(r.State),
		MaxNewer:         int32(r.Limit.MaxNewer),
		MaxOlder:         int32(r.Limit.MaxOlder),
	}
}

func componentVersionToProto(v domain.ComponentVersion) *uiv1.ComponentVersion {
	out := &uiv1.ComponentVersion{UnknownReason: v.Unknown, UnknownDetail: v.UnknownDetail}
	if v.Unknown == "" {
		out.Version = v.Version.String()
	}
	return out
}
