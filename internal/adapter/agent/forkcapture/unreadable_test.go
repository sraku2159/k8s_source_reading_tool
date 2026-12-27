package forkcapture_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 目録が1つ壊れても、ほかのスナップショットはそのまま一覧に出る。壊れたものは、どれがなぜ読めないかを返し、分かる分だけで一覧に
// 入れるので、大きさに数え、開き、消せる。エージェントを起動し直しても同じ。
func TestOneBrokenRecordKeepsTheListWorking(t *testing.T) {
	for name, data := range map[string]string{"empty": "", "broken": "{", "another object": "{}"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			w := newWorld()
			dir := t.TempDir()
			c := newCaptures(t, w, dir)
			taken := take(t, w, c, target, 2)
			kept, broken := taken[0], taken[1]
			record := filepath.Join(dir, string(broken.ID)+".json")
			if err := os.WriteFile(record, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			want := domain.Capture{
				ID: broken.ID, Component: broken.Component, At: broken.At,
				DiskUsage: broken.DiskUsage, Binary: broken.Binary, BinaryDiskUsage: broken.BinaryDiskUsage,
			}

			for _, c := range []interface {
				List(context.Context) ([]domain.Capture, error)
			}{c, newCaptures(t, w, dir)} {
				list, unreadable, err := domain.SplitUnreadable(c.List(ctx))
				if err != nil {
					t.Fatal(err)
				}
				if len(list) != 2 || list[0].ID != kept.ID || list[0].Function != kept.Function {
					t.Fatalf("List = %+v, want %s and what is known of %s", list, kept.ID, broken.ID)
				}
				got := list[1]
				if !got.At.Equal(want.At) {
					t.Errorf("At = %v, want %v", got.At, want.At)
				}
				if got.At = want.At; got != want {
					t.Errorf("the broken one = %+v, want %+v", got, want)
				}
				if len(unreadable) != 1 || unreadable[0].Kind != domain.UnreadableCapture || unreadable[0].ID != string(broken.ID) || unreadable[0].Path != record {
					t.Errorf("unreadable = %+v, want %s", unreadable, record)
				}
			}

			openAndClose(t, c, kept)
			v, err := c.Open(ctx, broken.ID)
			if err != nil {
				t.Fatalf("Open the broken one: %v", err)
			}
			if err := v.Close(ctx); err != nil {
				t.Error(err)
			}
			if err := c.Delete(ctx, broken.ID); err != nil {
				t.Errorf("Delete the broken one: %v", err)
			}
			if list, err := c.List(ctx); err != nil || len(list) != 1 {
				t.Errorf("List after Delete = %+v, %v, want only %s", list, err, kept.ID)
			}
			openAndClose(t, c, kept)
		})
	}
}

// 名前からコンポーネントも時刻も分からない目録と、コアダンプのない目録は、読めないものとしてだけ返す。
func TestBrokenRecordWithoutAnythingToRecover(t *testing.T) {
	w := newWorld()
	dir := t.TempDir()
	c := newCaptures(t, w, dir)
	kept := take(t, w, c, target, 1)[0]
	names := []string{"kube-controller-manager-1-1", "odd"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list, unreadable, err := domain.SplitUnreadable(c.List(t.Context()))
	if err != nil || len(list) != 1 || list[0].ID != kept.ID {
		t.Errorf("List = %+v, %v, want only %s", list, err, kept.ID)
	}
	var got []string
	for _, u := range unreadable {
		got = append(got, u.ID)
	}
	if !slices.Equal(got, names) {
		t.Errorf("unreadable = %v, want %v", got, names)
	}
	if _, err := c.Open(t.Context(), "odd"); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Open = %v, want the reason the record cannot be read", err)
	}
}
