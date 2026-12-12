package kubernetes

import (
	"context"
	"fmt"
	"sort"

	"k8s.io/client-go/discovery"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// TypeSource は port.ObjectTypeSource の実装。
type TypeSource struct {
	conn *connection
	docs openAPIDocuments
}

var _ port.ObjectTypeSource = (*TypeSource)(nil)

// NewTypeSource は TypeSource を返す。作るだけではクラスタに接続しない。
func NewTypeSource(cfg Config) (*TypeSource, error) {
	conn, err := newConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &TypeSource{conn: conn}, nil
}

// ListKinds は port.ObjectTypeSource を満たす。応答しない拡張 API サーバーの group は飛ばし、
// 応答した group の種類を返す。group、version、kind の順に並べる。
func (s *TypeSource) ListKinds(context.Context) ([]domain.GroupVersionKind, error) {
	cl, err := s.conn.clients()
	if err != nil {
		return nil, err
	}
	_, lists, err := cl.discovery.ServerGroupsAndResources()
	if err != nil && !discovery.IsGroupDiscoveryFailedError(err) {
		return nil, fmt.Errorf("kubernetes: discover resources: %w", err)
	}
	seen := map[domain.GroupVersionKind]bool{}
	var kinds []domain.GroupVersionKind
	for _, list := range lists {
		gv, err := parseGroupVersion(list.GroupVersion)
		if err != nil {
			return nil, err
		}
		for _, r := range list.APIResources {
			if !isCreatable(r) {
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
	cl, err := s.conn.clients()
	if err != nil {
		return domain.FieldSchema{}, err
	}
	if _, err := lookupResource(cl.discovery, gvk); err != nil {
		return domain.FieldSchema{}, err
	}
	return s.schema(ctx, cl, gvk)
}

func (s *TypeSource) schema(ctx context.Context, cl *clients, gvk domain.GroupVersionKind) (domain.FieldSchema, error) {
	doc, err := s.docs.get(ctx, cl.discovery.RESTClient(), groupVersion(gvk))
	if err != nil {
		return domain.FieldSchema{}, err
	}
	name, err := doc.kindSchema(gvk)
	if err != nil {
		return domain.FieldSchema{}, err
	}
	return doc.fieldTree(name), nil
}

// Template は port.ObjectTypeSource を満たす。
func (s *TypeSource) Template(ctx context.Context, gvk domain.GroupVersionKind) ([]byte, error) {
	cl, err := s.conn.clients()
	if err != nil {
		return nil, err
	}
	res, err := lookupResource(cl.discovery, gvk)
	if err != nil {
		return nil, err
	}
	if t, ok := examples[gvk]; ok {
		return []byte(t), nil
	}
	sch, err := s.schema(ctx, cl, gvk)
	if err != nil {
		return nil, err
	}
	return template(gvk, sch, res.namespaced)
}
