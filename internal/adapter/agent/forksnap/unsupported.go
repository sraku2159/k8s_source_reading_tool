//go:build !(linux && (amd64 || arm64))

package forksnap

import "context"

// Session は、この OS と CPU では作れない。
type Session struct{}

// Start は、この OS と CPU では ErrUnsupported を返す。
func Start(context.Context, int, string, Options) (*Session, error) { return nil, ErrUnsupported }

func (*Session) SetFunctions(context.Context, []Target) error { return ErrUnsupported }
func (*Session) Hits() <-chan Hit                             { return nil }
func (*Session) Done() <-chan struct{}                        { return nil }
func (*Session) Err() error                                   { return ErrUnsupported }
func (*Session) Close(context.Context) error                  { return ErrUnsupported }
