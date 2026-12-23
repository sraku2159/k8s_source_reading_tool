// Package discovery は、port.FactSource の、動いているクラスタの kube-apiserver に、使える API のグループとバージョン（discovery）と、
// 返せる OpenAPI の文書の形を聞く実装。どのコンポーネントについて聞いても、同じクラスタの答えになる。
package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
func (s Source) Kinds() []domain.FactKind {
	return []domain.FactKind{domain.FactAPI, domain.FactOpenAPI}
}

// Facts は port.FactSource を満たす。事実ごとに1回ずつ聞く。404 は「なかった」、ほかのエラーの答え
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
		ask, err := question(k)
		if err != nil {
			out.SetUnknown(k, err.Error())
			continue
		}
		value, err := ask(ctx, cl.Discovery.RESTClient())
		var status apierrors.APIStatus
		switch {
		case err == nil:
			out.Set(k, value)
		case apierrors.IsNotFound(err):
			out.SetAbsent(k)
		case errors.As(err, &status):
			out.SetUnknown(k, fmt.Sprintf("ask for %s: %v", k, err))
		case !answered:
			return domain.Facts{}, fmt.Errorf("api facts: ask for %s: %w", k, err)
		default:
			for _, rest := range keys[i:] {
				out.SetUnknown(rest, fmt.Sprintf("ask for %s: %v", k, err))
			}
			return out, ctx.Err()
		}
		answered = true
	}
	return out, nil
}

// openAPIPaths は、OpenAPI の文書の名前（openapi:<名前>）から、kube-apiserver が返すパスへ。
var openAPIPaths = map[string]string{
	"v3": "/openapi/v3",
	"v2": "/openapi/v2",
	// v1.9 以前は、OpenAPI v2 の文書をこのパスだけで返す。
	"swagger.json": "/swagger.json",
}

// question は、事実 k の値を kube-apiserver に聞く関数を返す。k の名前の形が違えば error を返す。
func question(k domain.FactKey) (func(context.Context, rest.Interface) (string, error), error) {
	kind, subject := k.Split()
	if kind == domain.FactOpenAPI {
		path, ok := openAPIPaths[subject]
		if !ok {
			return nil, fmt.Errorf("%q is not an OpenAPI document (v3, v2 or swagger.json)", subject)
		}
		return func(ctx context.Context, client rest.Interface) (string, error) {
			// v2 の文書は数 MB あるので、中身を読まずに、あるかだけを聞く。
			return "", client.Verb(http.MethodHead).MaxRetries(0).AbsPath(path).Do(ctx).Error()
		}, nil
	}
	path, err := discoveryPath(subject)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, client rest.Interface) (string, error) {
		resources, err := resourcesAt(ctx, client, path)
		return strings.Join(resources, " "), err
	}, nil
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
