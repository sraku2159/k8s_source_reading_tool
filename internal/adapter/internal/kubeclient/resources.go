package kubeclient

import (
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// DefaultNamespace は、namespace のある種類で namespace の指定がないときに使う namespace（kubectl と同じ）。
const DefaultNamespace = "default"

// Resource は、種類を提供するリソース。
type Resource struct {
	GVR        schema.GroupVersionResource
	Namespaced bool
}

// IsCreatable は、サブリソースでなく、create できるリソースかを返す。
func IsCreatable(r metav1.APIResource) bool {
	return !strings.Contains(r.Name, "/") && slices.Contains(r.Verbs, "create")
}

// LookupResource は、種類を提供するリソースを discovery で引く。group と version がない、またはそのバージョンに
// その種類がなければ domain.ErrNotFound を返す。
func LookupResource(dc discovery.DiscoveryInterface, gvk domain.GroupVersionKind) (Resource, error) {
	list, err := dc.ServerResourcesForGroupVersion(gvk.APIVersion())
	if apierrors.IsNotFound(err) {
		return Resource{}, fmt.Errorf("kubernetes: %s: %w", gvk.APIVersion(), domain.ErrNotFound)
	}
	if err != nil {
		return Resource{}, fmt.Errorf("kubernetes: discover %s: %w", gvk.APIVersion(), err)
	}
	for _, r := range list.APIResources {
		if r.Kind == gvk.Kind && IsCreatable(r) {
			return Resource{
				GVR:        schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: r.Name},
				Namespaced: r.Namespaced,
			}, nil
		}
	}
	return Resource{}, fmt.Errorf("kubernetes: kind %s in %s: %w", gvk.Kind, gvk.APIVersion(), domain.ErrNotFound)
}

// ParseGroupVersion は、discovery が返した group と version の文字列を解く。
func ParseGroupVersion(gv string) (schema.GroupVersion, error) {
	v, err := schema.ParseGroupVersion(gv)
	if err != nil {
		return schema.GroupVersion{}, fmt.Errorf("kubernetes: discovery returned group version %q: %w", gv, err)
	}
	return v, nil
}
