package check

import (
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/experiments/doc-translation/units"
)

func TestMixedWords(t *testing.T) {
	us := []units.Unit{
		{ID: "a", Text: "The signer of kubernetes.io/legacy-unknown certificates."},
		{ID: "b", Text: "The signer for kubelet certificates."},
		{ID: "c", Text: "Signers issue certificates. See --client-ca-file."},
	}
	ja := map[string]string{
		"a": "kubernetes.io/legacy-unknown の signer の証明書です。",
		"b": "kubelet の証明書の署名者です。",
		// 識別子の中の語（client-ca-file の file）は数えない。
		"c": "署名者が証明書を発行します。--client-ca-file を見てください。",
	}
	got := MixedWords(us, ja)
	want := []MixedWord{{Word: "signer", Kept: []string{"a"}, Translated: []string{"b", "c"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MixedWords = %+v, want %+v", got, want)
	}
}

func TestMixedWordsIgnoresConsistentWords(t *testing.T) {
	us := []units.Unit{
		{ID: "a", Text: "Path to the apiserver config."},
		{ID: "b", Text: "The apiserver port."},
	}
	ja := map[string]string{
		"a": "apiserver の設定のパスです。",
		"b": "apiserver のポートです。",
	}
	if got := MixedWords(us, ja); len(got) != 0 {
		t.Errorf("MixedWords = %+v, want none", got)
	}
}
