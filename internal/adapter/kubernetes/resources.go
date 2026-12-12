package kubernetes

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

// resource は、種類を提供するリソース。
type resource struct {
	gvr        schema.GroupVersionResource
	namespaced bool
}

func groupVersion(gvk domain.GroupVersionKind) string {
	return gvk.APIVersion()
}

// isCreatable は、サブリソースでなく、create できるリソースかを返す。
func isCreatable(r metav1.APIResource) bool {
	return !strings.Contains(r.Name, "/") && slices.Contains(r.Verbs, "create")
}

// lookupResource は、種類を提供するリソースを discovery で引く。group と version がない、またはその版に
// その種類がなければ domain.ErrNotFound を返す。
func lookupResource(dc discovery.DiscoveryInterface, gvk domain.GroupVersionKind) (resource, error) {
	list, err := dc.ServerResourcesForGroupVersion(groupVersion(gvk))
	if apierrors.IsNotFound(err) {
		return resource{}, fmt.Errorf("kubernetes: %s: %w", gvk.APIVersion(), domain.ErrNotFound)
	}
	if err != nil {
		return resource{}, fmt.Errorf("kubernetes: discover %s: %w", gvk.APIVersion(), err)
	}
	for _, r := range list.APIResources {
		if r.Kind == gvk.Kind && isCreatable(r) {
			return resource{
				gvr:        schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: r.Name},
				namespaced: r.Namespaced,
			}, nil
		}
	}
	return resource{}, fmt.Errorf("kubernetes: kind %s in %s: %w", gvk.Kind, gvk.APIVersion(), domain.ErrNotFound)
}

func parseGroupVersion(gv string) (schema.GroupVersion, error) {
	v, err := schema.ParseGroupVersion(gv)
	if err != nil {
		return schema.GroupVersion{}, fmt.Errorf("kubernetes: discovery returned group version %q: %w", gv, err)
	}
	return v, nil
}
