// Package latency は、監査ログから「送信から最後のステップ（binding の POST）までの時間」を求める。
//
// 開始は Deployment の作成の監査イベントの requestReceivedTimestamp、終了はその Deployment の
// Pod の binding の監査イベントのうち最も遅い stageTimestamp
// （docs/experiments/0004-tracing-overhead.md の「送信から binding の POST までの時間」）。
// どちらの時刻も kube-apiserver が付けるので、追跡するプロセスの時計のずれは入らない。
package latency

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Event は監査イベントのうち、この計測に使う項目。
type Event struct {
	Verb        string
	Resource    string
	Subresource string
	Namespace   string
	Name        string
	Code        int
	Received    time.Time
	Stage       time.Time
}

type auditLine struct {
	Stage     string `json:"stage"`
	Verb      string `json:"verb"`
	ObjectRef *struct {
		Resource    string `json:"resource"`
		Subresource string `json:"subresource"`
		Namespace   string `json:"namespace"`
		Name        string `json:"name"`
	} `json:"objectRef"`
	ResponseStatus *struct {
		Code int `json:"code"`
	} `json:"responseStatus"`
	RequestReceivedTimestamp time.Time `json:"requestReceivedTimestamp"`
	StageTimestamp           time.Time `json:"stageTimestamp"`
}

// ParseAudit は監査ログ（JSON Lines）から、ResponseComplete の段階の create のイベントを読む。
func ParseAudit(r io.Reader) ([]Event, error) {
	var out []Event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for n := 1; sc.Scan(); n++ {
		var l auditLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if l.Stage != "ResponseComplete" || l.Verb != "create" || l.ObjectRef == nil {
			continue
		}
		ev := Event{
			Verb:        l.Verb,
			Resource:    l.ObjectRef.Resource,
			Subresource: l.ObjectRef.Subresource,
			Namespace:   l.ObjectRef.Namespace,
			Name:        l.ObjectRef.Name,
			Received:    l.RequestReceivedTimestamp,
			Stage:       l.StageTimestamp,
		}
		if l.ResponseStatus != nil {
			ev.Code = l.ResponseStatus.Code
		}
		out = append(out, ev)
	}
	return out, sc.Err()
}

// TSV の列: verb resource subresource namespace name code requestReceivedTimestamp stageTimestamp
const tsvTime = time.RFC3339Nano

// WriteTSV は、results/ に残す抜き出しの形で書く。
func WriteTSV(w io.Writer, evs []Event) error {
	for _, e := range evs {
		sub := e.Subresource
		if sub == "" {
			sub = "-"
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\n", e.Verb, e.Resource, sub, e.Namespace, e.Name, e.Code,
			e.Received.UTC().Format(tsvTime), e.Stage.UTC().Format(tsvTime)); err != nil {
			return err
		}
	}
	return nil
}

// ReadTSV は WriteTSV で書いたものを読む。
func ReadTSV(r io.Reader) ([]Event, error) {
	var out []Event
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 8 {
			return nil, fmt.Errorf("line %d: %d fields", n, len(f))
		}
		code, err := strconv.Atoi(f[5])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		recv, err := time.Parse(tsvTime, f[6])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		stage, err := time.Parse(tsvTime, f[7])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		sub := f[2]
		if sub == "-" {
			sub = ""
		}
		out = append(out, Event{Verb: f[0], Resource: f[1], Subresource: sub, Namespace: f[3], Name: f[4], Code: code, Received: recv, Stage: stage})
	}
	return out, sc.Err()
}

// Sample は、送信1回の時間。
type Sample struct {
	Name     string
	Start    time.Time
	End      time.Time
	Bindings int
	// Complete は、Deployment の作成と、pods 個の binding がそろったとき true。
	Complete bool
}

// Duration は送信から最後の binding までの時間。Complete でないときは0。
func (s Sample) Duration() time.Duration {
	if !s.Complete {
		return 0
	}
	return s.End.Sub(s.Start)
}

func ok(e Event) bool { return e.Code >= 200 && e.Code < 300 }

// Samples は、送信した Deployment の名前ごとに時間を求める。Pod の名前は
// <Deployment の名前>-<ReplicaSet のハッシュ>-<Pod のサフィックス> なので、
// 名前に「-」を付けた前置きで binding を Deployment に対応させる。
func Samples(evs []Event, namespace string, names []string, pods int) []Sample {
	out := make([]Sample, 0, len(names))
	for _, name := range names {
		s := Sample{Name: name}
		created := false
		for _, e := range evs {
			if e.Namespace != namespace || !ok(e) {
				continue
			}
			switch {
			case e.Resource == "deployments" && e.Subresource == "" && e.Name == name:
				s.Start = e.Received
				created = true
			case e.Resource == "pods" && e.Subresource == "binding" && strings.HasPrefix(e.Name, name+"-"):
				s.Bindings++
				if e.Stage.After(s.End) {
					s.End = e.Stage
				}
			}
		}
		s.Complete = created && s.Bindings == pods
		out = append(out, s)
	}
	return out
}

// Stats は時間の要約。
type Stats struct {
	N      int
	Median time.Duration
	P95    time.Duration
	Min    time.Duration
	Max    time.Duration
}

// Summarize は、Complete の送信の時間から中央値と95パーセンタイルを求める。
// 95パーセンタイルは、小さい順に並べて ceil(0.95 × N) 番目の値。外れ値は除かない。
func Summarize(samples []Sample) Stats {
	var ds []time.Duration
	for _, s := range samples {
		if s.Complete {
			ds = append(ds, s.Duration())
		}
	}
	if len(ds) == 0 {
		return Stats{}
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	n := len(ds)
	st := Stats{N: n, Min: ds[0], Max: ds[n-1]}
	if n%2 == 1 {
		st.Median = ds[n/2]
	} else {
		st.Median = (ds[n/2-1] + ds[n/2]) / 2
	}
	st.P95 = ds[int(math.Ceil(0.95*float64(n)))-1]
	return st
}
