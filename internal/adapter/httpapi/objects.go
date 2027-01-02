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
	// Namespaces は、送信するオブジェクトが置かれる namespace を、送信先と同じ決め方で答える。nil なら、マニフェストに
	// 書いてある namespace のまま使う。
	Namespaces NamespaceResolver
	// Descriptions は、種類の説明をまとめて読む。nil なら DescribeKinds は unimplemented を返す。
	Descriptions KindDescriber
}

// KindDescriber は、オブジェクトの種類の説明をまとめて読む。port.ObjectTypeSource の実装のうち、種類ごとにフィールドの
// ツリーを作らずに説明だけを読めるものが満たす。
type KindDescriber interface {
	// DescribeKinds は、kinds のうち読めた種類の説明を返す。説明のない種類の値は空の文字にする。読めなかった種類は
	// map に入れない。読めなかった種類があるときは、読めた種類の map と一緒に、理由をまとめたエラーも返す。
	DescribeKinds(ctx context.Context, kinds []domain.GroupVersionKind) (map[domain.GroupVersionKind]string, error)
}

// NamespaceResolver は、オブジェクトを送信すると置かれる namespace を答える。省いたときの補い方と、種類が namespace を
// 持つかは送信先が知っているので、送信先の実装が満たす。
type NamespaceResolver interface {
	// ResolveNamespace は、obj が置かれる namespace を返す。namespace のない種類なら空を返す。kube-apiserver に
	// 聞けなければ（クラスタが動いていないなど）domain.ErrNotReady を返す。
	ResolveNamespace(ctx context.Context, obj domain.Object) (string, error)
}

// withNamespace は、obj の namespace を、送信すると置かれるものにして返す。namespaces が nil なら obj のまま返す。
func withNamespace(ctx context.Context, namespaces NamespaceResolver, obj domain.Object) (domain.Object, error) {
	if namespaces == nil {
		return obj, nil
	}
	ns, err := namespaces.ResolveNamespace(ctx, obj)
	if err != nil {
		return domain.Object{}, fmt.Errorf("decide the namespace: %w", err)
	}
	obj.Namespace = ns
	return obj, nil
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
	// descriptions は、種類の説明をまとめて読む。nil なら DescribeKinds は unimplemented。
	descriptions KindDescriber
	// namespaces は、記録の起点と応答の namespace を、送信した先にそろえる。nil ならマニフェストのまま。
	namespaces NamespaceResolver
	recording  Recording
	// submissions は、送信の順番と、送信に失敗したときの記録の後始末。
	submissions *submissions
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

// DescribeKinds は uiv1connect.ObjectServiceHandler を満たす。一部の種類だけ読めなかったときは、読めた種類の説明と理由を返す。
func (o objectService) DescribeKinds(ctx context.Context, _ *connect.Request[uiv1.DescribeKindsRequest]) (*connect.Response[uiv1.DescribeKindsResponse], error) {
	if o.descriptions == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this object type source cannot describe kinds"))
	}
	kinds, err := o.types.ListKinds(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	described, err := o.descriptions.DescribeKinds(ctx, kinds)
	if err != nil && len(described) == 0 {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(describedKindsToProto(kinds, described, err)), nil
}

// describedKindsToProto は、読めた種類の説明 described を、kinds の順に並べる。unread は、読めなかった種類があるときの理由。
func describedKindsToProto(kinds []domain.GroupVersionKind, described map[domain.GroupVersionKind]string, unread error) *uiv1.DescribeKindsResponse {
	res := &uiv1.DescribeKindsResponse{}
	for _, k := range kinds {
		if text, ok := described[k]; ok {
			res.Descriptions = append(res.Descriptions, &uiv1.KindDescription{Kind: objectKindToProto(k), Description: text})
		}
	}
	if unread != nil {
		res.UnreadReason = unread.Error()
	}
	return res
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
	// 起点の namespace が送信した先と違うと、関係する処理を見つけられない（usecase の relevance.go は名前と namespace の
	// 両方で比べる）。記録を始める前に決めて、起点、送信、応答で同じものを使う。
	if obj, err = withNamespace(ctx, o.namespaces, obj); err != nil {
		return nil, toConnectError(err)
	}
	done, err := o.submissions.wait(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	defer done()
	// デフォルトでは、記録を始められなければ送信しない。without_recording なら記録を始めずに送信する
	// （docs/decisions/0020-submit-when-recording-fails.md）。
	var (
		evicted []string
		started domain.TraceID
	)
	if !req.Msg.GetWithoutRecording() {
		if err := o.submissions.settle(ctx); err != nil {
			return nil, err
		}
		// 記録を始めるなら、その直前に、空きが足りないコンポーネントで古いスナップショットを消す（docs/decisions/0033-capture-space.md）。
		if evicted, err = evictBeforeRecording(ctx, o.recording, o.space, req.Msg.GetEvictCaptures(), goal); err != nil {
			return nil, toConnectError(err)
		}
		if started, err = startRecordingFor(ctx, o.recording, obj, op); err != nil {
			return nil, withEvicted(recordingStartError(err), evicted)
		}
	}
	// 記録を始めたトレースか、記録の途中のトレースをゴールに足す。送信に失敗しても、トレースはゴールに残す
	// （docs/decisions/0031-goal-store.md の「トレースをゴールに結ぶ」）。
	if err := addCurrentTrace(ctx, o.recording, o.goals, goal); err != nil {
		return nil, withEvicted(o.submissions.abandon(ctx, started, err), evicted) // まだ送っていない。
	}
	res, err := o.submitter.Submit(ctx, obj, op)
	if err != nil {
		return nil, withEvicted(o.submissions.fail(ctx, started, err), evicted)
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
