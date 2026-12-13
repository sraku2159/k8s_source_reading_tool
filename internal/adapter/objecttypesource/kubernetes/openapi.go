package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"

	"k8s.io/client-go/rest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// openAPIRoot は、group と version ごとの OpenAPI v3 の文書の場所を返すパス。
	openAPIRoot = "/openapi/v3"
	// schemaRefPrefix は、文書の中の型を指す $ref の前置き。
	schemaRefPrefix = "#/components/schemas/"
	// maxSchemaDepth は、フィールドの木の深さの上限。型の参照の循環とは別に、入れ子の定義が深すぎる CRD を止める。
	maxSchemaDepth = 32
	// maxCachedDocuments は、覚えておく OpenAPI の文書の数の上限。超えたら覚え直す。
	maxCachedDocuments = 128
)

// openAPIDocument は、OpenAPI v3 の文書のうち、型の定義だけ。
type openAPIDocument struct {
	Components struct {
		Schemas map[string]*openAPISchema `json:"schemas"`
	} `json:"components"`
}

// openAPISchema は、型の定義のうち、フィールドの木に使う部分。
type openAPISchema struct {
	Ref         string                    `json:"$ref"`
	AllOf       []*openAPISchema          `json:"allOf"`
	Type        string                    `json:"type"`
	Format      string                    `json:"format"`
	Description string                    `json:"description"`
	Properties  map[string]*openAPISchema `json:"properties"`
	Required    []string                  `json:"required"`
	Items       *openAPISchema            `json:"items"`
	Enum        []json.RawMessage         `json:"enum"`
	Default     json.RawMessage           `json:"default"`
	IntOrString bool                      `json:"x-kubernetes-int-or-string"`
	GVK         []struct {
		Group   string `json:"group"`
		Version string `json:"version"`
		Kind    string `json:"kind"`
	} `json:"x-kubernetes-group-version-kind"`
}

// openAPIDocuments は、取った文書を、文書の URL で覚える。URL は中身のハッシュを含むので
// （/openapi/v3/apis/apps/v1?hash=...）、CRD を変えて中身が変われば別の URL になる。
type openAPIDocuments struct {
	mu   sync.Mutex
	docs map[string]*openAPIDocument
}

// get は、group と version（apps/v1、core は v1）の文書を返す。なければ domain.ErrNotFound を返す。
func (o *openAPIDocuments) get(ctx context.Context, rc rest.Interface, gv string) (*openAPIDocument, error) {
	raw, err := rc.Get().AbsPath(openAPIRoot).Do(ctx).Raw()
	if err != nil {
		return nil, fmt.Errorf("kubernetes: get %s: %w", openAPIRoot, err)
	}
	rel, err := documentURL(raw, gv)
	if err != nil {
		return nil, err
	}
	if doc, ok := o.cached(rel); ok {
		return doc, nil
	}
	doc, err := fetchDocument(ctx, rc, gv, rel)
	if err != nil {
		return nil, err
	}
	o.store(rel, doc)
	return doc, nil
}

// documentURL は、OpenAPI v3 の目次 raw（openAPIRoot の応答）から、group と version gv の文書の URL（サーバーからの
// 相対）を返す。目次になければ domain.ErrNotFound を返す。
func documentURL(raw []byte, gv string) (string, error) {
	var root struct {
		Paths map[string]struct {
			ServerRelativeURL string `json:"serverRelativeURL"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", fmt.Errorf("kubernetes: parse %s: %w", openAPIRoot, err)
	}
	key := "apis/" + gv
	if !strings.Contains(gv, "/") {
		key = "api/" + gv
	}
	p, ok := root.Paths[key]
	if !ok || p.ServerRelativeURL == "" {
		return "", fmt.Errorf("kubernetes: OpenAPI v3 of %s: %w", gv, domain.ErrNotFound)
	}
	return p.ServerRelativeURL, nil
}

// fetchDocument は、group と version gv の文書を、目次にあった URL rel から読む。
func fetchDocument(ctx context.Context, rc rest.Interface, gv, rel string) (*openAPIDocument, error) {
	loc, err := url.Parse(rel)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: OpenAPI v3 of %s: bad URL %q: %w", gv, rel, err)
	}
	req := rc.Get().AbsPath(loc.Path).SetHeader("Accept", "application/json")
	for k, vs := range loc.Query() {
		for _, v := range vs {
			req = req.Param(k, v)
		}
	}
	raw, err := req.Do(ctx).Raw()
	if err != nil {
		return nil, fmt.Errorf("kubernetes: get OpenAPI v3 of %s: %w", gv, err)
	}
	doc := &openAPIDocument{}
	if err := json.Unmarshal(raw, doc); err != nil {
		return nil, fmt.Errorf("kubernetes: parse OpenAPI v3 of %s: %w", gv, err)
	}
	return doc, nil
}

// cached は、URL rel の文書を覚えていれば返す。
func (o *openAPIDocuments) cached(rel string) (*openAPIDocument, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	doc, ok := o.docs[rel]
	return doc, ok
}

// store は、URL rel の文書を覚える。覚えた数が maxCachedDocuments に達していたら、それまでのものを捨てる。
func (o *openAPIDocuments) store(rel string, doc *openAPIDocument) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.docs == nil || len(o.docs) >= maxCachedDocuments {
		o.docs = map[string]*openAPIDocument{}
	}
	o.docs[rel] = doc
}

// kindSchema は、種類の型の定義の名前を返す。なければ domain.ErrNotFound を返す。
func (d *openAPIDocument) kindSchema(gvk domain.GroupVersionKind) (string, error) {
	names := make([]string, 0, len(d.Components.Schemas))
	for n := range d.Components.Schemas {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, g := range d.Components.Schemas[n].GVK {
			if g.Group == gvk.Group && g.Version == gvk.Version && g.Kind == gvk.Kind {
				return n, nil
			}
		}
	}
	return "", fmt.Errorf("kubernetes: OpenAPI v3 has no schema of %s %s: %w", gvk.APIVersion(), gvk.Kind, domain.ErrNotFound)
}

// fieldTree は、型の定義 name からフィールドの木を作る。根の型は object にする。
func (d *openAPIDocument) fieldTree(name string) domain.FieldSchema {
	f := d.field("", &openAPISchema{Ref: schemaRefPrefix + name}, false, nil, 0)
	if f.Type == "" {
		f.Type = "object"
	}
	return f
}

// field は、s からフィールドを作る。$ref と、$ref が1つだけの allOf（説明や既定値を付けた参照）をたどる。
// 説明、既定値、選択肢は、参照する側の値を先に使う。同じ型が祖先にあれば、その下は作らない。
func (d *openAPIDocument) field(name string, s *openAPISchema, required bool, ancestors []string, depth int) domain.FieldSchema {
	f := domain.FieldSchema{Name: name, Required: required}
	target := s
	for {
		if f.Description == "" {
			f.Description = target.Description
		}
		if f.Default == "" {
			f.Default = jsonText(target.Default)
		}
		if len(f.Enum) == 0 {
			for _, e := range target.Enum {
				f.Enum = append(f.Enum, jsonText(e))
			}
		}
		ref := target.Ref
		if ref == "" && len(target.AllOf) == 1 {
			ref = target.AllOf[0].Ref
		}
		next, ok := d.Components.Schemas[strings.TrimPrefix(ref, schemaRefPrefix)]
		if ref == "" || !ok {
			break
		}
		typeName := strings.TrimPrefix(ref, schemaRefPrefix)
		if slices.Contains(ancestors, typeName) {
			// 自分を含む型。型と説明だけを残し、その下は作らない。
			f.Type = schemaType(next)
			return f
		}
		ancestors = append(slices.Clip(ancestors), typeName)
		target = next
	}
	f.Type = schemaType(target)
	if depth >= maxSchemaDepth {
		return f
	}
	props := make([]string, 0, len(target.Properties))
	for p := range target.Properties {
		props = append(props, p)
	}
	sort.Strings(props)
	for _, p := range props {
		f.Fields = append(f.Fields, d.field(p, target.Properties[p], slices.Contains(target.Required, p), ancestors, depth+1))
	}
	if target.Items != nil {
		items := d.field("", target.Items, false, ancestors, depth+1)
		f.Items = &items
	}
	return f
}

// schemaType は、フィールドの型を返す。int-or-string（Service の targetPort など）は "int-or-string" にする。
func schemaType(s *openAPISchema) string {
	switch {
	case s.IntOrString || s.Format == "int-or-string":
		return "int-or-string"
	case s.Type != "":
		return s.Type
	case len(s.Properties) > 0:
		return "object"
	default:
		return ""
	}
}

// jsonText は、JSON の値を文字列にする。文字列はそのまま、それ以外は JSON の表記にする。
func jsonText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}
