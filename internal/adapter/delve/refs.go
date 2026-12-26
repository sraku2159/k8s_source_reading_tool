package delve

import (
	"crypto/rand"
	"strconv"

	"github.com/go-delve/delve/service/api"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// valueRef は、参照から続きを読むのに使うもの。
type valueRef struct {
	// name は、値の名前。expr は、続きを読む Delve の式。
	name, expr string
	goroutine  int64
}

// valueRefs は、読みきれなかった値に付けた参照。参照には、作るたびに違う値（token）を入れる。番号だけだと、ダンプを開き直したり
// アタッチし直したりしたあと、前に渡した参照が別の値を指すことがある（#981）。同時に使わない（使う側のロックの中で触る）。
type valueRefs struct {
	token string
	next  int
	known map[domain.ValueRef]valueRef
}

func newValueRefs() valueRefs {
	return valueRefs{token: rand.Text(), known: map[domain.ValueRef]valueRef{}}
}

// of は、goroutine g のスコープで続きを読む参照を作る関数を返す。
func (r *valueRefs) of(g int64) refFunc {
	return func(v *api.Variable, expr string) domain.ValueRef {
		r.next++
		ref := domain.ValueRef(r.token + "-" + strconv.Itoa(r.next))
		r.known[ref] = valueRef{name: v.Name, expr: expr, goroutine: g}
		return ref
	}
}

func (r *valueRefs) get(ref domain.ValueRef) (valueRef, bool) {
	v, ok := r.known[ref]
	return v, ok
}

// clear は、これまでの参照を使えなくする。
func (r *valueRefs) clear() { clear(r.known) }
