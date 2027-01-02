//go:build !linux

package script

import "fmt"

func applyMemoryLimit(int) error {
	return fmt.Errorf("script memory limit is not supported on this platform")
}
