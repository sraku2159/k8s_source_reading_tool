// Package audit は kube-apiserver の監査ログ（JSON Lines）のうち、この実験で使う項目を読む。
// Issue #3 のブランチ issue-3-goroutine の experiments/goroutine-corr/internal/audit を写し、
// サブリソースと、リクエストの metadata.uid（Binding では Pod の UID）を読む項目を足した。
package audit

import (
	"bufio"
	"encoding/json"
	"io"
	"time"
)

// Entry は ResponseComplete の段階の監査イベント1つ。
type Entry struct {
	AuditID     string
	Verb        string
	UserAgent   string
	Resource    string
	Subresource string
	Namespace   string
	Name        string
	Code        int
	// Received は requestReceivedTimestamp、Completed は stageTimestamp（マイクロ秒まで）。
	Received  time.Time
	Completed time.Time
	OwnerUID  string // requestObject の ownerReferences[0].uid
	ReqUID    string // requestObject の metadata.uid（Binding では Pod の UID）
	Target    string // requestObject の target.name（Binding の Node）
	RespName  string // responseObject の metadata.name
	RespUID   string // responseObject の metadata.uid
	RespRV    string // responseObject の metadata.resourceVersion
}

type meta struct {
	Name            string `json:"name"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
	OwnerReferences []struct {
		UID string `json:"uid"`
	} `json:"ownerReferences"`
}

type object struct {
	Metadata meta `json:"metadata"`
	Target   *struct {
		Name string `json:"name"`
	} `json:"target"`
}

type raw struct {
	AuditID   string `json:"auditID"`
	Stage     string `json:"stage"`
	Verb      string `json:"verb"`
	UserAgent string `json:"userAgent"`
	ObjectRef *struct {
		Resource    string `json:"resource"`
		Subresource string `json:"subresource"`
		Namespace   string `json:"namespace"`
		Name        string `json:"name"`
	} `json:"objectRef"`
	ResponseStatus *struct {
		Code int `json:"code"`
	} `json:"responseStatus"`
	RequestObject  *object   `json:"requestObject"`
	ResponseObject *object   `json:"responseObject"`
	Received       time.Time `json:"requestReceivedTimestamp"`
	StageTimestamp time.Time `json:"stageTimestamp"`
}

// ReadAll は監査ログから ResponseComplete の段階のイベントだけを読む。
func ReadAll(r io.Reader) ([]Entry, error) {
	var out []Entry
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var e raw
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, err
		}
		if e.Stage != "ResponseComplete" {
			continue
		}
		en := Entry{
			AuditID:   e.AuditID,
			Verb:      e.Verb,
			UserAgent: e.UserAgent,
			Received:  e.Received,
			Completed: e.StageTimestamp,
		}
		if e.ObjectRef != nil {
			en.Resource, en.Subresource = e.ObjectRef.Resource, e.ObjectRef.Subresource
			en.Namespace, en.Name = e.ObjectRef.Namespace, e.ObjectRef.Name
		}
		if e.ResponseStatus != nil {
			en.Code = e.ResponseStatus.Code
		}
		if o := e.RequestObject; o != nil {
			if len(o.Metadata.OwnerReferences) > 0 {
				en.OwnerUID = o.Metadata.OwnerReferences[0].UID
			}
			en.ReqUID = o.Metadata.UID
			if o.Target != nil {
				en.Target = o.Target.Name
			}
		}
		if o := e.ResponseObject; o != nil {
			en.RespName, en.RespUID, en.RespRV = o.Metadata.Name, o.Metadata.UID, o.Metadata.ResourceVersion
		}
		out = append(out, en)
	}
	return out, sc.Err()
}
