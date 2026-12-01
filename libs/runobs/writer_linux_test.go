//go:build linux

package runobs

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestWriterKernelRotationAndDeleteClosedWhileRunning(t *testing.T) {
	m, err := NewManager(context.Background(), localManagerConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	run := "kernel-writer"
	dir := filepath.Join(m.cfg.ArtifactRoot, run)
	if err = os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	s := m.cfg.Streams[0]
	s.OutputName = "nfapi_epoch000001.pcapng"
	w, err := watchCaptureWriter(dir, s.OutputName, m.cfg.DecodeMaxPackets)
	if err != nil {
		t.Fatal(err)
	}
	defer w.stop()
	m.active = &captureRuntime{dir: dir, session: CaptureSession{SchemaVersion: CaptureSessionSchemaVersion, RunID: run, GNBID: "12347", Status: "running", CaptureConfigSHA256: m.configDigest, Streams: []CaptureStream{{Name: s.Name, OutputName: s.OutputName, Status: "running", PID: os.Getpid()}}}, procs: []*captureProcess{{stream: s, writer: w, done: make(chan struct{})}}}
	open := func(name string) *os.File {
		f, e := os.Create(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.WriteString("synthetic packet evidence"); e != nil {
			t.Fatal(e)
		}
		return f
	}
	first := "nfapi_epoch000001_00001.pcapng"
	next := "nfapi_epoch000001_00002.pcapng"
	f := open(first)
	awaitCapture(t, func() bool { return m.Snapshot().Streams[0].CurrentFile == first })
	q := func(name string) DeleteFileRequest {
		i, e := os.Stat(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		return DeleteFileRequest{run, "12347", s.Name, name, fileVersion(i)}
	}
	if _, err = m.DeleteFile(q(first)); err == nil {
		t.Fatal("writing file deleted")
	}
	f.Close()
	f = open(next)
	defer f.Close()
	awaitCapture(t, func() bool {
		v := m.Snapshot()
		return v.Streams[0].CurrentFile == next && len(v.Streams[0].ClosedFiles) == 1
	})
	views, err := m.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	live := 0
	for _, v := range views[0].Files {
		if v.Growing {
			live++
		}
		if v.Name == first && !v.Deletable {
			t.Fatal("closed active-generation file protected")
		}
	}
	if live != 1 {
		t.Fatalf("live count %d", live)
	}
	result, err := m.DeleteFile(q(first))
	if err != nil || result.RecoveryID == "" {
		t.Fatal("closed file not recoverably deleted", err)
	}
	if _, err = f.WriteString("still capturing"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.DeleteFile(q(next)); err == nil {
		t.Fatal("rotation unlocked new writer")
	}
	if _, err = os.Stat(filepath.Join(dir, ".deleted", result.RecoveryID, first)); err != nil {
		t.Fatal("recovery missing", err)
	}
	f.Close()
	awaitCapture(t, func() bool { return m.Snapshot().Streams[0].CurrentFile == "" })
	if _, err = m.DeleteFile(q(next)); err != nil {
		t.Fatal("closed last file remains protected", err)
	}
}

// Explicit opt-in: real dumpcap, synthetic loopback UDP only. No deployed run
// or interface policy is changed; temporary files are owned by this test.
func TestWriterRealDumpcapRotation(t *testing.T) {
	path := os.Getenv("RUNOBS_WRITER_DUMPCAP")
	if path == "" {
		t.Skip("opt-in real dumpcap")
	}
	cfg := localManagerConfig(t)
	cfg.DumpcapPath = path
	cfg.Dissectors = nil
	cfg.RotationBytes = 2048
	cfg.RotationFiles = 3
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.LocalAddr().(*net.UDPAddr).Port
	cfg.Streams = []Stream{{Name: "test", Interface: "lo", CaptureFilter: "udp dst port " + strconv.Itoa(port), OutputName: "test.pcapng", SnapLength: 65535}}
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Start("real-writer", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop("aborted")
	awaitCapture(t, func() bool { return m.Snapshot().Streams[0].CurrentFile != "" })
	conn, err := net.Dial("udp4", listener.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for i := 0; i < 100; i++ {
		if _, err = conn.Write(make([]byte, 512)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	awaitCapture(t, func() bool {
		v, e := m.Sessions()
		if e != nil || len(v) != 1 {
			return false
		}
		live, closed := 0, 0
		for _, f := range v[0].Files {
			if f.Growing {
				live++
			}
			if f.Deletable {
				closed++
			}
		}
		return live == 1 && closed == 2
	})
	views, _ := m.Sessions()
	for _, f := range views[0].Files {
		if f.Deletable {
			if _, err = m.DeleteFile(DeleteFileRequest{"real-writer", "synthetic", f.Stream, f.Name, f.Version}); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	for i := 0; i < 100; i++ {
		conn.Write(make([]byte, 512))
		time.Sleep(5 * time.Millisecond)
	}
	if m.Snapshot().Streams[0].Status != "running" || m.Snapshot().Streams[0].WriterError != "" {
		t.Fatalf("rotation failed after deletion: %+v", m.Snapshot())
	}
}
