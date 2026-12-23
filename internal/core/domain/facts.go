package domain

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// このファイルは、事実の名前の決まりと、事実を集めるときに使う値をまとめる
// （docs/decisions/0036-dynamic-capabilities.md の案B）。事実から候補を選ぶ決まりは candidate.go にある。

// FactKind は、事実の出どころの種類。FactKey の「:」の前の部分。
type FactKind string

const (
	// FactFlag は、--help に出る起動オプション（例: flag:--storage-backend）。値は --help の説明文。非推奨などで --help に
	// 出ない起動オプションは、渡せるものでも「なかった」になる（pflag は MarkDeprecated したものを出さない。例: v1.15.0 の
	// kube-apiserver の --kubelet-port）。引数を外してよいかは FactFlagAccepted で決める。
	FactFlag FactKind = "flag"
	// FactFlagDefault は、起動オプションのデフォルトの値（例: flag-default:--leader-elect-resource-lock）。値は、
	// 文字列を囲む引用符を外したもの。--help にデフォルトが出ない起動オプション（ゼロ値がデフォルト）では空。
	FactFlagDefault FactKind = "flag-default"
	// FactFlagAccepted は、バイナリが受け取る起動オプション（例: flag-accepted:--service-account-issuer）。値は空。--help に
	// 出ない非推奨の起動オプションも「あった」になるので、引数を外してよいかはこれで決める。
	FactFlagAccepted FactKind = "flag-accepted"
	// FactHelp は、定義の環境変数（ComponentDefinition.Env）を渡さずに実行した --help の答え。名前は FactHelpOutput だけ。
	// 環境変数がないと何も答えずに終わるバイナリを見分けるのに使う。起動オプションは FactFlag などで調べる。
	FactHelp FactKind = "help"
	// FactGo は、バイナリをビルドした Go。名前は FactGoVersion だけ。
	FactGo FactKind = "go"
	// FactDWARFType は、バイナリの DWARF にある構造体の型（例: dwarf-type:k8s.io/api/core/v1.Pod）。値は空。vendor の下の
	// パッケージのパスに頭（k8s.io/kubernetes/vendor/）が付くビルドでも、頭を除いた名前にする。
	FactDWARFType FactKind = "dwarf-type"
	// FactDWARFField は、構造体の項目。型と項目の名前を「#」でつなぐ（例: dwarf-field:runtime.g#parentGoid）。Go 1.8 以前の
	// 埋め込みの項目の名前は型のパスの全体で「.」と「/」を含むので、「.」では分けられない。値は項目の型の名前。
	FactDWARFField FactKind = "dwarf-field"
	// FactAPI は、動いているクラスタの API のグループとバージョン（例: api:coordination.k8s.io/v1、api:v1）。値は、
	// 使えるリソースの名前を並べて空白でつないだもの。
	FactAPI FactKind = "api"
	// FactOpenAPI は、動いているクラスタの kube-apiserver が返す OpenAPI の文書（openapi:v3、openapi:v2、/openapi/v2 がない
	// v1.9 以前の openapi:swagger.json）。値は空。
	FactOpenAPI FactKind = "openapi"
	// FactFile は、参照先のソースのファイルかディレクトリ（例: file:server/go.mod）。値はファイルの中身で、ディレクトリでは空。
	FactFile FactKind = "file"
	// FactKube は、参照先のソースから読んだ Kubernetes のバージョン。名前は FactKubeVersion だけ。
	FactKube FactKind = "kube"
	// FactProbes は、観測する箇所の定義を参照先のソースに置けたか。名前は FactProbesPlaced と FactProbesUnplaced だけ。
	FactProbes FactKind = "probes"
)

// FactKubeVersion は、参照先の Kubernetes のバージョン（値の例: 1.36）。Kubernetes でない参照先（etcd）では「なかった」。
const FactKubeVersion FactKey = "kube:version"

const (
	// FactProbesPlaced は、参照先に置けた観測する箇所があること。値は、その ID を空白でつないだもの。
	FactProbesPlaced FactKey = "probes:placed"
	// FactProbesUnplaced は、参照先に置けなかった観測する箇所があること。値は、その ID を空白でつないだもの。
	FactProbesUnplaced FactKey = "probes:unplaced"
)

// FactHelpOutput は、--help の答え。値は、標準出力の後ろに標準エラー出力をつないだもの。終了コードは問わない。
const FactHelpOutput FactKey = "help:output"

// FactGoVersion は、バイナリをビルドした Go のバージョン（値の例: go1.26.2）。
const FactGoVersion FactKey = "go:version"

// NewFactKey は、種類 kind の対象 subject の事実の名前を返す。
func NewFactKey(kind FactKind, subject string) FactKey { return FactKey(string(kind) + ":" + subject) }

// Split は、事実の名前を種類と対象に分ける。「:」がなければ、全体を種類にし、対象を空にする。
func (k FactKey) Split() (FactKind, string) {
	kind, subject, _ := strings.Cut(string(k), ":")
	return FactKind(kind), subject
}

// FactTarget は、事実を集める対象。バージョンの違うコンポーネントを混ぜられるように、コンポーネントごとに
// そのコンポーネントの参照先を持つ。
type FactTarget struct {
	Component ComponentName
	Source    ResolvedSource
}

// CandidateFactKeys は、候補 cands の条件が見る事実の名前を、最初に出てきた順に、重ならないように返す。集める事実を
// 決めるのに使う（調べた名前だけが「なかった」と言えるので、条件に書いた名前を先に決めてから調べる）。
func CandidateFactKeys[T any](cands []Candidate[T]) []FactKey {
	var keys []FactKey
	seen := map[FactKey]bool{}
	for _, c := range cands {
		for _, w := range c.When {
			if !seen[w.Fact] {
				seen[w.Fact] = true
				keys = append(keys, w.Fact)
			}
		}
	}
	return keys
}

// Keys は、調べた事実（あった、なかった、分からなかった）の名前を、名前の順に返す。
func (f Facts) Keys() []FactKey {
	keys := slices.Collect(maps.Keys(f.values))
	keys = slices.AppendSeq(keys, maps.Keys(f.absent))
	keys = slices.AppendSeq(keys, maps.Keys(f.unknown))
	slices.Sort(keys)
	return keys
}

// Merge は、f に g を重ねた新しい Facts を返す。同じ名前の事実は g のものにする。f と g は書き換えない。
func (f Facts) Merge(g Facts) Facts {
	var out Facts
	for _, from := range []Facts{f, g} {
		for _, k := range from.Keys() {
			switch state, detail := from.State(k); state {
			case FactPresent:
				out.Set(k, detail)
			case FactAbsent:
				out.SetAbsent(k)
			case FactUnknown:
				out.setUnknown(k, from.unknown[k])
			}
		}
	}
	return out
}

func (s FactState) String() string {
	switch s {
	case FactNotChecked:
		return "not checked"
	case FactPresent:
		return "present"
	case FactAbsent:
		return "absent"
	case FactUnknown:
		return "unknown"
	default:
		return fmt.Sprintf("FactState(%d)", int(s))
	}
}
