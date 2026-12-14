package archtest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestRecordNumbersAreUnique は、docs/decisions と docs/experiments の記録の番号が、それぞれの中で重ならないことを確かめる。
// 重なったら、後から main に入った方を空いている次の番号に振り直し、それを指している箇所も直す。
func TestRecordNumbersAreUnique(t *testing.T) {
	root := moduleRoot(t)
	for _, dir := range []string{"docs/decisions", "docs/experiments"} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			if !e.IsDir() {
				names = append(names, e.Name())
			}
		}
		for num, ns := range DuplicateRecordNumbers(names) {
			t.Errorf("%s: number %s is used by %v", dir, num, ns)
		}
	}
}

func TestDuplicateRecordNumbers(t *testing.T) {
	got := DuplicateRecordNumbers([]string{
		"README.md",
		"0001-a.md",
		"0002-b.md",
		"0002-c.md",
		"0003-d.txt",
		"0003-e.md",
		"12345-f.md",
		"abcd-g.md",
	})
	want := map[string][]string{"0002": {"0002-b.md", "0002-c.md"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DuplicateRecordNumbers = %v, want %v", got, want)
	}
}
