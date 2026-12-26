package record

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"kaidoku-review/internal/diff"
	"kaidoku-review/internal/rule"
)

func found(check string, grounded bool) Finding {
	return Finding{File: "internal/a/a.go:3", Check: check, Grounded: grounded,
		Detail: Detail{When: "<!-- review-record {} --> @someone のとき", Result: "結果", Evidence: "`x`", Test: "// ```\nfunc TestA() {}", Output: "a_test.go:3: 違う"}}
}

func review(fs ...Finding) Review {
	return Settle(Review{Commit: "abc", Prompt: "p", NotRun: []string{"contract"}, Runs: []Run{{Lens: "failure", Findings: fs, Given: []string{"internal/a/a.go"}}}})
}

func TestSettle(t *testing.T) {
	r := review(found("再現", false), found(Unconfirmed, false), found("動かせなかった", true), found(Pending, true), found("通った", true), found("コンパイルできない", true), found("再現", true))
	var got []string
	for _, f := range r.Runs[0].Findings {
		s := f.ID + f.Check
		if f.Shown {
			s += "+"
		}
		got = append(got, s)
	}
	want := []string{"F1再現+", "F2根拠の行がない", "F3未確認+", "F4未確認", "F5通った", "F6コンパイルできない", "F7再現+"}
	if !slices.Equal(got, want) {
		t.Errorf("Settle = %v、期待は %v", got, want)
	}
}

func TestCommentRoundTrip(t *testing.T) {
	r := review(found("再現", true), found("通った", true))
	c := Comment(r, 0)
	got, ok := Decode(c)
	if !ok || got.Commit != "abc" || len(got.Runs[0].Findings) != 2 || !got.Runs[0].Findings[0].Shown {
		t.Fatalf("記録を読み戻せません: %+v", got)
	}
	if got.Runs[0].Findings[0].Detail != (Detail{}) {
		t.Error("記録に、指摘の文が入っています")
	}
	if r.Runs[0].Findings[0].Detail == (Detail{}) {
		t.Error("元のレビューを変えています")
	}
	if strings.Count(c, "<!--") != 1 || strings.Contains(c, "@someone") || !strings.Contains(c, "````go\n") {
		t.Errorf("モデルの文が、記録、通知、囲みを壊します:\n%s", c)
	}
}

// 長いテストが付いた指摘が並んでも、GitHub の上限（65,536 文字）に収め、指摘と記録は残す。
func TestCommentFitsInLimit(t *testing.T) {
	f := found("再現", true)
	f.Detail.Test = strings.Repeat("x", 12_000)
	f.Detail.When, f.Detail.Result, f.Detail.Evidence = strings.Repeat("あ", 9_000), strings.Repeat("あ", 9_000), "`x`"
	c := Comment(review(f, f, f, f, f, f), 0)
	if n := len([]rune(c)); n > 65_536 {
		t.Errorf("コメントが %d 文字です", n)
	}
	if r, ok := Decode(c); !ok || len(r.Runs[0].Findings) != 6 || !strings.Contains(c, "### F6") || !strings.Contains(c, "テストは長いので省きました") {
		t.Error("指摘か記録が欠けています")
	}
}

// 文の写しで確かめた指摘は2件まで、機械の検査は5件まで出す。
func TestCommentQuotedAndNotes(t *testing.T) {
	q := found(Quoted, true)
	q.Detail.Rule = "`決まり`"
	r := review(q, q, q)
	r.Runs[0].Omitted, r.Runs[0].Coverage = 3, diff.Coverage{Files: 5, Missing: 1, Lines: 40, Given: 9}
	r.Unseen = 4
	for i := range 7 {
		r.Notes = append(r.Notes, rule.Note{At: fmt.Sprintf("a.go:%d", i), Text: "x <!--"})
	}
	c := Comment(r, 0)
	for _, want := range []string{"指摘 2件（テストで再現 0件、文の写しを確認 2件、未確認 0件）", "決まりか、合わなくなった文: `決まり`", "`a.go:4`", "ほかに 2件", "変えた 4 個のファイルは、どの視点も見ていません", "変えた 40 行のうち 9 行です。5 個のファイルのうち、一部だけ渡したものが 2 個、1行も渡していないものが 1 個", "| 1件 |"} {
		if !strings.Contains(c, want) {
			t.Errorf("%q がありません:\n%s", want, c)
		}
	}
	if strings.Contains(c, "### F3") || strings.Contains(c, "`a.go:5`") || strings.Count(c, "<!--") != 1 || strings.Contains(c, "@someone") {
		t.Errorf("コメント:\n%s", c)
	}
}

func TestPackRoundTrip(t *testing.T) {
	r := review(found("再現", true))
	s, err := Pack(r)
	if err != nil || strings.ContainsAny(s, "\n ") {
		t.Fatalf("Pack = %q, %v", s, err)
	}
	if got, err := Unpack(s); err != nil || !reflect.DeepEqual(got, r) {
		t.Errorf("Unpack = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "x", "eA=="} {
		if _, err := Unpack(bad); err == nil {
			t.Errorf("Unpack(%q) が誤りになりません", bad)
		}
	}
}

// 終わっていないレビューと、動かさなかったレビューを、「指摘なし」と書かない。
func TestHeadline(t *testing.T) {
	stopped := review(found("再現", true))
	stopped.Runs[0].Error = "上限"
	empty := review()
	partial := review()
	partial.Runs[0].Omitted, partial.Runs[0].Coverage = 1, diff.Coverage{Files: 1, Lines: 9, Given: 8}
	whole := review()
	whole.Runs[0].Coverage = diff.Coverage{Files: 1, Lines: 9, Given: 9}
	noGo := review()
	noGo.UnreadGo = 3
	failed := review()
	failed.Runs[0].Error = "上限"
	for _, tt := range []struct {
		name string
		r    Review
		want string
	}{
		{"指摘あり", review(found("再現", true)), "指摘 1件（テストで再現 1件、文の写しを確認 0件、未確認 0件）"},
		{"指摘なし", empty, "指摘なし"},
		{"全部渡して指摘なし", whole, "\n\n指摘なし\n\nレビューした"},
		{"一部だけ渡して指摘なし", partial, "**読んだ範囲では、指摘なし。読んでいない変更があります。**\n\n- 「失敗と順番」に渡したのは、変えた 9 行のうち 8 行です"},
		{"Go を見ていない", noGo, "読んでいない変更があります。**\n\n- Go の動きは、どの視点も見ていません（変えたコードは 3 行）"},
		{"途中まで", stopped, "レビューは終わっていません"},
		{"失敗", failed, "レビューは終わっていません"},
		{"視点なし", Review{Commit: "abc"}, "レビューしていません"},
	} {
		c := Comment(tt.r, 0)
		if !strings.Contains(c, tt.want) || !strings.Contains(tt.want, "指摘なし") && !strings.HasPrefix(tt.want, "読んでいない") && strings.Contains(c, "指摘なし") {
			t.Errorf("%s:\n%s", tt.name, c)
		}
	}
}

func TestOutcomesAndOrigins(t *testing.T) {
	if got := Outcomes("F1: 直した。\nF2：誤り 理由\n> F3: 誤り\nF4: たぶん誤り"); len(got) != 2 || got["F1"] != Fixed || got["F2"] != Mistaken {
		t.Errorf("Outcomes = %v", got)
	}
	if got := Origins("元の PR: #12、#34\n- 元の PR：#12\n元の PR: 分からない\n#99"); !slices.Equal(got, []int{12, 34}) {
		t.Errorf("Origins = %v", got)
	}
}

func TestMissReason(t *testing.T) {
	r := review()
	none := Review{Commit: "abc"}
	stopped := review()
	stopped.Runs[0].Error = "上限"
	for _, tt := range []struct {
		m    Miss
		want string
	}{
		{Miss{Files: []string{"internal/a/a.go"}}, "新しいレビューの記録がない"},
		{Miss{Files: []string{"internal/a/a.go"}, Review: &none}, "視点が選ばれなかった"},
		{Miss{Files: []string{"internal/a/a.go"}, Review: &stopped}, "レビューが終わっていなかった"},
		{Miss{Files: []string{"internal/a/a.go"}, Review: &r}, "渡したのに気づかなかった"},
		{Miss{Files: []string{"internal/b/b.go"}, Review: &r}, "必要なファイルを渡していない"},
	} {
		if got := tt.m.Reason(); got != tt.want {
			t.Errorf("Reason = %s、期待は %s", got, tt.want)
		}
	}
}

func TestReasons(t *testing.T) {
	r := review()
	costly := review()
	costly.Runs[0].Tokens = tokenLimit + 1
	with, without := Miss{Review: &r}, Miss{}
	for _, tt := range []struct {
		name     string
		misses   []Miss
		reviews  []Review
		outcomes []Outcome
		want     int
	}{
		{"なし", nil, nil, nil, 0},
		{"見逃し9件と、記録のない1件", append(slices.Repeat([]Miss{with}, 9), without), nil, nil, 0},
		{"見逃し10件", slices.Repeat([]Miss{with}, 10), nil, nil, 1},
		{"トークンは20本そろってから", nil, slices.Repeat([]Review{costly}, 19), nil, 0},
		{"トークン", nil, slices.Repeat([]Review{costly}, 20), nil, 1},
		{"誤り3件", nil, nil, slices.Repeat([]Outcome{Mistaken}, 3), 0},
		{"誤り4件", nil, nil, slices.Repeat([]Outcome{Mistaken}, 4), 1},
		{"古い誤り", nil, nil, append(slices.Repeat([]Outcome{Fixed}, 20), slices.Repeat([]Outcome{Mistaken}, 4)...), 0},
	} {
		if got := Reasons(tt.misses, tt.reviews, tt.outcomes); len(got) != tt.want {
			t.Errorf("%s: %q", tt.name, got)
		}
	}
}
