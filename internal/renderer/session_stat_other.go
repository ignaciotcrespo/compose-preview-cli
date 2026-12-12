//go:build !darwin

package renderer

import "os"

// The experimental runtime is currently restricted to macOS arm64.
func sessionChangeTime(info os.FileInfo) int64 { return 0 }
