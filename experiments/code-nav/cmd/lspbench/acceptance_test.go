package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"kaidoku-dev/experiments/code-nav/internal/query"
)

// TestGoplsAnswersAcceptanceQueries は、要件の受入条件の次の行を、Kubernetes のソースで確かめる。
//   - ソースコードの閲覧と周辺情報の受入条件「コンポーネントのソースコードを一覧から開く」
//     （定義へのジャンプ、実装への移動、呼び出し元の一覧の表示）
//   - データの追跡とソースコードリーディングの受入条件「スタックトレースのフレームを選ぶ」
//     （定義へのジャンプ、interface から実装の一覧への移動、行番号がソースの行と一致する）
//
// gopls と Kubernetes の作業ツリーが要るので、KAIDOKU_K8S に作業ツリーを渡したときだけ動く。
// gopls は PATH から探す（env.sh の環境で動かす）。
//
//	KAIDOKU_K8S=~/src/kaidoku/kubernetes-v1.36.0 ./with-env.sh go test -C <このディレクトリ> ./cmd/lspbench -run Acceptance -v
func TestGoplsAnswersAcceptanceQueries(t *testing.T) {
	root := os.Getenv("KAIDOKU_K8S")
	if root == "" {
		t.Skip("KAIDOKU_K8S is not set")
	}
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		t.Skip("gopls is not in PATH")
	}
	queries := filepath.Join("..", "..", "queries.json")
	if q := os.Getenv("KAIDOKU_QUERIES"); q != "" {
		queries = q
	}
	res, err := run(config{
		gopls: gopls, root: root, queries: queries, repeat: 1,
		goos: "linux", tags: "selinux,notest", waitDiag: false, timeout: 20 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	defs, err := query.Load(queries)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]query.Query{}
	for _, d := range defs {
		byName[d.Name] = d
	}
	answers := map[string][]string{}
	for _, q := range res.Queries {
		answers[q.Name] = q.Answers
	}
	for _, q := range res.Queries {
		if q.Error != "" {
			t.Errorf("%s: %s", q.Name, q.Error)
			continue
		}
		switch q.Kind {
		case query.KindDefinition, query.KindImplementation, query.KindReferences:
			// 期待する答えをすべて含む（余分に出るのはテストの偽の実装など、本当の実装）。
			if len(q.Check.Missing) > 0 {
				t.Errorf("%s: missing %v", q.Name, q.Check.Missing)
			}
		case query.KindIncomingCalls:
			// 呼び出し元の一覧から、期待する呼び出し元にたどり着ける。syncHandler を経由した
			// processNextWorkItem は gopls の incomingCalls には出ないので、答えに出る代入の行（via）から
			// syncHandler の References（followUp）をたどって着けることを確かめる（0006 の記録）。
			ok, why := query.Reachable(byName[q.Name], q.Answers, answers)
			if !ok {
				t.Errorf("%s: %s", q.Name, why)
			}
			if len(q.Check.Missing) > 0 {
				t.Logf("%s: %v is reached through %v and %s", q.Name, q.Check.Missing, byName[q.Name].Via, byName[q.Name].FollowUp)
			}
		}
	}
}
