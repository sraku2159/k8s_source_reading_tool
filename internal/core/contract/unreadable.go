package contract

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// expectUnreadable は、err が、kind の id だけを読めなかったことを表す *domain.UnreadableError かを確かめる。
func expectUnreadable[ID ~string](t *testing.T, err error, kind domain.UnreadableKind, id ID, what string) {
	t.Helper()
	_, items, rest := domain.SplitUnreadable(struct{}{}, err)
	if rest != nil || len(items) != 1 || items[0].Kind != kind || items[0].ID != string(id) || items[0].Err == nil {
		t.Errorf("%s: err = %v, want an UnreadableError only for the %s %s with its reason", what, err, kind, id)
	}
}
