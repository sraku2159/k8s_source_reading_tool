//go:build !linux

package forkcapture

import "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"

// Kill は、写しを作れない OS では forksnap.ErrUnsupported を返す。
func Kill(int) error { return forksnap.ErrUnsupported }
