package fake_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunGoalStore(t, func(t *testing.T) contract.GoalStoreFixture {
		s := fake.New()
		return contract.GoalStoreFixture{
			Store: s,
			Clock: func(now time.Time) { s.Now = func() time.Time { return now } },
		}
	})
}
