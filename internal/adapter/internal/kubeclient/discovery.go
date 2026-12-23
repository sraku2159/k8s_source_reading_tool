package kubeclient

import (
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
)

// negotiatedDiscovery は、aggregated discovery（APIGroupDiscoveryList）で一覧を求め、kube-apiserver が 406 を返したときだけ、
// グループとバージョンごとに聞く以前の discovery で求め直すクライアント。
//
// client-go は、受け取れる形式を Accept ヘッダーに並べて1回で聞く。知らない形式が1つでも並んでいると 406 を返す古い kube-apiserver が
// ある（v1.6.0・v1.8.0 で確かめた）。バージョンの番号ではなく応答で見分けるので、406 を返さないクラスタへの問い合わせの数は変わらない。
// 同じ接続先のクラスタが別のバージョンに替わることがあるので、406 だったことは覚えない。
type negotiatedDiscovery struct {
	discovery.DiscoveryInterface
}

// ServerGroupsAndResources は discovery.ServerResourcesInterface を満たす。
func (d negotiatedDiscovery) ServerGroupsAndResources() ([]*metav1.APIGroup, []*metav1.APIResourceList, error) {
	groups, lists, err := d.DiscoveryInterface.ServerGroupsAndResources()
	if apierrors.IsNotAcceptable(err) {
		return d.WithLegacy().ServerGroupsAndResources()
	}
	return groups, lists, err
}

// ServerPreferredResources は discovery.ServerResourcesInterface を満たす。
func (d negotiatedDiscovery) ServerPreferredResources() ([]*metav1.APIResourceList, error) {
	lists, err := d.DiscoveryInterface.ServerPreferredResources()
	if apierrors.IsNotAcceptable(err) {
		return d.WithLegacy().ServerPreferredResources()
	}
	return lists, err
}
