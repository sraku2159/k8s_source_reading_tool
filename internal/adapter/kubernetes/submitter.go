package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// defaultNamespace は、namespace のある種類で Object.Namespace が空のときに使う namespace（kubectl と同じ）。
const defaultNamespace = "default"

// Submitter は port.ObjectSubmitter の実装。
//
// 作成は POST、更新は PUT、削除は DELETE で、kubectl create、replace、delete と同じリクエストになる。
// 更新は、マニフェストに resourceVersion がなければ条件を付けずに置き換える。kube-apiserver が PUT での作成を
// 許す種類（Lease など）では、対象がなくても更新で作成される。
type Submitter struct {
	conn *connection
}

var _ port.ObjectSubmitter = (*Submitter)(nil)

// NewSubmitter は Submitter を返す。作るだけではクラスタに接続しない。
func NewSubmitter(cfg Config) (*Submitter, error) {
	conn, err := newConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &Submitter{conn: conn}, nil
}

// Submit は port.ObjectSubmitter を満たす。
func (s *Submitter) Submit(ctx context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	cl, err := s.conn.clients()
	if err != nil {
		return domain.SubmitResult{}, err
	}
	return submit(ctx, cl, obj, op)
}

func submit(ctx context.Context, cl *clients, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	res, err := lookupResource(cl.discovery, obj.GVK)
	if err != nil {
		return domain.SubmitResult{}, err
	}
	u, err := toUnstructured(obj, res.namespaced)
	if err != nil {
		return domain.SubmitResult{}, err
	}
	var client dynamic.ResourceInterface = cl.dynamic.Resource(res.gvr)
	if res.namespaced {
		client = cl.dynamic.Resource(res.gvr).Namespace(u.GetNamespace())
	}

	ctx, audit := withAuditID(ctx)
	var out *unstructured.Unstructured
	switch op {
	case domain.OperationCreate:
		out, err = client.Create(ctx, u, metav1.CreateOptions{})
	case domain.OperationUpdate:
		out, err = client.Update(ctx, u, metav1.UpdateOptions{})
	case domain.OperationDelete:
		err = client.Delete(ctx, u.GetName(), metav1.DeleteOptions{})
	default:
		return domain.SubmitResult{}, fmt.Errorf("kubernetes: operation %q: %w", op, domain.ErrInvalidArgument)
	}
	if err != nil {
		return domain.SubmitResult{}, fmt.Errorf("kubernetes: %s %s %s: %w", op, obj.GVK.Kind, u.GetName(), mapError(err))
	}
	result := domain.SubmitResult{AuditID: audit.id()}
	if out != nil {
		result.UID = string(out.GetUID())
		result.ResourceVersion = out.GetResourceVersion()
	}
	return result, nil
}

// mapError は、kube-apiserver のエラーを domain のエラーで包む。
func mapError(err error) error {
	switch {
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	case apierrors.IsAlreadyExists(err):
		return fmt.Errorf("%w: %w", domain.ErrAlreadyExists, err)
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return fmt.Errorf("%w: %w", domain.ErrInvalidArgument, err)
	default:
		return err
	}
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
		u.SetNamespace(defaultNamespace)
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
