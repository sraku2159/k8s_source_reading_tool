package httpapi

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// StartPreviews は、起動すると何が起きるかの見込みを返す（usecase.StartPreviewer が満たす、#842）。
type StartPreviews interface {
	Preview(ctx context.Context, pins domain.SourcePins) (usecase.StartPreview, error)
}

var _ StartPreviews = (*usecase.StartPreviewer)(nil)

var errNoStartPreviews = fmt.Errorf("the start preview is not configured: %w", domain.ErrNotReady)

// PreviewStart は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) PreviewStart(ctx context.Context, req *connect.Request[uiv1.PreviewStartRequest]) (*connect.Response[uiv1.PreviewStartResponse], error) {
	if s.cluster.StartPreviews == nil {
		return nil, toConnectError(errNoStartPreviews)
	}
	preview, err := s.cluster.StartPreviews.Preview(ctx, pinsFromProto(req.Msg.GetPlan()))
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.PreviewStartResponse{
		Components: commonproto.Map(preview.Components, componentPreviewToProto),
		Data:       commonproto.Map(preview.Data, dataPreviewToProto),
	}), nil
}

func componentPreviewToProto(c usecase.ComponentPreview) *uiv1.ComponentPreview {
	out := &uiv1.ComponentPreview{
		Component: string(c.Component),
		Planned:   plannedToProto(c.Planned),
		Build:     string(c.Build),
		Reason:    string(c.Reason),
		Running:   c.Running,
		NotLocal:  c.NotLocal,
	}
	if len(c.Settings.Flags) > 0 || len(c.Settings.FeatureGates) > 0 {
		out.Settings = commonproto.SettingsToProto(c.Settings)
	}
	if c.Go != nil {
		out.Go = &uiv1.GoChoice{Version: c.Go.Version, Declared: c.Go.Declared, Reason: c.Go.Reason}
	}
	if c.Previous != nil {
		out.Previous = commonproto.SourceSpecToProto(*c.Previous)
	}
	return out
}

func dataPreviewToProto(d usecase.DataPreview) *uiv1.DataPreview {
	return &uiv1.DataPreview{
		Component:  string(d.Component),
		Incomplete: d.Incomplete,
		Sources: commonproto.Map(d.Sources, func(s usecase.DataSourcePreview) *uiv1.DataSourcePreview {
			return &uiv1.DataSourcePreview{
				Source:       string(s.Source),
				NewestRef:    s.Newest.Ref,
				NewestCommit: s.Newest.Commit,
				Planned:      plannedToProto(s.Planned),
				Order:        string(s.Order),
			}
		}),
	}
}

// plannedToProto は、まだ決まらない参照先の指定なら nil を返す。
func plannedToProto(r domain.PlannedReference) *commonv1.SourceSpec {
	if !r.Known {
		return nil
	}
	return commonproto.SourceSpecToProto(r.Spec)
}
