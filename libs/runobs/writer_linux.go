//go:build linux

package runobs

import (
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// Watch before launching dumpcap, so the first creation cannot be missed.
// IN_CLOSE_WRITE is the kernel's writable-descriptor close notification; decode
// reads do not produce it. No /proc inspection or CAP_SYS_PTRACE is needed.
// https://docs.kernel.org/filesystems/inotify.html
func watchCaptureWriter(dir, output string, limit int) (*captureWriter, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	if _, err = unix.InotifyAddWatch(fd, dir, unix.IN_CREATE|unix.IN_CLOSE_WRITE|unix.IN_MODIFY|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_ONLYDIR|unix.IN_DONT_FOLLOW); err != nil {
		unix.Close(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "capture-writer-events")
	w := &captureWriter{closed: map[string]bool{}, limit: limit}
	var once sync.Once
	w.stop = func() { once.Do(func() { f.Close() }) }
	go func() {
		defer w.stop()
		buf := make([]byte, 64*1024) // Event transport buffer, not capture policy.
		for {
			n, err := f.Read(buf)
			if err != nil {
				if !errors.Is(err, os.ErrClosed) {
					w.fail("Capture writer notification channel closed")
				}
				return
			}
			for at := 0; at < n; {
				if n-at < unix.SizeofInotifyEvent {
					w.fail("Incomplete capture writer event")
					return
				}
				mask := binary.NativeEndian.Uint32(buf[at+4 : at+8])
				size := int(binary.NativeEndian.Uint32(buf[at+12 : at+16]))
				if size > n-at-unix.SizeofInotifyEvent {
					w.fail("Invalid capture writer event length")
					return
				}
				name := strings.TrimRight(string(buf[at+16:at+16+size]), "\x00")
				at += 16 + size
				if mask&(unix.IN_Q_OVERFLOW|unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT) != 0 {
					w.fail("Capture writer events lost; restart this stream to reconcile")
					return
				}
				if !streamFile(name, output) {
					continue
				}
				if mask&unix.IN_MOVED_TO != 0 {
					w.fail("Untracked capture moved into active generation")
					continue
				}
				if mask&unix.IN_CREATE != 0 {
					w.event(name, "create")
				}
				if mask&unix.IN_MODIFY != 0 {
					w.event(name, "modify")
				}
				if mask&unix.IN_CLOSE_WRITE != 0 {
					w.event(name, "close")
				}
				if mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0 {
					w.event(name, "remove")
				}
			}
		}
	}()
	return w, nil
}
