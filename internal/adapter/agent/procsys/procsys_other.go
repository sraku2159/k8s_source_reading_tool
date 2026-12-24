//go:build !linux

package procsys

import (
	"errors"
	"fmt"
)

// MakeWritable は、Linux でだけ使える。
func MakeWritable(name string) error {
	return fmt.Errorf("procsys: make %s writable: %w", name, errors.ErrUnsupported)
}
