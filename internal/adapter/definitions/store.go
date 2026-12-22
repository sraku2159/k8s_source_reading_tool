package definitions

import "sync"

// Store は、置き場のいまの中身を持つ。複数の goroutine から使ってよい。ゼロ値と nil は、外の定義を渡していないこと。
type Store struct {
	dir string

	mu  sync.Mutex
	set Set
}

// Open は、置き場 dir を読んだ Store を返す。dir が空なら、外の定義のない Store にする。
func Open(dir string) *Store {
	s := &Store{dir: dir}
	s.Reload()
	return s
}

// Reload は、置き場を読み直し、読んだ中身を返す。このあとの Set と Current は、新しい中身で答える。
func (s *Store) Reload() Set {
	if s == nil {
		return Set{}
	}
	set := Read(s.dir)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = set
	return set
}

// Set は、最後に読んだ中身を返す。
func (s *Store) Set() Set {
	if s == nil {
		return Set{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set
}

// Current は、s の外の定義を重ねた、いまの定義を返す関数を返す。定義を使う側は、定義の値ではなくこの関数を受け取り、
// 使うたびに呼ぶ（置き場を読み直したら、次から新しい定義を使う）。同梱の定義に誤りがあれば error を返す。
func (k Kind[T]) Current(s *Store) (func() []T, error) {
	if _, err := k.Overlay(s.Set()); err != nil {
		return nil, err
	}
	return func() []T {
		o, err := k.Overlay(s.Set())
		if err != nil {
			// 同梱の定義の誤りは、上で確かめた。
			return k.Builtin()
		}
		return o.Items
	}, nil
}
