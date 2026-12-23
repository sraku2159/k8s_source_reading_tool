package kubernetes

import (
	_ "embed"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// templatesYAML は、組み込みのテンプレート（api/catalog/v1/objecttemplate.proto の ObjectTemplateCatalog を YAML で書いたもの）。
//
//go:embed templates.yaml
var templatesYAML []byte

// Template は、OpenAPI の必須の項目だけから作ったマニフェストでは作成できない種類の、送信のテンプレート。
type Template struct {
	// Name はテンプレートの名前。
	Name string
	// Kind は種類の名前。
	Kind string
	// APIVersions は、このテンプレートを使う apiVersion。
	APIVersions []string
	// Manifest は、マニフェストの YAML から apiVersion と kind を除いたもの。
	Manifest string
}

// TemplateKind は、送信のテンプレートを外から足す・置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。
func TemplateKind() definitions.Kind[Template] {
	return definitions.Kind[Template]{
		Name:     "object-templates",
		Builtin:  Templates,
		Parse:    LoadTemplates,
		ID:       func(t Template) string { return t.Name },
		Validate: validateTemplates,
	}
}

// Templates は、組み込みのテンプレート（templates.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのは
// プログラムの誤りなので（テストで確かめる）、そのときは panic する。
func Templates() []Template {
	ts, err := LoadTemplates(templatesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in object templates (templates.yaml): %v", err))
	}
	return ts
}

// LoadTemplates は、ObjectTemplateCatalog を YAML か JSON（protojson）で書いたファイルの中身を、テンプレートに直す。知らない項目は
// 誤りにする。中身は validateTemplates で検証する。
func LoadTemplates(b []byte) ([]Template, error) {
	var c catalogv1.ObjectTemplateCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("object templates: %w", err)
	}
	out := make([]Template, len(c.GetTemplates()))
	for i, p := range c.GetTemplates() {
		out[i] = Template{Name: p.GetName(), Kind: p.GetKind(), APIVersions: slices.Clone(p.GetApiVersions()), Manifest: p.GetManifest()}
	}
	return out, nil
}

// validateTemplates は、テンプレートごとの項目と、名前、種類と apiVersion の組が重ならないことを確かめる。
func validateTemplates(ts []Template) error {
	names := map[string]bool{}
	owners := map[domain.GroupVersionKind]string{}
	for i, t := range ts {
		if t.Name == "" || names[t.Name] {
			return fmt.Errorf("templates[%d]: name %q is empty or used twice: %w", i, t.Name, domain.ErrInvalidArgument)
		}
		names[t.Name] = true
		gvks, err := t.kinds()
		if err != nil {
			return fmt.Errorf("templates[%d] %q: %w", i, t.Name, err)
		}
		if err := t.checkManifest(); err != nil {
			return fmt.Errorf("templates[%d] %q: %w", i, t.Name, err)
		}
		for _, gvk := range gvks {
			if owner, dup := owners[gvk]; dup {
				return fmt.Errorf("templates[%d] %q: %s %s is already in %q: %w", i, t.Name, gvk.APIVersion(), gvk.Kind, owner, domain.ErrInvalidArgument)
			}
			owners[gvk] = t.Name
		}
	}
	return nil
}

// kinds は、t を使う種類を、APIVersions の順に返す。
func (t Template) kinds() ([]domain.GroupVersionKind, error) {
	if t.Kind == "" || len(t.APIVersions) == 0 {
		return nil, fmt.Errorf("kind and apiVersions are required: %w", domain.ErrInvalidArgument)
	}
	out := make([]domain.GroupVersionKind, len(t.APIVersions))
	for i, v := range t.APIVersions {
		gv, err := schema.ParseGroupVersion(v)
		if err != nil || gv.Version == "" {
			return nil, fmt.Errorf("apiVersions[%d] %q is not group/version or version: %w", i, v, domain.ErrInvalidArgument)
		}
		out[i] = domain.GroupVersionKind{Group: gv.Group, Version: gv.Version, Kind: t.Kind}
	}
	return out, nil
}

// checkManifest は、Manifest が YAML のオブジェクトで、種類を決める項目を持たないことを確かめる。
func (t Template) checkManifest() error {
	var m map[string]any
	if err := yaml.UnmarshalStrict([]byte(t.Manifest), &m); err != nil {
		return fmt.Errorf("manifest: %w: %w", domain.ErrInvalidArgument, err)
	}
	if len(m) == 0 {
		return fmt.Errorf("manifest is empty: %w", domain.ErrInvalidArgument)
	}
	for _, key := range []string{"apiVersion", "kind"} {
		if _, ok := m[key]; ok {
			return fmt.Errorf("manifest has %s, which apiVersions and kind decide: %w", key, domain.ErrInvalidArgument)
		}
	}
	return nil
}

// manifestFor は、templates のうち種類 gvk のテンプレートから作ったマニフェストを返す。なければ ok が false。
func manifestFor(templates []Template, gvk domain.GroupVersionKind) (manifest []byte, ok bool) {
	for _, t := range templates {
		if t.Kind == gvk.Kind && slices.Contains(t.APIVersions, gvk.APIVersion()) {
			return fmt.Appendf(nil, "apiVersion: %s\nkind: %s\n%s", gvk.APIVersion(), gvk.Kind, t.Manifest), true
		}
	}
	return nil, false
}
