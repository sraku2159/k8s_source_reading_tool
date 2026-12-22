package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunDiskInventory(t, func(*testing.T) contract.DiskInventoryFixture {
		return contract.DiskInventoryFixture{
			Inventory: fake.New(domain.DiskSpace{Total: 100, Free: 40},
				domain.DiskEntry{Kind: domain.DiskSource, Source: "kubernetes", Commit: "aaa", Bytes: 10},
				domain.DiskEntry{Kind: domain.DiskBuildCache, Source: "kubernetes", Commit: "aaa", Bytes: 20},
				domain.DiskEntry{Kind: domain.DiskSource, Source: "etcd", Commit: "bbb", Bytes: 5},
				domain.DiskEntry{Kind: domain.DiskBuildCache, Source: "etcd", Commit: "bbb"},
				domain.DiskEntry{Kind: domain.DiskTraces, Bytes: 1},
			),
			Versions: []contract.DiskVersion{{Source: "kubernetes", Commit: "aaa", Built: true}, {Source: "etcd", Commit: "bbb"}},
		}
	})
}
