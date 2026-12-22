// Package discovery は、port.FactSource の、動いているクラスタの kube-apiserver に、使える API のグループとバージョンを
// discovery で聞く実装。どのコンポーネントについて聞いても、同じクラスタの答えになる。
package discovery

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "discovery"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

// Source は port.FactSource の実装。
type Source struct {
	conn *kubeclient.Connection
}

var _ port.FactSource = Source{}

// New は Source を返す。作るだけではクラスタに接続しない。
func New(cfg Config) (Source, error) {
	conn, err := kubeclient.NewConnection(cfg)
	if err != nil {
		return Source{}, err
	}
	return Source{conn: conn}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind { return []domain.FactKind{domain.FactAPI} }

// Facts は port.FactSource を満たす。グループとバージョンごとに1回ずつ聞く。404 は「なかった」、ほかの誤りの答え
// （応答しない拡張 API サーバーの 503 など）は、その事実だけを「分からなかった」にする。途中でつながらなくなったら、
// 残りは聞かずに「分からなかった」にする。
func (s Source) Facts(ctx context.Context, _ domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	cl, err := s.conn.Clients()
	if err != nil {
		return domain.Facts{}, fmt.Errorf("api facts: %w", err)
	}
	var out domain.Facts
	answered := false // kube-apiserver が1回でも答えたか
	for i, k := range keys {
		_, groupVersion := k.Split()
		path, err := discoveryPath(groupVersion)
		if err != nil {
			out.SetUnknown(k, err.Error())
			continue
		}
		resources, err := resourcesAt(ctx, cl.Discovery.RESTClient(), path)
		var status apierrors.APIStatus
		switch {
		case err == nil:
			out.Set(k, strings.Join(resources, " "))
		case apierrors.IsNotFound(err):
			out.SetAbsent(k)
		case errors.As(err, &status):
			out.SetUnknown(k, fmt.Sprintf("discover %s: %v", groupVersion, err))
		case !answered:
			return domain.Facts{}, fmt.Errorf("api facts: discover %s: %w", groupVersion, err)
		default:
			for _, rest := range keys[i:] {
				out.SetUnknown(rest, fmt.Sprintf("discover %s: %v", groupVersion, err))
			}
			return out, ctx.Err()
		}
		answered = true
	}
	return out, nil
}

// versionName は、API のバージョンの名前（例: v1、v1beta1）。
var versionName = regexp.MustCompile(`^v[0-9]+((alpha|beta)[0-9]+)?$`)

// discoveryPath は、グループとバージョン（例: apps/v1、core は v1）の discovery のパスを返す。バージョンのない名前（例: apps）
// を「なかった」にしないように、名前の形を先に確かめる。
func discoveryPath(groupVersion string) (string, error) {
	group, version, hasGroup := strings.Cut(groupVersion, "/")
	switch {
	case versionName.MatchString(groupVersion):
		return "/api/" + groupVersion, nil
	case hasGroup && group != "" && versionName.MatchString(version):
		return "/apis/" + groupVersion, nil
	default:
		return "", fmt.Errorf("%q is not an API group and version (group/version, or v1)", groupVersion)
	}
}

// resourcesAt は、discovery の path が返すリソースの名前を、サブリソースを除いて名前の順に返す。
//
// client-go の ServerResourcesForGroupVersion は使わない。v1 の 404 を空の一覧にしてしまい（discovery のない
// Kubernetes v1.0 と見分けられない）、ctx も受け取らないため。
func resourcesAt(ctx context.Context, client rest.Interface, path string) ([]string, error) {
	var list metav1.APIResourceList
	if err := client.Get().MaxRetries(0).AbsPath(path).Do(ctx).Into(&list); err != nil {
		return nil, err
	}
	var names []string
	for _, r := range list.APIResources {
		if !strings.Contains(r.Name, "/") {
			names = append(names, r.Name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
