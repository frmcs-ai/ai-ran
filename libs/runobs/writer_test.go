package runobs

import "testing"

func TestWriterStateSingleFileAndFailClosed(t *testing.T) {
	w := &captureWriter{closed: map[string]bool{}, limit: 3}
	w.event("first", "create")
	w.event("first", "modify")
	w.event("first", "close")
	w.event("next", "create")
	var s CaptureStream
	w.snapshot(&s)
	if s.CurrentFile != "next" || len(s.ClosedFiles) != 1 || s.ClosedFiles[0] != "first" || s.WriterError != "" {
		t.Fatalf("bad rotation: %+v", s)
	}
	w.event("first", "remove")
	w.snapshot(&s)
	if len(s.ClosedFiles) != 0 {
		t.Fatal("retention not reflected")
	}
	w.event("unexpected", "create")
	w.snapshot(&s)
	if s.CurrentFile != "" || s.WriterError == "" {
		t.Fatal("ambiguous writers treated as live")
	}
	w.event("next", "close")
	w.snapshot(&s)
	if s.WriterError == "" {
		t.Fatal("lost ownership silently recovered")
	}
}

func TestWriterCloseAndReopenRevokesDeletion(t *testing.T) {
	w := &captureWriter{closed: map[string]bool{}, limit: 1}
	w.event("first", "create")
	w.event("first", "close")
	w.event("first", "modify")
	var s CaptureStream
	w.snapshot(&s)
	if s.WriterError == "" {
		t.Fatal("reopened closed file trusted")
	}
	w = &captureWriter{closed: map[string]bool{}, limit: 1}
	w.event("one", "close")
	w.event("two", "close")
	w.snapshot(&s)
	if s.WriterError == "" {
		t.Fatal("unbounded writer map")
	}
}
