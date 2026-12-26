package agent

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// registry は、エージェントの中に持つもの（追跡、デバッガ、スナップショットを取る仕組みのアタッチ）を、
// 推測できない ID で引く表。ネットワークを越えて指すために ID を振る。自分の鍵で守り、ほかの状態の鍵とは分ける。
type registry[ID ~string, E any] struct {
	// kind は、知らない ID のエラーに書く名前（"trace" など）。
	kind string

	mu      sync.Mutex
	entries map[ID]E
}

func newRegistry[ID ~string, E any](kind string) *registry[ID, E] {
	return &registry[ID, E]{kind: kind, entries: map[ID]E{}}
}

// add は e を新しい ID で置き、その ID を返す。
func (r *registry[ID, E]) add(e E) ID {
	id := ID(newID())
	r.mu.Lock()
	r.entries[id] = e
	r.mu.Unlock()
	return id
}

// get は id のものを返す。知らない ID には domain.ErrNotFound を返す。
func (r *registry[ID, E]) get(id ID) (E, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return e, r.notFound(id)
	}
	return e, nil
}

// take は id のものを表から外して返す。知らない ID には domain.ErrNotFound を返す。
func (r *registry[ID, E]) take(id ID) (E, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[id]
	if !ok {
		return e, r.notFound(id)
	}
	delete(r.entries, id)
	return e, nil
}

// filter は、keep が true を返すものを返す（順は決めない）。keep は鍵を持ったまま呼ぶので、ほかの鍵を取らないこと。
func (r *registry[ID, E]) filter(keep func(E) bool) []E {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []E
	for _, e := range r.entries {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

// takeAll は、match が true を返すものを表から外して返す（順は決めない）。match は鍵を持ったまま呼ぶので、ほかの鍵を取らないこと。
func (r *registry[ID, E]) takeAll(match func(E) bool) []E {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []E
	for id, e := range r.entries {
		if match(e) {
			delete(r.entries, id)
			out = append(out, e)
		}
	}
	return out
}

// drain は、すべてを表から外して返す（順は決めない）。
func (r *registry[ID, E]) drain() []E {
	r.mu.Lock()
	entries := r.entries
	r.entries = map[ID]E{}
	r.mu.Unlock()
	out := make([]E, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}
	return out
}

// leftovers は、いま表にあるものを覚え、あとで表から外して返す関数を返す。その関数は、渡した ctx が終わっていなければ、覚えたあとに
// 置かれたものも外す。終わっていれば、覚えたものだけを外す（順は決めない）。
func (r *registry[ID, E]) leftovers() func(ctx context.Context) []E {
	r.mu.Lock()
	ids := slices.Collect(maps.Keys(r.entries))
	r.mu.Unlock()
	return func(ctx context.Context) []E {
		if ctx.Err() == nil {
			return r.drain()
		}
		var out []E
		for _, id := range ids {
			if e, err := r.take(id); err == nil {
				out = append(out, e)
			}
		}
		return out
	}
}

func (r *registry[ID, E]) notFound(id ID) error {
	return fmt.Errorf("agent: %s %q: %w", r.kind, id, domain.ErrNotFound)
}
