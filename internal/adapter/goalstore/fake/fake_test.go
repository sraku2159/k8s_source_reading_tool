package fake_test

import (
	"errors"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/goalstore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunGoalStore(t, func(t *testing.T) contract.GoalStoreFixture {
		s := fake.New()
		return contract.GoalStoreFixture{
			Store: s,
			Clock: func(now time.Time) { s.Now = func() time.Time { return now } },
			Break: func(_ *testing.T, id domain.GoalID) { s.Break(id, errors.New("broken")) },
		}
	})
}
