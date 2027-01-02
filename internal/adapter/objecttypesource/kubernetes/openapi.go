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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/rest"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// openAPIRoot は、group と version ごとの OpenAPI v3 の文書の場所を返すパス。
	openAPIRoot = "/openapi/v3"
	// openAPIV2Path は、すべての group と version を1つにまとめた OpenAPI v2 の文書を返すパス。/openapi/v3 がない古い
	// kube-apiserver（v1.22 以前と、OpenAPIV3 がアルファの v1.23）で使う。
	openAPIV2Path = "/openapi/v2"
	// swaggerPath は、/openapi/v2 がない古い kube-apiserver（v1.9 以前）で、同じ OpenAPI v2 の文書を返すパス
	// （https://github.com/kubernetes/kubernetes/blob/v1.9.0/staging/src/k8s.io/apiserver/pkg/server/routes/openapi.go#L35）。
	swaggerPath = "/swagger.json"
	// schemaRefPrefix と schemaRefPrefixV2 は、文書の中の型を指す $ref の前置き（OpenAPI v3 と v2）。
	schemaRefPrefix   = "#/components/schemas/"
	schemaRefPrefixV2 = "#/definitions/"
	// maxSchemaDepth は、フィールドのツリーの階層の数の上限。型の参照の循環とは別に、入れ子の階層が多すぎる CRD を止める。
	maxSchemaDepth = 32
	// maxCachedDocuments は、覚えておく OpenAPI の文書の数の上限。超えたら覚え直す。
	maxCachedDocuments = 128
)

// openAPIDocument は、OpenAPI v3 の文書のうち、型の定義だけ。OpenAPI v2 の文書も、型の定義をこの形に移して使う。
type openAPIDocument struct {
	Components struct {
		Schemas map[string]*openAPISchema `json:"schemas"`
	} `json:"components"`
}

// openAPISchema は、型の定義のうち、フィールドのツリーに使う部分。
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

// get は、group と version（apps/v1、core は v1）の型がある文書を返す。なければ domain.ErrNotFound を返す。クラスタに /openapi/v3 が
// なければ（404）、OpenAPI v2 の文書（fetchDocumentV2）を返す。
// 目次に文書の URL を書かない v1.23（OpenAPIV3 を有効にしたとき）でも同じ。
func (o *openAPIDocuments) get(ctx context.Context, rc rest.Interface, gv string) (*openAPIDocument, error) {
	read, err := o.reader(ctx, rc)
	if err != nil {
		return nil, err
	}
	return read(gv)
}

// documentReader は、group と version の型がある文書を返す。なければ domain.ErrNotFound を返す。
type documentReader func(gv string) (*openAPIDocument, error)

// reader は、OpenAPI v3 の目次を1回だけ読み、目次にある文書を読む関数を返す。複数の group と version の文書を続けて読むときに
// 使うと、目次を1回読むだけで済む。v3 のないクラスタでは、すべての型が入った v2 の文書を1回だけ読み、いつもそれを返す。
func (o *openAPIDocuments) reader(ctx context.Context, rc rest.Interface) (documentReader, error) {
	raw, err := rc.Get().AbsPath(openAPIRoot).Do(ctx).Raw()
	if apierrors.IsNotFound(err) || err == nil && listsPathsOnly(raw) {
		doc, err := fetchDocumentV2(ctx, rc)
		if err != nil {
			return nil, err
		}
		return func(string) (*openAPIDocument, error) { return doc, nil }, nil
	}
	if err != nil {
		return nil, fmt.Errorf("kubernetes: get %s: %w", openAPIRoot, err)
	}
	return func(gv string) (*openAPIDocument, error) {
		rel, err := documentURL(raw, gv)
		if err != nil {
			return nil, err
		}
		return o.document(ctx, rc, gv, rel)
	}, nil
}

// document は、group と version gv の、URL rel の文書を返す。前に読んでいれば、覚えている文書を返す。
func (o *openAPIDocuments) document(ctx context.Context, rc rest.Interface, gv, rel string) (*openAPIDocument, error) {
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

// listsPathsOnly は、OpenAPI v3 の目次 raw が、パスの名前だけを並べた v1.23 の形（{"Paths":["apis/apps/v1"]}）であることを返す。文書の
// URL を持つ形は v1.24 から（https://github.com/kubernetes/kubernetes/blob/v1.23.17/vendor/k8s.io/kube-openapi/pkg/handler3/handler.go#L96-L105）。
func listsPathsOnly(raw []byte) bool {
	var root struct {
		Paths []string `json:"paths"`
	}
	return json.Unmarshal(raw, &root) == nil && root.Paths != nil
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

// fetchDocumentV2 は、OpenAPI v2 の文書を /openapi/v2 から、なければ（404）/swagger.json から読む。すべての group と version の
// 型が入っている。v3 と違って URL に中身のハッシュがなく、CRD を変えたことが分からないので、覚えずに毎回読む。
func fetchDocumentV2(ctx context.Context, rc rest.Interface) (*openAPIDocument, error) {
	path, missing := openAPIV2Path, openAPIRoot
	raw, err := getJSON(ctx, rc, path)
	if apierrors.IsNotFound(err) {
		path, missing = swaggerPath, missing+" or "+openAPIV2Path
		raw, err = getJSON(ctx, rc, path)
	}
	if err != nil {
		return nil, fmt.Errorf("kubernetes: get %s (the cluster has no %s): %w", path, missing, err)
	}
	return parseDocumentV2(path, raw)
}

func getJSON(ctx context.Context, rc rest.Interface, path string) ([]byte, error) {
	return rc.Get().AbsPath(path).SetHeader("Accept", "application/json").Do(ctx).Raw()
}

// parseDocumentV2 は、path から読んだ OpenAPI v2 の文書 raw の型の定義を、OpenAPI v3 の形に移す。
func parseDocumentV2(path string, raw []byte) (*openAPIDocument, error) {
	var v2 struct {
		Definitions map[string]*openAPISchema `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &v2); err != nil {
		return nil, fmt.Errorf("kubernetes: parse %s: %w", path, err)
	}
	doc := &openAPIDocument{}
	doc.Components.Schemas = v2.Definitions
	return doc, nil
}

// refName は、$ref が指す型の名前を返す。
func refName(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, schemaRefPrefix), schemaRefPrefixV2)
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
	return "", fmt.Errorf("kubernetes: OpenAPI has no schema of %s %s: %w", gvk.APIVersion(), gvk.Kind, domain.ErrNotFound)
}

// fieldTree は、型の定義 name からフィールドのツリーを作る。根の型は object にする。
func (d *openAPIDocument) fieldTree(name string) domain.FieldSchema {
	f := d.field("", &openAPISchema{Ref: schemaRefPrefix + name}, false, nil, 0)
	if f.Type == "" {
		f.Type = "object"
	}
	return f
}

// field は、s からフィールドを作る。$ref と、$ref が1つだけの allOf（説明やデフォルト値を付けた参照）をたどる。
// 説明、デフォルト値、選択肢は、参照する側の値を先に使う。同じ型が祖先にあれば、その下は作らない。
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
		next, ok := d.Components.Schemas[refName(ref)]
		if ref == "" || !ok {
			break
		}
		typeName := refName(ref)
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
