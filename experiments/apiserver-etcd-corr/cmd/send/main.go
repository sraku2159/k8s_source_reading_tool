// send は kube-apiserver に、replicas: 3 の Deployment の送信で起きる書き込みを順に送る。
// kube-controller-manager と kube-scheduler は動かさないので、それらが送る書き込み
// （ReplicaSet の作成、Pod の作成3回、binding の作成3回）を、このプログラムが代わりに送る（模擬）。
//
// 1回の送信ごとに、各書き込みの応答の resourceVersion を JSON Lines で書き出す。
// binding の応答は Status なので、binding のあとに Pod を GET して resourceVersion を記録する。
// この resourceVersion は関連付けの規則の入力ではなく、採点の正解に使う（クライアントの側の観測）。
//
// 使い方: send -server https://127.0.0.1:6443 -token-file <ファイル> -prefix d -warmup 3 -n 30 -parallel 1 -out sent.jsonl
package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Write は1つの書き込みの記録。
type Write struct {
	Round    int       `json:"round"`
	Warmup   bool      `json:"warmup,omitempty"`
	Kind     string    `json:"kind"` // deployment、replicaset、pod、binding
	Name     string    `json:"name"`
	Key      string    `json:"key"` // etcd のキー（期待する値）
	RV       string    `json:"rv"`  // 応答（binding は直後の GET）の resourceVersion
	UID      string    `json:"uid,omitempty"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	HTTPCode int       `json:"code"`
}

type client struct {
	server, token string
	hc            *http.Client
}

func (c *client) do(method, path string, body any) (int, map[string]any, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.server+path, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m, nil
}

func meta(m map[string]any, f string) string {
	md, _ := m["metadata"].(map[string]any)
	s, _ := md[f].(string)
	return s
}

func owner(apiVersion, kind, name, uid string) []any {
	return []any{map[string]any{"apiVersion": apiVersion, "kind": kind, "name": name, "uid": uid, "controller": true}}
}

func podSpec() map[string]any {
	return map[string]any{"containers": []any{map[string]any{"name": "c", "image": "busybox"}}}
}

// round は1回の送信（Deployment、ReplicaSet、Pod 3つ、binding 3つ）を送る。
func (c *client) round(i int, warm bool, prefix string, emit func(Write)) error {
	ns := "default"
	name := fmt.Sprintf("%s-%d", prefix, i)
	labels := map[string]any{"app": name}
	send := func(kind, rname, path, key string, body any) (map[string]any, error) {
		w := Write{Round: i, Warmup: warm, Kind: kind, Name: rname, Key: key, Start: time.Now()}
		code, m, err := c.do("POST", path, body)
		w.End, w.HTTPCode = time.Now(), code
		if err != nil {
			return nil, err
		}
		if code/100 != 2 {
			return nil, fmt.Errorf("%s %s: HTTP %d %v", kind, rname, code, m["message"])
		}
		w.RV, w.UID = meta(m, "resourceVersion"), meta(m, "uid")
		if kind == "binding" { // binding の応答は Status。直後の GET で Pod の resourceVersion を取る
			_, pm, err := c.do("GET", fmt.Sprintf("/api/v1/namespaces/%s/pods/%s", ns, rname), nil)
			if err != nil {
				return nil, err
			}
			w.RV, w.UID = meta(pm, "resourceVersion"), meta(pm, "uid")
		}
		emit(w)
		return m, nil
	}
	dep, err := send("deployment", name, "/apis/apps/v1/namespaces/"+ns+"/deployments",
		"/registry/deployments/"+ns+"/"+name, map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name},
			"spec": map[string]any{"replicas": 3, "selector": map[string]any{"matchLabels": labels},
				"template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": podSpec()}},
		})
	if err != nil {
		return err
	}
	rsName := name + "-rs"
	rs, err := send("replicaset", rsName, "/apis/apps/v1/namespaces/"+ns+"/replicasets",
		"/registry/replicasets/"+ns+"/"+rsName, map[string]any{
			"apiVersion": "apps/v1", "kind": "ReplicaSet",
			"metadata": map[string]any{"name": rsName, "ownerReferences": owner("apps/v1", "Deployment", name, meta(dep, "uid"))},
			"spec": map[string]any{"replicas": 3, "selector": map[string]any{"matchLabels": labels},
				"template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": podSpec()}},
		})
	if err != nil {
		return err
	}
	var pods []string
	for k := 0; k < 3; k++ {
		pn := fmt.Sprintf("%s-%d", rsName, k)
		if _, err := send("pod", pn, "/api/v1/namespaces/"+ns+"/pods", "/registry/pods/"+ns+"/"+pn, map[string]any{
			"apiVersion": "v1", "kind": "Pod",
			"metadata": map[string]any{"name": pn, "labels": labels, "ownerReferences": owner("apps/v1", "ReplicaSet", rsName, meta(rs, "uid"))},
			"spec":     podSpec(),
		}); err != nil {
			return err
		}
		pods = append(pods, pn)
	}
	for _, pn := range pods {
		if _, err := send("binding", pn, "/api/v1/namespaces/"+ns+"/pods/"+pn+"/binding", "/registry/pods/"+ns+"/"+pn, map[string]any{
			"apiVersion": "v1", "kind": "Binding", "metadata": map[string]any{"name": pn},
			"target": map[string]any{"apiVersion": "v1", "kind": "Node", "name": "node-1"},
		}); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	server := flag.String("server", "https://127.0.0.1:6443", "kube-apiserver")
	tokenFile := flag.String("token-file", "", "Bearer トークンのファイル（results/ の外に置く）")
	prefix := flag.String("prefix", "d", "Deployment の名前の先頭")
	warmup := flag.Int("warmup", 3, "慣らしの回数（結果から除く印を付ける）")
	n := flag.Int("n", 30, "測る回数")
	parallel := flag.Int("parallel", 1, "同時に送る数（1 なら1回ずつ順に送る）")
	out := flag.String("out", "sent.jsonl", "記録を書き出すファイル")
	flag.Parse()
	tok, err := os.ReadFile(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	c := &client{server: *server, token: strings.TrimSpace(string(tok)), hc: &http.Client{
		Timeout:   5 * time.Minute,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, // 自己署名の証明書（127.0.0.1 だけ）
	}}
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var mu sync.Mutex
	enc := json.NewEncoder(f)
	emit := func(w Write) { mu.Lock(); defer mu.Unlock(); _ = enc.Encode(w) }
	total := *warmup + *n
	for i := 1; i <= total; i += *parallel {
		var wg sync.WaitGroup
		errs := make(chan error, *parallel)
		for j := i; j < i+*parallel && j <= total; j++ {
			wg.Add(1)
			go func(j int) {
				defer wg.Done()
				if err := c.round(j, j <= *warmup, *prefix, emit); err != nil {
					errs <- err
				}
			}(j)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			log.Fatal(err)
		}
	}
}
