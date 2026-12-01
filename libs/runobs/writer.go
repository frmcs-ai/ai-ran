package runobs

import (
	"sort"
	"sync"
)

// Capture writer state comes from the owner's ordered create/close-write
// notifications, never catalog mtime or the active generation prefix. A lost
// notification makes that generation uncertain until explicitly restarted.
type captureWriter struct {
	mu      sync.Mutex
	current string
	closed  map[string]bool
	limit   int
	err     string
	stop    func()
}

func (w *captureWriter) fail(reason string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.err = reason
	w.current = ""
}
func (w *captureWriter) event(name, action string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != "" {
		return
	}
	switch action {
	case "create":
		if w.current != "" && w.current != name {
			w.err = "Multiple capture writers observed; reconcile stream"
			w.current = ""
			return
		}
		delete(w.closed, name)
		w.current = name
	case "close":
		if w.current == name {
			w.current = ""
		}
		w.closed[name] = true
	case "remove":
		delete(w.closed, name)
		if w.current == name {
			w.err = "Writing capture was removed; reconcile stream"
			w.current = ""
		}
	case "modify":
		if w.closed[name] {
			w.err = "Closed capture was reopened for writing; reconcile stream"
			w.current = ""
		}
	}
	if len(w.closed) > w.limit {
		w.err = "Capture writer catalog exceeds configured bound"
		w.current = ""
	}
}

func (w *captureWriter) snapshot(s *CaptureStream) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s.CurrentFile = w.current
	s.WriterError = w.err
	s.ClosedFiles = make([]string, 0, len(w.closed))
	for name := range w.closed {
		s.ClosedFiles = append(s.ClosedFiles, name)
	}
	sort.Strings(s.ClosedFiles)
}

// Caller holds Manager.mu. Only the owned live subprocess can publish file
// state; historical manifests and unavailable workers cannot invent a writer.
func writerSnapshot(rt *captureRuntime) CaptureSession {
	copy := cloneSession(rt.session)
	for i := range copy.Streams {
		s := &copy.Streams[i]
		s.CurrentFile = ""
		s.ClosedFiles = nil
		s.WriterError = ""
		if s.Status != "running" && s.Status != "starting" && s.Status != "stopping" {
			continue
		}
		s.WriterError = "Writer notifications unavailable"
		for _, p := range rt.procs {
			if p.stream.Name == s.Name && p.stream.OutputName == s.OutputName && p.writer != nil {
				p.writer.snapshot(s)
				select {
				case <-p.done:
					s.CurrentFile = ""
				default:
				}
				break
			}
		}
	}
	return copy
}
