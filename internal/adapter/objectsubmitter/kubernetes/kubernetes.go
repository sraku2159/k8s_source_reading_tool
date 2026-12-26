// Package kubernetes は、port.ObjectSubmitter を client-go の dynamic client で実装する。作成は POST、更新は PUT、
// 削除は DELETE、patch と apply は PATCH で送る。Audit-ID は送信ごとに作ってリクエストのヘッダーに付け、kube-apiserver が返したヘッダーの
// 値を結果にする。クラスタへの接続は internal/adapter/internal/kubeclient と共有する。
package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "kubernetes"

// FieldManager は、apply で送るときの fieldManager。
const FieldManager = "kaidoku"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

// Submitter は port.ObjectSubmitter の実装。
//
// 作成は POST、更新は PUT、削除は DELETE で、kubectl create、replace、delete と同じリクエストになる。
// 更新は、マニフェストに resourceVersion がなければ条件を付けずに置き換える。kube-apiserver が PUT での作成を
// 許す種類（Lease など）では、対象がなくても更新で作成される。
//
// patch は、kubectl patch のデフォルトと同じ strategic merge patch で送る。CRD のように kube-apiserver が
// strategic merge patch を受け付けない種類（415 Unsupported Media Type。v1.36.0
// staging/src/k8s.io/apiextensions-apiserver/pkg/apiserver/customresource_handler.go:327 と
// staging/src/k8s.io/apiserver/pkg/endpoints/handlers/patch.go:86）では、merge patch で送り直す。
//
// apply は server-side apply（kubectl apply --server-side --force-conflicts と同じ）で送る。fieldManager は
// FieldManager（v1.36.0 staging/src/k8s.io/apimachinery/pkg/apis/meta/v1/validation/validation.go:194 で必須）。
// 作成や更新で書いたフィールドはほかの manager の持ち物になり、値を変えると衝突するので、衝突しても上書きする。
// 対象がなければ作成される（v1.36.0 staging/src/k8s.io/apiserver/pkg/endpoints/handlers/patch.go:674）。
type Submitter struct {
	conn *kubeclient.Connection
}

var _ port.ObjectSubmitter = (*Submitter)(nil)

// NewSubmitter は Submitter を返す。作るだけではクラスタに接続しない。
func NewSubmitter(cfg Config) (*Submitter, error) {
	conn, err := kubeclient.NewConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &Submitter{conn: conn}, nil
}

// Submit は port.ObjectSubmitter を満たす。
func (s *Submitter) Submit(ctx context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	cl, err := s.conn.Clients()
	if err != nil {
		return domain.SubmitResult{}, rejectedError{err}
	}
	return submit(ctx, cl, obj, op)
}

// ResolveNamespace は、obj を Submit で送ると置かれる namespace を返す。マニフェストと obj のどちらにもなければ default、
// namespace のない種類なら空。Submit と同じ toUnstructured で決めるので、送信した先と食い違わない。
//
// 種類を discovery で引くので、kube-apiserver が動いている必要がある。kubeconfig がないか、つながらなければ
// domain.ErrNotReady を返す。
func (s *Submitter) ResolveNamespace(_ context.Context, obj domain.Object) (string, error) {
	cl, err := s.conn.Clients()
	if err != nil {
		return "", notReady(err)
	}
	res, err := kubeclient.LookupResource(cl.Discovery, obj.GVK)
	if err != nil {
		return "", notReady(err)
	}
	u, err := toUnstructured(obj, res.Namespaced)
	if err != nil {
		return "", err
	}
	return u.GetNamespace(), nil
}

// notReady は、err がクラスタの動いていないことを表すなら（kubeconfig がないか、kube-apiserver が接続を断った）、
// domain.ErrNotReady で包む。ほかのエラーはそのまま返す。
func notReady(err error) error {
	if errors.Is(err, fs.ErrNotExist) || utilnet.IsConnectionRefused(err) {
		return fmt.Errorf("%w: %w", domain.ErrNotReady, err)
	}
	return err
}

func submit(ctx context.Context, cl *kubeclient.Clients, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	res, err := kubeclient.LookupResource(cl.Discovery, obj.GVK)
	if err != nil {
		return domain.SubmitResult{}, rejectedError{err} // まだ送っていない。
	}
	u, err := toUnstructured(obj, res.Namespaced)
	if err != nil {
		return domain.SubmitResult{}, err
	}
	var client dynamic.ResourceInterface = cl.Dynamic.Resource(res.GVR)
	if res.Namespaced {
		client = cl.Dynamic.Resource(res.GVR).Namespace(u.GetNamespace())
	}

	ctx, audit := kubeclient.WithAuditID(ctx)
	var out *unstructured.Unstructured
	switch op {
	case domain.OperationCreate:
		out, err = client.Create(ctx, u, metav1.CreateOptions{})
	case domain.OperationUpdate:
		out, err = client.Update(ctx, u, metav1.UpdateOptions{})
	case domain.OperationDelete:
		err = client.Delete(ctx, u.GetName(), metav1.DeleteOptions{})
	case domain.OperationPatch:
		out, err = patch(ctx, client, u)
	case domain.OperationApply:
		out, err = apply(ctx, client, u)
	default:
		return domain.SubmitResult{}, fmt.Errorf("kubernetes: operation %q: %w", op, domain.ErrInvalidArgument)
	}
	if err != nil {
		return domain.SubmitResult{}, fmt.Errorf("kubernetes: %s %s %s: %w", op, obj.GVK.Kind, u.GetName(), markRejected(kubeclient.MapError(err)))
	}
	result := domain.SubmitResult{AuditID: audit.ID()}
	if out != nil {
		result.UID = string(out.GetUID())
		result.ResourceVersion = out.GetResourceVersion()
	}
	return result, nil
}

// rejectedError は、まだ送っていないか、kube-apiserver が受け付けなかったことが確かなエラー。Rejected で、時間切れなどの、作られたかどうかが
// 分からないエラーと見分けられる。
type rejectedError struct{ error }

func (e rejectedError) Unwrap() error { return e.error }

// Rejected は、オブジェクトが作られて（変わって）いないことが確かなら true を返す。
func (rejectedError) Rejected() bool { return true }

// markRejected は、kube-apiserver が受け付けなかったことが確かなら、err を rejectedError で包む。確かなのは、4xx の応答
// （権限がない、admission で断られた、更新が衝突したなど）と、接続を断られて届いていないとき。応答が 408 と 429 のときと、
// 5xx、時間切れ、つながりが切れたときは、確かではないのでそのまま返す。
func markRejected(err error) error {
	if utilnet.IsConnectionRefused(err) {
		return rejectedError{err}
	}
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return err
	}
	switch code := status.Status().Code; {
	case code == http.StatusRequestTimeout, code == http.StatusTooManyRequests, code < 400, code >= 500:
		return err
	}
	return rejectedError{err}
}

// patch は u を strategic merge patch で送り、kube-apiserver が受け付けなければ merge patch で送り直す。
func patch(ctx context.Context, client dynamic.ResourceInterface, u *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	body, err := u.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("encode patch: %w: %w", domain.ErrInvalidArgument, err)
	}
	out, err := client.Patch(ctx, u.GetName(), types.StrategicMergePatchType, body, metav1.PatchOptions{})
	if apierrors.IsUnsupportedMediaType(err) {
		return client.Patch(ctx, u.GetName(), types.MergePatchType, body, metav1.PatchOptions{})
	}
	return out, err
}

// apply は u を server-side apply で送る。衝突しても上書きする。
func apply(ctx context.Context, client dynamic.ResourceInterface, u *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	return client.Apply(ctx, u.GetName(), u, metav1.ApplyOptions{FieldManager: FieldManager, Force: true})
}

// toUnstructured は、マニフェスト（YAML か JSON）を送信する形にする。マニフェストにない apiVersion、kind、
// metadata.name、metadata.namespace は obj から埋め、あって obj と食い違えば domain.ErrInvalidArgument を返す。
// namespace のない種類では namespace を空にする。
func toUnstructured(obj domain.Object, namespaced bool) (*unstructured.Unstructured, error) {
	content := map[string]any{}
	if len(obj.Manifest) > 0 {
		raw, err := yaml.YAMLToJSON(obj.Manifest)
		if err != nil {
			return nil, fmt.Errorf("kubernetes: parse manifest: %w: %w", domain.ErrInvalidArgument, err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("kubernetes: parse manifest: %w: %w", domain.ErrInvalidArgument, err)
		}
		switch m := v.(type) {
		case map[string]any:
			content = m
		case nil:
		default:
			return nil, fmt.Errorf("kubernetes: manifest is not an object: %w", domain.ErrInvalidArgument)
		}
	}
	u := &unstructured.Unstructured{Object: content}

	if err := fill("apiVersion", u.GetAPIVersion(), obj.GVK.APIVersion(), u.SetAPIVersion); err != nil {
		return nil, err
	}
	if err := fill("kind", u.GetKind(), obj.GVK.Kind, u.SetKind); err != nil {
		return nil, err
	}
	if err := fill("metadata.name", u.GetName(), obj.Name, u.SetName); err != nil {
		return nil, err
	}
	if u.GetName() == "" {
		return nil, fmt.Errorf("kubernetes: object has no name: %w", domain.ErrInvalidArgument)
	}
	if !namespaced {
		u.SetNamespace("")
		return u, nil
	}
	if err := fill("metadata.namespace", u.GetNamespace(), obj.Namespace, u.SetNamespace); err != nil {
		return nil, err
	}
	if u.GetNamespace() == "" {
		u.SetNamespace(kubeclient.DefaultNamespace)
	}
	return u, nil
}

// fill は、マニフェストの値 inManifest が空なら want を入れ、どちらも空でなく違えばエラーを返す。
func fill(field, inManifest, want string, set func(string)) error {
	switch {
	case want == "" || inManifest == want:
		return nil
	case inManifest == "":
		set(want)
		return nil
	default:
		return fmt.Errorf("kubernetes: manifest %s %q differs from %q: %w", field, inManifest, want, domain.ErrInvalidArgument)
	}
}
