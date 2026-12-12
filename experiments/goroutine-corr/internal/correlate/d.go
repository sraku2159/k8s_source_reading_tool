package correlate

import (
	"time"

	"kaidoku-dev/experiments/goroutine-corr/internal/audit"
)

// AuditTrace は監査ログだけで組み立てた送信1つのトレース（案D）。
type AuditTrace struct {
	Sent Sent
	// RSPosts と PodPosts は、OwnerReferences の UID でたどれた POST の数。
	RSPosts, PodPosts int
	// Covered は kube-controller-manager の要るステップのうち監査ログで見えた数。
	// 受信と処理は監査ログに出ないので、最大で4になる。
	Covered int
	// Latency は Deployment の POST を受けてから、3つ目の Pod の POST の応答を返すまでの時間。
	Latency time.Duration
	// Evidence は関連付けの根拠（値の種類と値）。
	Evidence []Link
}

// CorrelateD は案D（kube-apiserver の監査ログのリクエストとレスポンスの OwnerReferences と UID）で
// 送信ごとの POST をたどる。Delve を使わない。
func CorrelateD(entries []audit.Entry, sent []Sent) []AuditTrace {
	var out []AuditTrace
	for _, s := range sent {
		t := AuditTrace{Sent: s}
		var start time.Time
		for _, e := range entries {
			if e.Verb == "create" && e.Resource == "deployments" && e.RespUID == s.UID {
				start = e.Received
				t.Evidence = append(t.Evidence, Link{Kind: ByAuditID, Value: e.AuditID})
			}
		}
		var rsUIDs []string
		for _, e := range entries {
			if e.Verb == "create" && e.Resource == "replicasets" && e.OwnerUID == s.UID && e.Code < 300 {
				t.RSPosts++
				rsUIDs = append(rsUIDs, e.RespUID)
				t.Evidence = append(t.Evidence, Link{Kind: ByOwnerUID, Value: s.UID})
			}
		}
		var last time.Time
		for _, e := range entries {
			if e.Verb != "create" || e.Resource != "pods" || e.Code >= 300 {
				continue
			}
			for _, r := range rsUIDs {
				if e.OwnerUID == r {
					t.PodPosts++
					t.Evidence = append(t.Evidence, Link{Kind: ByOwnerUID, Value: r})
					if e.Completed.After(last) {
						last = e.Completed
					}
				}
			}
		}
		t.Covered = min(t.RSPosts, RequiredSteps[StepRSPost]) + min(t.PodPosts, RequiredSteps[StepPodPost])
		if !start.IsZero() && t.PodPosts >= 3 {
			t.Latency = last.Sub(start)
		}
		out = append(out, t)
	}
	return out
}
