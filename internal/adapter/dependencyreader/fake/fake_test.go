package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunDependencyReader(t, func(t *testing.T) contract.DependencyReaderFixture {
		dir := t.TempDir()
		if err := fake.Write(dir, map[string]string{"etcd": "3.6.8", "coredns": "1.12.4"}); err != nil {
			t.Fatal(err)
		}
		return contract.DependencyReaderFixture{
			Reader:      fake.Reader{},
			Dir:         dir,
			Name:        "etcd",
			Version:     "3.6.8",
			MissingName: "containerd",
		}
	})
}
