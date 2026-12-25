package process

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// maxLogLines は、コンポーネントと種類ごとに残すログの行数。増やすときは、つなぎ直したあとに流し済みの行を見分ける
	// componentruntime/agent の logHistoryLines も、これ以上にする。
	maxLogLines = 10000
	// subscriberBuffer は、Logs と States の受け手ごとにためておける数。
	subscriberBuffer = 4096
	// maxLineBytes を超える行は、そこで区切る。
	maxLineBytes = 64 << 10
)

type logSub struct {
	name domain.ComponentName
	kind domain.LogKind
	ch   chan domain.LogLine
}

// notify は、コンポーネントの今のプロセスの状態とビルドの状態を流す。r.mu を持った状態で呼ぶ。
func (r *Runtime) notify(c *component, reason string) {
	r.publish(domain.StateChange{Component: c.def.Name, State: c.state, Build: c.build, Time: time.Now(), Reason: reason})
}

// publish は change を流す。r.mu を持った状態で呼ぶ。
func (r *Runtime) publish(change domain.StateChange) {
	for ch := range r.stateSubs {
		select {
		case ch <- change:
		default:
		}
	}
}

// log はログを1行足す。r.mu を持った状態で呼ぶ。
func (r *Runtime) log(c *component, kind domain.LogKind, text string) {
	line := domain.LogLine{Component: c.def.Name, Kind: kind, Time: time.Now(), Text: text}
	logs := append(c.logs[kind], line)
	// 毎回詰め直さず、2倍にたまったら新しい maxLogLines 行だけにする。
	if len(logs) > 2*maxLogLines {
		logs = append([]domain.LogLine(nil), logs[len(logs)-maxLogLines:]...)
	}
	c.logs[kind] = logs
	for sub := range r.logSubs {
		if sub.name != line.Component || sub.kind != kind {
			continue
		}
		select {
		case sub.ch <- line:
		default:
		}
	}
}

// States は port.ProcessSupervisor を満たす。
func (r *Runtime) States(ctx context.Context) (<-chan domain.StateChange, error) {
	ch := make(chan domain.StateChange, subscriberBuffer)
	r.mu.Lock()
	r.stateSubs[ch] = struct{}{}
	r.mu.Unlock()
	go func() {
		<-ctx.Done()
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.stateSubs, ch)
		close(ch)
	}()
	return ch, nil
}

// Logs は port.LogSource を満たす。
func (r *Runtime) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	c, err := r.component(name)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	past := c.logs[kind]
	if len(past) > maxLogLines {
		past = past[len(past)-maxLogLines:]
	}
	sub := &logSub{name: name, kind: kind, ch: make(chan domain.LogLine, len(past)+subscriberBuffer)}
	for _, l := range past {
		sub.ch <- l
	}
	r.logSubs[sub] = struct{}{}
	go func() {
		<-ctx.Done()
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.logSubs, sub)
		close(sub.ch)
	}()
	return sub.ch, nil
}

// lineWriter は、書かれたバイト列を行に分けてログにする io.Writer。
type lineWriter struct {
	r    *Runtime
	c    *component
	kind domain.LogKind
	// rewrite は、ログにする前に行の文を直す。nil なら直さない。
	rewrite func(string) string
	mu      sync.Mutex
	buf     []byte
}

func (r *Runtime) newLineWriter(c *component, kind domain.LogKind) *lineWriter {
	return &lineWriter{r: r, c: c, kind: kind}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	rest := w.buf
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		w.emit(rest[:i])
		rest = rest[i+1:]
	}
	for len(rest) > maxLineBytes {
		w.emit(rest[:maxLineBytes])
		rest = rest[maxLineBytes:]
	}
	w.buf = append(w.buf[:0], rest...)
	return len(p), nil
}

// Flush は、改行で終わっていない残りを1行にする。
func (w *lineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emit(w.buf)
		w.buf = w.buf[:0]
	}
}

// emit は w.mu を持った状態で呼ぶ。
func (w *lineWriter) emit(b []byte) {
	text := strings.TrimSuffix(string(b), "\r")
	if w.rewrite != nil {
		text = w.rewrite(text)
	}
	w.r.mu.Lock()
	w.r.log(w.c, w.kind, text)
	w.r.mu.Unlock()
}
