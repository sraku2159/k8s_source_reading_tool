package kubeclient

import (
	"context"
	"net/http"
	"sync"

	"k8s.io/apimachinery/pkg/util/uuid"
)

// headerAuditID は、kube-apiserver が監査のイベントとリクエストを結び付ける ID のヘッダー
// （kubernetes v1.36.0 の staging/src/k8s.io/apiserver/pkg/apis/audit/types.go:38）。
//
// kube-apiserver の WithAuditInit（v1.36.0 の staging/src/k8s.io/apiserver/pkg/endpoints/filters/audit_init.go）は、
// すべてのリクエストの処理の初めに入る（同 pkg/server/config.go:1116 の DefaultBuildHandlerChain）。
//   - audit_init.go:44-50: クライアントが付けた値をそのまま Audit-ID にし、なければ作る。
//   - audit_init.go:59-61: 応答のヘッダーにまだ Audit-ID がなければ、その値を入れる。
//
// 応答のヘッダーの値は、手前の別のサーバー（集約の API サーバーの前の kube-apiserver）が先に入れた値のこともあるので、
// あればそれを結果にする。応答のヘッダーがないとき（audit_init.go:53-55 の、ほかのサーバーへ中継する処理など）は、
// 44-50 行のとおり付けた値がそのまま使われているので、付けた値を結果にする。
const headerAuditID = "Audit-ID"

// AuditSlot は、1回の送信の Audit-ID。sent はリクエストに付けた値、got は応答で返った値。
type AuditSlot struct {
	mu   sync.Mutex
	sent string
	got  string
}

type auditSlotKey struct{}

// WithAuditID は、新しい Audit-ID を作り、それを付けて送る context を返す。
func WithAuditID(ctx context.Context) (context.Context, *AuditSlot) {
	slot := &AuditSlot{sent: string(uuid.NewUUID())}
	return context.WithValue(ctx, auditSlotKey{}, slot), slot
}

// ID は、kube-apiserver が返した Audit-ID を返す。応答のヘッダーになければ、付けた値を返す。
func (s *AuditSlot) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.got != "" {
		return s.got
	}
	return s.sent
}

// wrapAudit は、context に Audit-ID があるリクエストにそのヘッダーを付け、応答のヘッダーの値を記録する
// RoundTripper を返す。
func wrapAudit(rt http.RoundTripper) http.RoundTripper { return auditTransport{rt} }

type auditTransport struct{ next http.RoundTripper }

func (t auditTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	slot, ok := req.Context().Value(auditSlotKey{}).(*AuditSlot)
	if !ok {
		return t.next.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	req.Header.Set(headerAuditID, slot.sent)
	resp, err := t.next.RoundTrip(req)
	if resp != nil {
		if got := resp.Header.Get(headerAuditID); got != "" {
			slot.mu.Lock()
			slot.got = got
			slot.mu.Unlock()
		}
	}
	return resp, err
}
