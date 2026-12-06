package units

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/helpparse"
)

func TestBuildDeduplicatesAcrossComponents(t *testing.T) {
	comps := []ComponentFlags{
		{Component: "a", Flags: []helpparse.Flag{{Name: "x", Usage: "Same text."}, {Name: "y", Usage: "Other.Options are:\nkube:A=true|false"}, {Name: "z", Usage: ""}}},
		{Component: "b", Flags: []helpparse.Flag{{Name: "x", Usage: "Same text."}}},
	}
	us := Build(comps)
	if len(us) != 2 {
		t.Fatalf("got %d units", len(us))
	}
	if strings.Join(us[0].Flags, ",") != "a --x,b --x" {
		t.Errorf("flags = %v", us[0].Flags)
	}
	if us[1].Text != "Other.Options are:" || us[1].Tail != "\nkube:A=true|false" {
		t.Errorf("unit 1 = %+v", us[1])
	}
	if us[0].ID != ID("Same text.") {
		t.Errorf("id = %s", us[0].ID)
	}
}

func TestBatches(t *testing.T) {
	us := []Unit{{ID: "1", Text: strings.Repeat("a", 40)}, {ID: "2", Text: strings.Repeat("a", 40)}, {ID: "3", Text: strings.Repeat("a", 40)}, {ID: "4", Text: strings.Repeat("a", 200)}, {ID: "5", Text: "a"}}
	bs := Batches(us, 100, 2)
	var got []string
	for _, b := range bs {
		var ids []string
		for _, u := range b {
			ids = append(ids, u.ID)
		}
		got = append(got, strings.Join(ids, ""))
	}
	// 文字数の上限（100）と件数の上限（2）のどちらかを超える前に区切る。上限より長い1件は、それだけで1つのまとまりにする。
	if strings.Join(got, "|") != "12|3|4|5" {
		t.Errorf("batches = %v", got)
	}
}
