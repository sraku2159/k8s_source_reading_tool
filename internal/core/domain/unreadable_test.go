package domain_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestSplitUnreadable(t *testing.T) {
	item := domain.Unreadable{Kind: domain.UnreadableGoal, ID: "goal-2", Err: fmt.Errorf("goal-2: %w", domain.ErrNotFound)}
	partial := fmt.Errorf("list: %w", domain.NewUnreadableError([]domain.Unreadable{item}))
	if errors.Is(partial, domain.ErrNotFound) {
		t.Error("the error of a partial list matches the reason of one item")
	}
	if got, want := partial.Error(), "list: goal-2: not found"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if v, items, err := domain.SplitUnreadable(1, partial); v != 1 || len(items) != 1 || items[0].ID != "goal-2" || err != nil {
		t.Errorf("SplitUnreadable(partial) = %v, %v, %v, want 1, goal-2 and no error", v, items, err)
	}
	for _, other := range []error{nil, domain.ErrNotReady, domain.NewUnreadableError(nil)} {
		if v, items, err := domain.SplitUnreadable(1, other); v != 1 || items != nil || err != other {
			t.Errorf("SplitUnreadable(%v) = %v, %v, %v, want the error as it is", other, v, items, err)
		}
	}
}
