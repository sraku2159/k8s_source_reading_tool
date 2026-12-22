//go:build !(linux && (amd64 || arm64))

package hold

import (
	"os/exec"
	"time"
)

// Hold は、この OS と CPU では作れない。
type Hold struct{}

// Start は、この OS と CPU では、何も起動せずに ErrUnsupported を返す。
func Start(*exec.Cmd, time.Duration) (*Hold, error) { return nil, ErrUnsupported }

// Release は ErrUnsupported を返す。
func (*Hold) Release() error { return ErrUnsupported }
