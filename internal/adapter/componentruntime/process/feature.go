package process

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// StartCandidates は、定義 def の引数で起動する候補を返す。条件は、引数の起動オプションがすべて --help にあること。
func StartCandidates(def domain.ComponentDefinition) domain.FeatureCandidates {
	flags := argFlags(def.Args)
	when := []domain.Condition{isPresent(domain.FactGoVersion)}
	for _, f := range flags {
		when = append(when, isPresent(domain.NewFactKey(domain.FactFlag, f)))
	}
	return onlyCandidate(domain.FeatureStart, "definition-args",
		domain.FeatureUse{Description: fmt.Sprintf("定義に書いた %d 個の起動オプションを渡します。「合わせて起動」では、バイナリが受け取らないものを外してから渡します。", len(flags))}, when...)
}

// ReadyCandidates は、定義 def の URL で準備を確かめる候補を返す。どの URL が答えるかは、起動して試すまで分からない
// （0036 の案C）ので、条件はビルドしてあることと、待ち受けるポートの起動オプションがあることだけにする。その起動オプションが
// なくても、別のポートの予備の URL があれば使える。
func ReadyCandidates(def domain.ComponentDefinition) domain.FeatureCandidates {
	if def.ReadyURL == "" {
		return domain.FeatureCandidates{Feature: domain.FeatureReady, NotApplicable: true}
	}
	use := domain.FeatureUse{Description: def.ReadyURL + " に聞きます。"}
	if len(def.ReadyFallbackURLs) > 0 {
		use.Description += "404 か 403 を返すか、接続を拒否したら、続けて " + strings.Join(def.ReadyFallbackURLs, "、") + " に聞きます。"
	}
	built := isPresent(domain.FactGoVersion)
	const securePort = "--secure-port"
	if !slices.Contains(argFlags(def.Args), securePort) {
		return onlyCandidate(domain.FeatureReady, "http-get", use, built)
	}
	secure := domain.NewFactKey(domain.FactFlag, securePort)
	out := onlyCandidate(domain.FeatureReady, "http-get", use, built, isPresent(secure))
	if others := urlsOnOtherPorts(def.ReadyURL, def.ReadyFallbackURLs); len(others) > 0 {
		out.Candidates = append(out.Candidates, domain.Candidate[domain.FeatureUse]{
			ID:   "http-get-other-port",
			When: []domain.Condition{built, {Fact: secure, Op: domain.OpAbsent}},
			Value: domain.FeatureUse{Description: fmt.Sprintf("このバージョンには %s がなく、%s では待ち受けないので、%s に聞きます。",
				securePort, def.ReadyURL, strings.Join(others, "、"))},
		})
	}
	return out
}

func onlyCandidate(f domain.Feature, id string, use domain.FeatureUse, when ...domain.Condition) domain.FeatureCandidates {
	return domain.FeatureCandidates{Feature: f, Candidates: []domain.Candidate[domain.FeatureUse]{{ID: id, When: when, Value: use}}}
}

func isPresent(k domain.FactKey) domain.Condition {
	return domain.Condition{Fact: k, Op: domain.OpPresent}
}

// argFlags は、起動の引数のひな形 args にある起動オプションの名前（先頭の -- を含む）を、重ならないように返す。
func argFlags(args []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if strings.HasPrefix(name, "--") && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// urlsOnOtherPorts は、urls のうち、ready と違うポートのものを返す。
func urlsOnOtherPorts(ready string, urls []string) []string {
	port := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		return u.Port()
	}
	var out []string
	for _, u := range urls {
		if port(u) != port(ready) {
			out = append(out, u)
		}
	}
	return out
}
