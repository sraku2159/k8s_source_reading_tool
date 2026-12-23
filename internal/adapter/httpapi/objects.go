package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// ObjectConfig は、オブジェクトの送信（ObjectService）に使うもの。
type ObjectConfig struct {
	// Types は、送信できるオブジェクトの種類、テンプレート、スキーマ。
	Types port.ObjectTypeSource
	// Submitter は、オブジェクトの送信先。
	Submitter port.ObjectSubmitter
}

func (c ObjectConfig) check() error {
	switch {
	case c.Types == nil:
		return errors.New("httpapi: Objects.Types is required")
	case c.Submitter == nil:
		return errors.New("httpapi: Objects.Submitter is required")
	}
	return nil
}

// objectService は ObjectService の実装。種類の一覧、テンプレートとスキーマ、送信を、それぞれのポートに渡す。
type objectService struct {
	types     port.ObjectTypeSource
	submitter port.ObjectSubmitter
	recording Recording
	// goals は、goal_id を添えて送信したとき、記録したトレースを足すゴールの操作。nil なら goal_id を添えると
	// failed_precondition。
	goals GoalTraces
	// space は、evict_captures を添えて送信したとき、記録を始める直前に古いスナップショットを消す。nil なら消さない。
	space CaptureSpace
}

var _ uiv1connect.ObjectServiceHandler = objectService{}

// ListKinds は uiv1connect.ObjectServiceHandler を満たす。
func (o objectService) ListKinds(ctx context.Context, _ *connect.Request[uiv1.ListKindsRequest]) (*connect.Response[uiv1.ListKindsResponse], error) {
	kinds, err := o.types.ListKinds(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListKindsResponse{Kinds: commonproto.Map(kinds, objectKindToProto)}), nil
}

// GetKind は uiv1connect.ObjectServiceHandler を満たす。
func (o objectService) GetKind(ctx context.Context, req *connect.Request[uiv1.GetKindRequest]) (*connect.Response[uiv1.GetKindResponse], error) {
	gvk := objectKindFromProto(req.Msg.GetKind())
	if gvk.Version == "" || gvk.Kind == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("kind: version and kind are required"))
	}
	template, err := o.types.Template(ctx, gvk)
	if err != nil {
		return nil, toConnectError(err)
	}
	schema, err := o.types.Schema(ctx, gvk)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetKindResponse{Template: string(template), Schema: fieldSchemaToProto(schema)}), nil
}

// SubmitObject は uiv1connect.ObjectServiceHandler を満たす。
func (o objectService) SubmitObject(ctx context.Context, req *connect.Request[uiv1.SubmitObjectRequest]) (*connect.Response[uiv1.SubmitObjectResponse], error) {
	op, err := operationFromProto(req.Msg.GetOperation())
	if err != nil {
		return nil, toConnectError(err)
	}
	obj, err := objectFromManifest([]byte(req.Msg.GetManifest()))
	if err != nil {
		return nil, toConnectError(err)
	}
	goal := domain.GoalID(req.Msg.GetGoalId())
	// ゴールを添えたら、記録を始める前に、そのゴールがあるかを確かめる（なければ記録も送信もしない）。
	if err := checkGoal(ctx, o.goals, goal); err != nil {
		return nil, toConnectError(err)
	}
	// デフォルトでは、記録を始められなければ送信しない。without_recording なら記録を始めずに送信する
	// （docs/decisions/0020-submit-when-recording-fails.md）。
	var evicted []string
	if !req.Msg.GetWithoutRecording() {
		// 記録を始めるなら、その直前に、空きが足りないコンポーネントで古いスナップショットを消す（docs/decisions/0033-capture-space.md）。
		if evicted, err = evictBeforeRecording(ctx, o.recording, o.space, req.Msg.GetEvictCaptures(), goal); err != nil {
			return nil, toConnectError(err)
		}
		if err := startRecordingFor(ctx, o.recording, obj, op); err != nil {
			return nil, recordingStartError(err)
		}
	}
	// 記録を始めたトレースか、記録の途中のトレースをゴールに足す（docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。
	if err := addCurrentTrace(ctx, o.recording, o.goals, goal); err != nil {
		return nil, toConnectError(err)
	}
	res, err := o.submitter.Submit(ctx, obj, op)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.SubmitObjectResponse{
		Kind:            objectKindToProto(obj.GVK),
		Namespace:       obj.Namespace,
		Name:            obj.Name,
		Uid:             res.UID,
		ResourceVersion: res.ResourceVersion,
		EvictedCaptures: evicted,
	}), nil
}

func operationFromProto(op string) (domain.Operation, error) {
	switch o := domain.Operation(op); o {
	case domain.OperationCreate, domain.OperationUpdate, domain.OperationDelete, domain.OperationPatch, domain.OperationApply:
		return o, nil
	}
	return "", fmt.Errorf("operation %q: want create, update, delete, patch or apply: %w", op, domain.ErrInvalidArgument)
}

// manifestHeader は、マニフェストのうち送信の宛先を決める部分。
type manifestHeader struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
}

// objectFromManifest は、マニフェスト（YAML か JSON）から、種類、名前、namespace を読んで domain.Object にする。
// apiVersion、kind、metadata.name がなければ domain.ErrInvalidArgument を返す。
func objectFromManifest(manifest []byte) (domain.Object, error) {
	raw, err := yaml.YAMLToJSON(manifest)
	if err != nil {
		return domain.Object{}, fmt.Errorf("manifest: %w: %w", domain.ErrInvalidArgument, err)
	}
	var h manifestHeader
	if err := json.Unmarshal(raw, &h); err != nil {
		return domain.Object{}, fmt.Errorf("manifest: %w: %w", domain.ErrInvalidArgument, err)
	}
	var missing []string
	for field, v := range map[string]string{"apiVersion": h.APIVersion, "kind": h.Kind, "metadata.name": h.Metadata.Name} {
		if v == "" {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return domain.Object{}, fmt.Errorf("manifest: %s required: %w", strings.Join(missing, ", "), domain.ErrInvalidArgument)
	}
	group, version, found := strings.Cut(h.APIVersion, "/")
	if !found {
		group, version = "", h.APIVersion
	}
	return domain.Object{
		GVK:       domain.GroupVersionKind{Group: group, Version: version, Kind: h.Kind},
		Namespace: h.Metadata.Namespace,
		Name:      h.Metadata.Name,
		Manifest:  manifest,
	}, nil
}

func objectKindToProto(g domain.GroupVersionKind) *uiv1.ObjectKind {
	return &uiv1.ObjectKind{Group: g.Group, Version: g.Version, Kind: g.Kind}
}

func objectKindFromProto(k *uiv1.ObjectKind) domain.GroupVersionKind {
	return domain.GroupVersionKind{Group: k.GetGroup(), Version: k.GetVersion(), Kind: k.GetKind()}
}

func fieldSchemaToProto(f domain.FieldSchema) *uiv1.FieldSchema {
	out := &uiv1.FieldSchema{
		Name:        f.Name,
		Type:        f.Type,
		Description: f.Description,
		Enum:        f.Enum,
		Default:     f.Default,
		Required:    f.Required,
		Fields:      commonproto.Map(f.Fields, fieldSchemaToProto),
	}
	if f.Items != nil {
		out.Items = fieldSchemaToProto(*f.Items)
	}
	return out
}
