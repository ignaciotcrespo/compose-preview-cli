//go:build !windows

package screenshot

import "os"

func replaceSnapshot(source, destination string) error {
	return os.Rename(source, destination)
}
