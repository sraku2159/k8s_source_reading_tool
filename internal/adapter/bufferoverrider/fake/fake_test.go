package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/bufferoverrider/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunBufferOverrider(t, func(t *testing.T) contract.BufferOverriderFixture {
		o := fake.New()
		return contract.BufferOverriderFixture{
			Overrider: o,
			Existing:  "nav/nav.go",
			Content:   func(_ *testing.T, path string) ([]byte, bool) { return o.Content(path) },
		}
	})
}
