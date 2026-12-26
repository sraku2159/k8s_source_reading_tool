// Package fake は port.ObjectSubmitter のフェイク実装。オブジェクトをメモリに持つ。マニフェストは読まないので、
// patch と apply は中身を重ねず、patch は今のマニフェストを残し、apply は送られたマニフェストに置き換える。
package fake

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

type objectKey struct {
	gvk       domain.GroupVersionKind
	namespace string
	name      string
}

type stored struct {
	uid             string
	resourceVersion string
	manifest        []byte
}

// Submission は Submit に渡された操作の記録。
type Submission struct {
	Object    domain.Object
	Operation domain.Operation
	Result    domain.SubmitResult
}

// Submitter は port.ObjectSubmitter のフェイク実装。
type Submitter struct {
	mu          sync.Mutex
	objects     map[objectKey]stored
	counter     int
	submissions []Submission
}

var _ port.ObjectSubmitter = (*Submitter)(nil)

// New は空のクラスタを模した Submitter を返す。
func New() *Submitter { return &Submitter{objects: map[objectKey]stored{}} }

// Submissions は、成功した操作を順に返す。
func (s *Submitter) Submissions() []Submission {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Submission(nil), s.submissions...)
}

func (s *Submitter) next() string {
	s.counter++
	return strconv.Itoa(s.counter)
}

// Submit は port.ObjectSubmitter を満たす。
func (s *Submitter) Submit(_ context.Context, obj domain.Object, op domain.Operation) (domain.SubmitResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := objectKey{obj.GVK, obj.Namespace, obj.Name}
	cur, exists := s.objects[k]
	var res domain.SubmitResult
	switch op {
	case domain.OperationCreate:
		if exists {
			return res, fmt.Errorf("fake submitter: %s %s/%s: %w", obj.GVK.Kind, obj.Namespace, obj.Name, domain.ErrAlreadyExists)
		}
		cur = stored{uid: "uid-" + s.next(), resourceVersion: s.next(), manifest: append([]byte(nil), obj.Manifest...)}
		s.objects[k] = cur
	case domain.OperationUpdate:
		if !exists {
			return res, fmt.Errorf("fake submitter: %s %s/%s: %w", obj.GVK.Kind, obj.Namespace, obj.Name, domain.ErrNotFound)
		}
		cur.resourceVersion = s.next()
		cur.manifest = append([]byte(nil), obj.Manifest...)
		s.objects[k] = cur
	case domain.OperationPatch:
		if !exists {
			return res, fmt.Errorf("fake submitter: %s %s/%s: %w", obj.GVK.Kind, obj.Namespace, obj.Name, domain.ErrNotFound)
		}
		cur.resourceVersion = s.next()
		s.objects[k] = cur
	case domain.OperationApply:
		if !exists {
			cur = stored{uid: "uid-" + s.next()}
		}
		cur.resourceVersion = s.next()
		cur.manifest = append([]byte(nil), obj.Manifest...)
		s.objects[k] = cur
	case domain.OperationDelete:
		if !exists {
			return res, fmt.Errorf("fake submitter: %s %s/%s: %w", obj.GVK.Kind, obj.Namespace, obj.Name, domain.ErrNotFound)
		}
		cur.resourceVersion = s.next()
		delete(s.objects, k)
	default:
		return res, fmt.Errorf("fake submitter: unknown operation %q", op)
	}
	res = domain.SubmitResult{UID: cur.uid, ResourceVersion: cur.resourceVersion, AuditID: "audit-" + s.next()}
	s.submissions = append(s.submissions, Submission{Object: obj, Operation: op, Result: res})
	return res, nil
}
