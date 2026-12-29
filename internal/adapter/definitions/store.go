package definitions

import "sync"

// Store は、ディレクトリのいまの中身を持つ。複数の goroutine から使ってよい。ゼロ値と nil は、外の定義を渡していないこと。
type Store struct {
	dir string

	mu  sync.Mutex
	set Set
	// reads は、ディレクトリを読んだ回数。
	reads int
}

// Open は、ディレクトリ dir を読んだ Store を返す。dir が空なら、外の定義のない Store にする。
func Open(dir string) *Store {
	s := &Store{dir: dir}
	s.Reload()
	return s
}

// Reload は、ディレクトリを読み直し、読んだ中身を返す。このあとの Set と Current は、新しい中身で答える。
func (s *Store) Reload() Set {
	if s == nil {
		return Set{}
	}
	set := Read(s.dir)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = set
	s.reads++
	return set
}

// Set は、最後に読んだ中身を返す。
func (s *Store) Set() Set {
	set, _ := s.snapshot()
	return set
}

// snapshot は、最後に読んだ中身と、それが何回目に読んだものかを返す。
func (s *Store) snapshot() (Set, int) {
	if s == nil {
		return Set{}, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set, s.reads
}

// Current は、s の外の定義を重ねた、いまの定義を返す関数を返す。定義を使う側は、定義の値ではなくこの関数を受け取り、
// 使うたびに呼ぶ（ディレクトリを読み直したら、次から新しい定義を使う）。返した値は書き換えない。デフォルトの定義にエラーがあれば error を返す。
func (k Kind[T]) Current(s *Store) (func() []T, error) {
	if _, err := k.Overlay(s.Set()); err != nil {
		return nil, err
	}
	// 重ねた結果は、ディレクトリを読み直すまで覚えておく（YAML を読む処理を、呼ばれるたびにくり返さない）。
	var mu sync.Mutex
	var items []T
	read := -1
	return func() []T {
		set, n := s.snapshot()
		mu.Lock()
		defer mu.Unlock()
		if n == read {
			return items
		}
		o, err := k.Overlay(set)
		if err != nil {
			// デフォルトの定義のエラーは、上で確かめた。
			o.Items = k.Builtin()
		}
		items, read = o.Items, n
		return items
	}, nil
}
