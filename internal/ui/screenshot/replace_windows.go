package screenshot

import (
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func replaceSnapshot(source, destination string) error {
	// A reader in another frontend (or a virus scanner) can temporarily deny
	// replacement on Windows. Keep the complete old snapshot until rename
	// succeeds; deleting it first would expose missing or partial snapshots.
	return retrySnapshotAccess(func() error { return os.Rename(source, destination) })
}

func readSnapshot(path string) (data []byte, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	err = retrySnapshotAccess(func() error {
		// Readers must allow replacement too. os.ReadFile opens without
		// FILE_SHARE_DELETE and can conflict with another frontend's rename.
		handle, err := windows.CreateFile(name, windows.GENERIC_READ,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			return &os.PathError{Op: "open", Path: path, Err: err}
		}
		file := os.NewFile(uintptr(handle), path)
		defer file.Close()
		data, err = io.ReadAll(file)
		return err
	})
	return data, err
}

func retrySnapshotAccess(operation func() error) error {
	deadline := time.Now().Add(2 * time.Second)
	delay := time.Millisecond
	for {
		err := operation()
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
