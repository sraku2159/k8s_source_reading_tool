// Package audit は kube-apiserver の監査ログ（JSON Lines）のうち、この実験で使う項目を読む。
package audit

import (
	"bufio"
	"encoding/json"
	"io"
	"time"
)

// Entry は ResponseComplete の段階の監査イベント1つ。
type Entry struct {
	AuditID    string
	Verb       string
	URI        string
	UserAgent  string
	Resource   string
	Namespace  string
	Name       string
	Code       int
	Received   time.Time
	Completed  time.Time
	OwnerUID   string // requestObject の ownerReferences[0].uid
	RespName   string // responseObject の metadata.name
	RespUID    string // responseObject の metadata.uid
	RespRV     string // responseObject の metadata.resourceVersion
	RespGenNam string // responseObject の metadata.generateName
}

type meta struct {
	Name            string `json:"name"`
	GenerateName    string `json:"generateName"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
	OwnerReferences []struct {
		UID string `json:"uid"`
	} `json:"ownerReferences"`
}

type object struct {
	Metadata meta `json:"metadata"`
}

type raw struct {
	AuditID    string `json:"auditID"`
	Stage      string `json:"stage"`
	Verb       string `json:"verb"`
	RequestURI string `json:"requestURI"`
	UserAgent  string `json:"userAgent"`
	ObjectRef  *struct {
		Resource  string `json:"resource"`
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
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
			URI:       e.RequestURI,
			UserAgent: e.UserAgent,
			Received:  e.Received,
			Completed: e.StageTimestamp,
		}
		if e.ObjectRef != nil {
			en.Resource, en.Namespace, en.Name = e.ObjectRef.Resource, e.ObjectRef.Namespace, e.ObjectRef.Name
		}
		if e.ResponseStatus != nil {
			en.Code = e.ResponseStatus.Code
		}
		if o := e.RequestObject; o != nil && len(o.Metadata.OwnerReferences) > 0 {
			en.OwnerUID = o.Metadata.OwnerReferences[0].UID
		}
		if o := e.ResponseObject; o != nil {
			en.RespName, en.RespUID, en.RespRV, en.RespGenNam = o.Metadata.Name, o.Metadata.UID, o.Metadata.ResourceVersion, o.Metadata.GenerateName
		}
		out = append(out, en)
	}
	return out, sc.Err()
}
