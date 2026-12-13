package screenshot

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func replaceSnapshot(source, destination string) error {
	// A reader in another frontend (or a virus scanner) can temporarily deny
	// replacement on Windows. Keep the complete old snapshot until rename
	// succeeds; deleting it first would expose missing or partial snapshots.
	deadline := time.Now().Add(2 * time.Second)
	delay := time.Millisecond
	for {
		err := os.Rename(source, destination)
		if err == nil || (!errors.Is(err, windows.ERROR_ACCESS_DENIED) &&
			!errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_LOCK_VIOLATION)) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return err
		}
		time.Sleep(min(delay, remaining))
		delay = min(delay*2, 25*time.Millisecond)
	}
}
