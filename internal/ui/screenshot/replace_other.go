//go:build !windows

package screenshot

import "os"

func readSnapshot(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func replaceSnapshot(source, destination string) error {
	return os.Rename(source, destination)
}
