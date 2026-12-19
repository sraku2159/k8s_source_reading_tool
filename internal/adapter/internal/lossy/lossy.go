// Package lossy は、読み手が遅れて溜めきれないイベントを黙って捨てずに送る手伝い。捨てた数は、次のイベントの前か、
// チャネルを閉じる前に、1つの「捨てた数の知らせ」で送る（port.TraceSession.Events と port.NetSession.Events の
// 決まり）。
package lossy

// Sender は、イベントを待たずに送り、送れなかった数を数える。1つの goroutine から使う。
type Sender[T any] struct {
	out chan T
	// lostOf は、n 件を捨てたことの知らせを作る。
	lostOf func(n int) T
	// weight は、送ったイベントが何件分かを返す（捨てた数の知らせなら、その数）。
	weight func(T) int
	lost   int
}

// New は out に送る Sender を返す。lostOf は n 件を捨てた知らせを作り、weight はイベントが何件分かを返す。
func New[T any](out chan T, lostOf func(n int) T, weight func(T) int) *Sender[T] {
	return &Sender[T]{out: out, lostOf: lostOf, weight: weight}
}

// Drop は、送る前に n 件を捨てたことにする（読めなかった記録や、観測した側が捨てた数）。
func (s *Sender[T]) Drop(n int) {
	if n > 0 {
		s.lost += n
	}
}

// Send は e を待たずに送る。捨てた数があれば先に知らせを送る。どちらかが満杯なら e を捨てて数える。
func (s *Sender[T]) Send(e T) {
	if !s.flush(false) {
		s.lost++
		return
	}
	select {
	case s.out <- e:
	default:
		s.lost++
	}
}

// Flush は、捨てた数を必ず知らせる。満杯なら古いイベントを取り出して捨て、その分も数え直す。チャネルを閉じる前に呼ぶ。
func (s *Sender[T]) Flush() { s.flush(true) }

func (s *Sender[T]) flush(force bool) bool {
	for s.lost > 0 {
		select {
		case s.out <- s.lostOf(s.lost):
			s.lost = 0
			return true
		default:
			if !force {
				return false
			}
			select {
			case old := <-s.out:
				s.lost += max(s.weight(old), 1)
			default:
			}
		}
	}
	return true
}
