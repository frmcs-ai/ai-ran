// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

import (
	"encoding/binary"
	"runtime"
	"sync"
	"syscall"
)

// Dispatcher routes an inbound event to its target Go handler.
// Called on the drain goroutine — must not block. Push heavy work to
// the target FSM's Send() queue and return.
type Dispatcher func(eventType uint32, payload []byte)

var (
	drainMu    sync.Mutex
	drainState *drainCtx
)

type drainCtx struct {
	stop  chan struct{}
	done  chan struct{}
	pipeR int
	pipeW int
}

// Start launches the UP->CP event-drain goroutine. May be called
// again after a Stop+Shutdown+Init cycle; each Start creates a fresh
// drain context.
// dispatch is invoked once per drained event; payload is the full
// wire-format record (leading uint32 event type included).
func Start(dispatch Dispatcher) error {
	drainMu.Lock()
	defer drainMu.Unlock()

	if drainState != nil {
		return errAlreadyStarted
	}
	fd := eventFD()
	if fd < 0 {
		return errNotInitialised
	}
	// self-pipe so Stop() can interrupt epoll_wait. Non-blocking read
	// so the drain loop can drain the pipe without stalling when it
	// races ahead of the writer.
	p := make([]int, 2)
	if err := syscall.Pipe2(p, syscall.O_NONBLOCK|syscall.O_CLOEXEC); err != nil {
		return err
	}
	d := &drainCtx{
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
		pipeR: p[0],
		pipeW: p[1],
	}
	drainState = d
	go runDrain(fd, d, dispatch)
	return nil
}

// Stop signals the drain goroutine to exit and waits for it.
// Idempotent. Safe to call multiple times.
func Stop() {
	drainMu.Lock()
	d := drainState
	drainState = nil
	drainMu.Unlock()

	if d == nil {
		return
	}
	select {
	case <-d.stop:
		// already stopped
	default:
		close(d.stop)
		var b [1]byte
		_, _ = syscall.Write(d.pipeW, b[:])
	}
	<-d.done
	_ = syscall.Close(d.pipeR)
	_ = syscall.Close(d.pipeW)
}

type drainErr string

func (e drainErr) Error() string { return string(e) }

const (
	errNotInitialised drainErr = "bridge: not initialised — call Init before Start"
	errAlreadyStarted drainErr = "bridge: drain already started — call Stop first"
)

func runDrain(eventFd int, d *drainCtx, dispatch Dispatcher) {
	defer close(d.done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	epfd, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		return
	}
	defer syscall.Close(epfd)

	add := func(fd int) error {
		ev := syscall.EpollEvent{Events: syscall.EPOLLIN, Fd: int32(fd)}
		return syscall.EpollCtl(epfd, syscall.EPOLL_CTL_ADD, fd, &ev)
	}
	if err := add(eventFd); err != nil {
		return
	}
	if err := add(d.pipeR); err != nil {
		return
	}

	events := make([]syscall.EpollEvent, 8)
	buf := make([]byte, 4096)

	for {
		select {
		case <-d.stop:
			return
		default:
		}

		n, err := syscall.EpollWait(epfd, events, -1)
		if err != nil {
			if err == syscall.EINTR {
				continue
			}
			return
		}

		for i := 0; i < n; i++ {
			fd := int(events[i].Fd)
			if fd == d.pipeR {
				var tmp [8]byte
				for {
					if _, e := syscall.Read(d.pipeR, tmp[:]); e != nil {
						break
					}
				}
				continue
			}
			// eventfd signalled. Read counter to clear.
			var ctr [8]byte
			_, _ = syscall.Read(eventFd, ctr[:])

			// Drain as many events as are ready.
			for {
				nLen, ok := drainOne(buf)
				if !ok {
					break
				}
				if nLen < 4 {
					continue
				}
				evType := binary.LittleEndian.Uint32(buf[:4])
				// Ph 66 - per-UE KPM tap: count recovered UL SDUs
				// before handing the event up (ev_ul_sdu_hdr:
				// ue_id at [4:8], sdu_len at [12:14]).
				if evType == 5 /* EV_UL_SDU */ && nLen >= 16 {
					ue := binary.LittleEndian.Uint32(buf[4:8])
					sduLen := binary.LittleEndian.Uint16(buf[12:14])
					noteULTB(ue, int(sduLen))
				}
				if dispatch != nil {
					payload := make([]byte, nLen)
					copy(payload, buf[:nLen])
					dispatch(evType, payload)
				}
			}
		}
	}
}
