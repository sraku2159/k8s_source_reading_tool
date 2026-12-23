package derived_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/derived"
)

func TestGetRebuildsOnlyWhenTheDefinitionsChange(t *testing.T) {
	broken := errors.New("empty definition")
	definitions, builds := []string{"a"}, 0
	v, err := derived.New(
		func() []string { return definitions },
		strings.EqualFold,
		func(ds []string) (string, error) {
			builds++
			if slices.Contains(ds, "") {
				return "partial", broken
			}
			return strings.Join(ds, ","), nil
		})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		definitions []string
		want        string
		err         error
		builds      int
	}{
		{[]string{"a"}, "a", nil, 1},
		{[]string{"A"}, "a", nil, 1}, // equal で同じなら作り直さない
		{[]string{"a", "b"}, "a,b", nil, 2},
		{[]string{""}, "", broken, 3},
		{[]string{"a", "b"}, "a,b", nil, 3}, // 作れなかったあとも、前の値が残る
		{nil, "", nil, 4},
	} {
		definitions = c.definitions
		if got, err := v.Get(); got != c.want || !errors.Is(err, c.err) || builds != c.builds {
			t.Errorf("Get with %q = %q, %v after %d builds, want %q, %v after %d", c.definitions, got, err, builds, c.want, c.err, c.builds)
		}
	}
	if _, err := derived.New(func() []string { return nil }, strings.EqualFold, func([]string) (int, error) { return 0, broken }); !errors.Is(err, broken) {
		t.Errorf("New = %v, want %v", err, broken)
	}
}
