package uprobe

import (
	"bytes"
	"crypto/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// カーネルがグループとイベントの名前に許す形（英字か _ で始まり、英数字と _ だけ）。
var kernelName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func checkKernelName(t *testing.T, name string) {
	t.Helper()
	group, event, ok := strings.Cut(name, "/")
	if !ok {
		t.Fatalf("%q has no group", name)
	}
	for _, s := range []string{group, event} {
		if !kernelName.MatchString(s) || len(s) > tracefsNameMax {
			t.Errorf("%q in %q is not a name the kernel accepts", s, name)
		}
	}
}

// Issue #360: 4つのコンテナの記録係は、コンテナの中ではどれも同じ PID で動き、番号も1から数える。そのような4つのプロセスが
// 同時に作る名前が、ホスト全体で重ならない。
func TestTracefsNamesDoNotCollideAcrossBoxes(t *testing.T) {
	now := time.Unix(1765600000, 0)
	seen := map[string]int{}
	for box := range 4 {
		owner, err := newTracefsOwner(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		for seq := uint64(1); seq <= 100; seq++ {
			name := tracefsEventName(owner, seq, now)
			checkKernelName(t, name)
			if prev, dup := seen[name]; dup {
				t.Fatalf("boxes %d and %d both make %q", prev, box, name)
			}
			seen[name] = box
		}
	}
}

// 所有者の IDは読んだ乱数で決まり、乱数が違えば名前のグループも違う。同じプロセスの中では番号で重ならない。
func TestTracefsOwner(t *testing.T) {
	a, err := newTracefsOwner(bytes.NewReader([]byte{0, 1, 2, 3, 4, 5, 6, 7}))
	if err != nil || a != "0001020304050607" {
		t.Fatalf("owner = %q, %v", a, err)
	}
	b, _ := newTracefsOwner(bytes.NewReader([]byte{0, 1, 2, 3, 4, 5, 6, 8}))
	now := time.Unix(1765600000, 0)
	if g := func(n string) string { g, _, _ := strings.Cut(n, "/"); return g }; g(tracefsEventName(a, 1, now)) == g(tracefsEventName(b, 1, now)) {
		t.Error("different owners share a group")
	}
	if tracefsEventName(a, 1, now) == tracefsEventName(a, 2, now) {
		t.Error("one owner makes the same name twice")
	}
	if _, err := newTracefsOwner(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Error("owner from 3 bytes = nil error")
	}
	checkKernelName(t, tracefsEventName(tracefsOwner, 1<<63, time.Unix(1<<40, 0)))
}

// 残りとみなすのは、ほかの所有者が tracefsStaleAge より前に作ったものと、前のバージョンの形のものだけ。自分のもの、作った
// ばかりのもの、ほかのツールのものには触らない。
func TestStaleTracefsEvents(t *testing.T) {
	const me, other = "00000000000000aa", "00000000000000bb"
	now := time.Unix(1765600000, 0)
	at := func(owner string, seq uint64, ago time.Duration) string {
		return "p:" + tracefsEventName(owner, seq, now.Add(-ago)) + " /bin/x:0x0000000000001000"
	}
	lines := []string{
		at(me, 1, time.Hour),                                 // 自分のもの: 古くても消さない
		at(other, 1, time.Second),                            // ほかの所有者が作ったばかり: まだ perf event を開く前かもしれない
		at(other, 2, tracefsStaleAge-time.Second),            // 境目の手前
		at(other, 3, tracefsStaleAge),                        // 境目: 消す
		at(other, 4, time.Hour),                              // 古い: 消す
		"p:kaidoku_4194303/p1 /bin/x:0x0000000000001000",     // 前のバージョンの形: 消す
		"p:kaidoku_probecheck/p12 /bin/x:0x0000000000001000", // ほかのツール: 触らない
		"p:kaidoku_00000000000000cc/p1 /bin/x:0x1",           // いまのグループで時刻のないイベント: 触らない
		"p:kaidoku_00000000000000CC/p1_1 /bin/x:0x1",         // 大文字の16進数: 触らない
		"p:kaidoku_4194303/p1_1 /bin/x:0x1",                  // 前のバージョンのグループで形の違うイベント: 触らない
		"p:other/p1 /bin/x:0x1",                              // ほかのグループ: 触らない
		"p:kaidoku_" + other + " /bin/x:0x1",                 // イベントの名前がない: 触らない
		at(other, 5, -time.Hour),                             // 時計がずれて未来の時刻: 消さない
		"",
	}
	want := []string{
		"kaidoku_" + other + "/p3_" + itoa(now.Add(-tracefsStaleAge).Unix()),
		"kaidoku_" + other + "/p4_" + itoa(now.Add(-time.Hour).Unix()),
		"kaidoku_4194303/p1",
	}
	if got := staleTracefsEvents(lines, me, now); !slices.Equal(got, want) {
		t.Errorf("staleTracefsEvents =\n%q\nwant\n%q", got, want)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
