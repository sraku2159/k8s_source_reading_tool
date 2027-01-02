package httpapi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// ToolSettingsConfig は、ツール全体の設定（ToolSettingsService）に使うもの。
type ToolSettingsConfig struct {
	// Retention は、トレースを残す時間。nil なら failed_precondition を返す。
	Retention RetentionSetting
	// GitHubToken は、GitHub のトークン。nil なら failed_precondition を返す。
	GitHubToken *usecase.AccessToken
	// Numbers は、整数1つで決まる設定。回数を決めずに追跡のオーバーヘッドを測るときの回数にも使う。nil なら、デフォルトを使い、設定の
	// 要求には failed_precondition を返す。
	Numbers *usecase.NumberSettings
}

// RetentionSetting は、トレースを残す時間を見ることと、変えること。*usecase.TraceRetention が満たす。
type RetentionSetting interface {
	Setting() usecase.TraceRetentionSetting
	PreviewAfter(ctx context.Context, after time.Duration) (usecase.TraceRetentionPreview, error)
	ChangeAfter(ctx context.Context, after time.Duration, confirmed []domain.TraceID) (usecase.PruneResult, error)
}

var _ RetentionSetting = (*usecase.TraceRetention)(nil)

// toolSettingsService は ToolSettingsService の実装。
type toolSettingsService struct{ cfg ToolSettingsConfig }

var _ uiv1connect.ToolSettingsServiceHandler = toolSettingsService{}

var (
	errNoRetention      = fmt.Errorf("the trace retention is not configured: %w", domain.ErrNotReady)
	errNoGitHubToken    = fmt.Errorf("the GitHub token is not configured: %w", domain.ErrNotReady)
	errNoNumberSettings = fmt.Errorf("the number settings are not configured: %w", domain.ErrNotReady)
)

// GetToolSettings は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) GetToolSettings(context.Context, *connect.Request[uiv1.GetToolSettingsRequest]) (*connect.Response[uiv1.GetToolSettingsResponse], error) {
	if s.cfg.Retention == nil {
		return nil, toConnectError(errNoRetention)
	}
	if s.cfg.GitHubToken == nil {
		return nil, toConnectError(errNoGitHubToken)
	}
	if s.cfg.Numbers == nil {
		return nil, toConnectError(errNoNumberSettings)
	}
	numbers, problem := s.cfg.Numbers.All()
	res := &uiv1.GetToolSettingsResponse{
		TraceRetention: retentionSettingToProto(s.cfg.Retention.Setting()),
		GithubToken:    gitHubTokenToProto(s.cfg.GitHubToken.Status()),
		Numbers:        numberSettingsToProto(numbers),
	}
	if problem != nil {
		res.NumbersProblem = problem.Error()
	}
	return connect.NewResponse(res), nil
}

// PreviewTraceRetention は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) PreviewTraceRetention(ctx context.Context, req *connect.Request[uiv1.PreviewTraceRetentionRequest]) (*connect.Response[uiv1.PreviewTraceRetentionResponse], error) {
	after, err := s.retentionAfter(req.Msg.GetAfter())
	if err != nil {
		return nil, err
	}
	p, err := s.cfg.Retention.PreviewAfter(ctx, after)
	if err != nil {
		return nil, toConnectError(err)
	}
	res := &uiv1.PreviewTraceRetentionResponse{
		After: durationpb.New(p.After), PendingCount: int32(p.Pending), LinkedCount: int32(p.Linked),
		Unreadable: commonproto.Map(p.Unreadable, unreadableToProto),
	}
	for _, t := range p.Expired {
		out, err := traceSummaryToProto(t)
		if err != nil {
			return nil, toConnectError(err)
		}
		res.Expired = append(res.Expired, out)
	}
	return connect.NewResponse(res), nil
}

// SetTraceRetention は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) SetTraceRetention(ctx context.Context, req *connect.Request[uiv1.SetTraceRetentionRequest]) (*connect.Response[uiv1.SetTraceRetentionResponse], error) {
	after, err := s.retentionAfter(req.Msg.GetAfter())
	if err != nil {
		return nil, err
	}
	confirmed := commonproto.Map(req.Msg.GetConfirmedTraceIds(), func(id string) domain.TraceID { return domain.TraceID(id) })
	r, err := s.cfg.Retention.ChangeAfter(ctx, after, confirmed)
	if err != nil {
		return nil, toConnectError(err)
	}
	res := &uiv1.SetTraceRetentionResponse{
		DeletedTraceIds: commonproto.Map(r.Deleted, func(id domain.TraceID) string { return string(id) }),
	}
	for _, id := range slices.Sorted(maps.Keys(r.Failed)) {
		res.Failed = append(res.Failed, &uiv1.FailedTraceDeletion{TraceId: string(id), Error: r.Failed[id].Error()})
	}
	return connect.NewResponse(res), nil
}

// retentionAfter は、要求の時間 d を読む。載っていなければ 0（保存した値をやめる）を返す。載せた 0 は、載せないのと取り違えないように
// 断る。トレースを残す時間を組み立てていなければ failed_precondition を返す。
func (s toolSettingsService) retentionAfter(d *durationpb.Duration) (time.Duration, error) {
	if s.cfg.Retention == nil {
		return 0, toConnectError(errNoRetention)
	}
	if d == nil {
		return 0, nil
	}
	if after := d.AsDuration(); d.IsValid() && after != 0 {
		return after, nil
	}
	return 0, toConnectError(fmt.Errorf("after %v: %w", d, domain.ErrInvalidArgument))
}

var retentionSources = map[usecase.TraceRetentionSource]uiv1.TraceRetentionSource{
	usecase.RetentionFromDefault: uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_DEFAULT,
	usecase.RetentionFromSaved:   uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_SAVED,
	usecase.RetentionFromOption:  uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_OPTION,
	usecase.RetentionUnreadable:  uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_UNREADABLE,
}

func retentionSettingToProto(s usecase.TraceRetentionSetting) *uiv1.TraceRetentionSetting {
	out := &uiv1.TraceRetentionSetting{
		After: durationpb.New(s.After), Source: retentionSources[s.Source], DefaultAfter: durationpb.New(usecase.DefaultTraceRetention),
		Min: durationpb.New(usecase.MinTraceRetention), Max: durationpb.New(usecase.MaxTraceRetention),
	}
	if s.Saved != 0 {
		out.Saved = durationpb.New(s.Saved)
	}
	if s.Problem != nil {
		out.Problem = s.Problem.Error()
	}
	return out
}

// SetGitHubToken は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) SetGitHubToken(_ context.Context, req *connect.Request[uiv1.SetGitHubTokenRequest]) (*connect.Response[uiv1.SetGitHubTokenResponse], error) {
	if s.cfg.GitHubToken == nil {
		return nil, toConnectError(errNoGitHubToken)
	}
	if err := s.cfg.GitHubToken.Set(req.Msg.GetToken()); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.SetGitHubTokenResponse{}), nil
}

// DeleteGitHubToken は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) DeleteGitHubToken(context.Context, *connect.Request[uiv1.DeleteGitHubTokenRequest]) (*connect.Response[uiv1.DeleteGitHubTokenResponse], error) {
	if s.cfg.GitHubToken == nil {
		return nil, toConnectError(errNoGitHubToken)
	}
	if err := s.cfg.GitHubToken.Delete(); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.DeleteGitHubTokenResponse{}), nil
}

// CheckGitHubToken は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) CheckGitHubToken(ctx context.Context, _ *connect.Request[uiv1.CheckGitHubTokenRequest]) (*connect.Response[uiv1.CheckGitHubTokenResponse], error) {
	if s.cfg.GitHubToken == nil {
		return nil, toConnectError(errNoGitHubToken)
	}
	owner, err := s.cfg.GitHubToken.Check(ctx)
	switch {
	case errors.Is(err, usecase.ErrTokenRejected):
		return connect.NewResponse(&uiv1.CheckGitHubTokenResponse{Rejected: true}), nil
	case errors.Is(err, domain.ErrNotReady):
		return nil, toConnectError(err)
	case err != nil:
		return connect.NewResponse(&uiv1.CheckGitHubTokenResponse{Problem: err.Error()}), nil
	}
	return connect.NewResponse(&uiv1.CheckGitHubTokenResponse{Login: owner.Login, Scopes: owner.Scopes}), nil
}

var gitHubTokenSources = map[usecase.AccessTokenSource]uiv1.GitHubTokenSource{
	usecase.TokenMissing:   uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_MISSING,
	usecase.TokenFromSaved: uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_SAVED,
	usecase.TokenFromEnv:   uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_ENV,
}

func gitHubTokenToProto(s usecase.AccessTokenStatus) *uiv1.GitHubTokenSetting {
	out := &uiv1.GitHubTokenSetting{Source: gitHubTokenSources[s.Source]}
	if !s.SavedAt.IsZero() {
		out.SavedAt = timestamppb.New(s.SavedAt)
	}
	if s.Problem != nil {
		out.Problem = s.Problem.Error()
	}
	return out
}

// SetNumberSetting は uiv1connect.ToolSettingsServiceHandler を満たす。
func (s toolSettingsService) SetNumberSetting(_ context.Context, req *connect.Request[uiv1.SetNumberSettingRequest]) (*connect.Response[uiv1.SetNumberSettingResponse], error) {
	if s.cfg.Numbers == nil {
		return nil, toConnectError(errNoNumberSettings)
	}
	id := numberSettingIDs[req.Msg.GetId()]
	set := func() error { return s.cfg.Numbers.Set(id, int(req.Msg.GetValue())) }
	if req.Msg.Value == nil {
		set = func() error { return s.cfg.Numbers.Reset(id) }
	}
	if err := set(); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.SetNumberSettingResponse{}), nil
}

var numberSettingIDs = map[uiv1.NumberSettingId]usecase.NumberSettingID{
	uiv1.NumberSettingId_NUMBER_SETTING_ID_QUIET_PERIOD:     usecase.SettingQuietPeriod,
	uiv1.NumberSettingId_NUMBER_SETTING_ID_MAX_DURATION:     usecase.SettingMaxDuration,
	uiv1.NumberSettingId_NUMBER_SETTING_ID_CAPTURE_BUDGET:   usecase.SettingCaptureBudget,
	uiv1.NumberSettingId_NUMBER_SETTING_ID_CAPTURE_LIMIT:    usecase.SettingCaptureLimit,
	uiv1.NumberSettingId_NUMBER_SETTING_ID_OVERHEAD_RUNS:    usecase.SettingOverheadRuns,
	uiv1.NumberSettingId_NUMBER_SETTING_ID_RELEASE_INTERVAL: usecase.SettingReleaseInterval,
	uiv1.NumberSettingId_NUMBER_SETTING_ID_RESTART_LIMIT:    usecase.SettingRestartLimit,
}

func numberSettingsToProto(all map[usecase.NumberSettingID]usecase.NumberSetting) []*uiv1.NumberSetting {
	out := make([]*uiv1.NumberSetting, 0, len(all))
	for _, id := range slices.Sorted(maps.Keys(numberSettingIDs)) {
		n := all[numberSettingIDs[id]]
		out = append(out, &uiv1.NumberSetting{
			Id: id, Value: int32(n.Value), Saved: n.Saved, DefaultValue: int32(n.Default), Min: int32(n.Min), Max: int32(n.Max),
		})
	}
	return out
}
