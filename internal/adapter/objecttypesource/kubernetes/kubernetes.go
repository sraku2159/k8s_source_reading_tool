// Package kubernetes は、port.ObjectTypeSource を client-go でクラスタの kube-apiserver に聞いて実装する。
//
//   - 種類の一覧は discovery で取る。サブリソースを除き、create できるリソースの種類を、提供されているすべての
//     バージョンについて並べる。CRD で足した種類も同じように並ぶ。
//   - フィールドのツリーは OpenAPI v3（/openapi/v3）の、その group と version の文書から作る。
//     /openapi/v3 がないクラスタ（v1.23 以前）では /openapi/v2 から、それもないクラスタ（v1.9 以前）では /swagger.json から作る。$ref と allOf をたどり、自分を含む型（CRD の
//     JSONSchemaProps など）は、同じ型が祖先にあればそこで止める（openapi.go）。
//   - テンプレートは、フィールドのツリーの必須のフィールドから作る。Deployment のようにそれでは送れない種類には、
//     定義に書いたテンプレートを使う（templates.go、組み込みは templates.yaml）。
//
// クラスタへの接続は internal/adapter/internal/kubeclient と共有する。
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"k8s.io/client-go/discovery"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "kubernetes"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

// TypeSource は port.ObjectTypeSource の実装。
type TypeSource struct {
	conn *kubeclient.Connection
	docs openAPIDocuments
	// templates は、いまのテンプレートの定義を返す。返した値は書き換えない。
	templates func() []Template
}

var _ port.ObjectTypeSource = (*TypeSource)(nil)

// NewTypeSource は、組み込みのテンプレート（Templates）を使う TypeSource を返す。作るだけではクラスタに接続しない。
func NewTypeSource(cfg Config) (*TypeSource, error) {
	builtin := Templates()
	return NewTypeSourceFrom(cfg, func() []Template { return builtin })
}

// NewTypeSourceFrom は、呼ばれるたびに templates の返すテンプレートを使う TypeSource を返す。外の定義を重ねた、いまの
// テンプレート（definitions.Kind.Current）を渡すのに使う。
func NewTypeSourceFrom(cfg Config, templates func() []Template) (*TypeSource, error) {
	if templates == nil {
		return nil, fmt.Errorf("kubernetes: no templates: %w", domain.ErrInvalidArgument)
	}
	conn, err := kubeclient.NewConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &TypeSource{conn: conn, templates: templates}, nil
}

// ListKinds は port.ObjectTypeSource を満たす。応答しない拡張 API サーバーの group は飛ばし、
// 応答した group の種類を返す。group、version、kind の順に並べる。
func (s *TypeSource) ListKinds(context.Context) ([]domain.GroupVersionKind, error) {
	cl, err := s.conn.Clients()
	if err != nil {
		return nil, err
	}
	_, lists, err := cl.Discovery.ServerGroupsAndResources()
	if err != nil && !discovery.IsGroupDiscoveryFailedError(err) {
		return nil, fmt.Errorf("kubernetes: discover resources: %w", err)
	}
	seen := map[domain.GroupVersionKind]bool{}
	var kinds []domain.GroupVersionKind
	for _, list := range lists {
		gv, err := kubeclient.ParseGroupVersion(list.GroupVersion)
		if err != nil {
			return nil, err
		}
		for _, r := range list.APIResources {
			if !kubeclient.IsCreatable(r) {
				continue
			}
			k := domain.GroupVersionKind{Group: gv.Group, Version: gv.Version, Kind: r.Kind}
			if !seen[k] {
				seen[k] = true
				kinds = append(kinds, k)
			}
		}
	}
	sort.Slice(kinds, func(i, j int) bool {
		a, b := kinds[i], kinds[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.Kind < b.Kind
	})
	return kinds, nil
}

// Schema は port.ObjectTypeSource を満たす。
func (s *TypeSource) Schema(ctx context.Context, gvk domain.GroupVersionKind) (domain.FieldSchema, error) {
	cl, err := s.conn.Clients()
	if err != nil {
		return domain.FieldSchema{}, err
	}
	if _, err := kubeclient.LookupResource(cl.Discovery, gvk); err != nil {
		return domain.FieldSchema{}, err
	}
	return s.schema(ctx, cl, gvk)
}

func (s *TypeSource) schema(ctx context.Context, cl *kubeclient.Clients, gvk domain.GroupVersionKind) (domain.FieldSchema, error) {
	doc, err := s.docs.get(ctx, cl.Discovery.RESTClient(), gvk.APIVersion())
	if err != nil {
		return domain.FieldSchema{}, err
	}
	name, err := doc.kindSchema(gvk)
	if err != nil {
		return domain.FieldSchema{}, err
	}
	return doc.fieldTree(name), nil
}

// DescribeKinds は、kinds の説明を、OpenAPI の型の定義から読む（Schema の根の説明と同じ）。フィールドのツリーは作らない。
// 読めた種類の説明を返し、読めなかった種類があれば、その理由をまとめたエラーも返す（httpapi.KindDescriber）。
func (s *TypeSource) DescribeKinds(ctx context.Context, kinds []domain.GroupVersionKind) (map[domain.GroupVersionKind]string, error) {
	cl, err := s.conn.Clients()
	if err != nil {
		return nil, err
	}
	read, err := s.docs.reader(ctx, cl.Discovery.RESTClient())
	if err != nil {
		return nil, err
	}
	// group と version ごとにまとめ、1つの文書は1回だけ読む。
	byVersion := map[string][]domain.GroupVersionKind{}
	for _, k := range kinds {
		byVersion[k.APIVersion()] = append(byVersion[k.APIVersion()], k)
	}
	described := make(map[domain.GroupVersionKind]string, len(kinds))
	var unread []error
	for _, gv := range slices.Sorted(maps.Keys(byVersion)) {
		doc, err := read(gv)
		if err != nil {
			unread = append(unread, err)
			continue
		}
		for _, k := range byVersion[gv] {
			name, err := doc.kindSchema(k)
			if err != nil {
				unread = append(unread, err)
				continue
			}
			described[k] = doc.Components.Schemas[name].Description
		}
	}
	return described, errors.Join(unread...)
}

// Template は port.ObjectTypeSource を満たす。
func (s *TypeSource) Template(ctx context.Context, gvk domain.GroupVersionKind) ([]byte, error) {
	cl, err := s.conn.Clients()
	if err != nil {
		return nil, err
	}
	res, err := kubeclient.LookupResource(cl.Discovery, gvk)
	if err != nil {
		return nil, err
	}
	if m, ok := manifestFor(s.templates(), gvk); ok {
		return m, nil
	}
	sch, err := s.schema(ctx, cl, gvk)
	if err != nil {
		return nil, err
	}
	return template(gvk, sch, res.Namespaced)
}
