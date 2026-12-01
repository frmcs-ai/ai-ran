package bridge

import (
	"encoding/binary"
	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/oaiwire"
	"net"
	"testing"
	"time"
)

func TestP7LivenessRequiresObservedConfiguredPeer(t *testing.T) {
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	spare, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := spare.LocalAddr().(*net.UDPAddr).Port
	spare.Close()
	cfg := testBridgeConfig(64, 256)
	cfg.NFAPIExternal = true
	cfg.NFAPIOAIProfile = true
	cfg.NFAPIInternalPendingSlots = 0
	cfg.SlotRingSlots = 64
	cfg.NFAPIBindAddr = "127.0.0.1"
	cfg.NFAPIBindPort = uint16(port)
	cfg.NFAPIPeerAddr = "127.0.0.1"
	cfg.NFAPIPeerPort = uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	if err := Init(cfg); err != nil {
		t.Fatal(err)
	}
	defer Shutdown()
	configureTestScheduler(t)
	if n, age := P7Liveness(); n != 0 || age != -1 {
		t.Fatalf("fabricated startup timing: %d %d", n, age)
	}
	if err := LaunchWorkers(); err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, 12)
	binary.BigEndian.PutUint16(frame, 1)
	binary.BigEndian.PutUint16(frame[2:], 0x82)
	binary.BigEndian.PutUint32(frame[4:], 12)
	raw, err := oaiwire.EncodeP7(frame, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	dst := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
	other, err := net.DialUDP("udp4", nil, dst)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.Write(raw); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if n, _ := P7Liveness(); n != 0 {
		t.Fatal("unconfigured sender established radio readiness")
	}
	if _, err = peer.WriteToUDP(raw, dst); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		if n, age := P7Liveness(); n > 0 && age >= 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("configured peer timing not observed")
}
