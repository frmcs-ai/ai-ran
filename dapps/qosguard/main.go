// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command qosguard — demo FRMCS dApp: guard cab-radio QoS in real time.
//
// The closed loop, end to end over E3AP:
//
//	subscribe(frmcs-mac telemetry) → per-tick MAC snapshots →
//	detect a UE with UL backlog (BSR > 0) whose UL throughput
//	stalled → send FRMCS-QoSPriorityControl (scheduler priority
//	boost for its DRB) → the control's acknowledgement is the
//	scheduler's verdict.
//
// This is the E3/dApp fast-path twin of what an E2SM-RC xApp would do
// in hundreds of milliseconds — here the reaction is one telemetry
// period (default 100 ms, tunable to 10 ms).
//
// Run against a live O-DU (dev-loopback or WSL deployment):
//
//	go run ./dapps/qosguard --setup 127.0.0.1:9990 \
//	    --inbound 127.0.0.1:9999 --outbound 127.0.0.1:9991
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	smfrmcs "github.com/mmt/mmt-studio-gnb/codecs/gen/e3sm-frmcs"
	"github.com/mmt/mmt-studio-gnb/dapps/e3client"
)

// FRMCS-SM registry constants (mirrors odu/internal/e3).
const (
	ranFunctionFRMCSMAC  = 1
	telemetryMACSnapshot = 1
	controlQoSPriority   = 1
)

func main() {
	setup := flag.String("setup", "127.0.0.1:9990", "E3 setup channel")
	inbound := flag.String("inbound", "127.0.0.1:9999", "E3 dApp→RAN channel")
	outbound := flag.String("outbound", "127.0.0.1:9991", "E3 RAN→dApp channel")
	periodMs := flag.Int("period", 100, "telemetry periodicity (ms)")
	boost := flag.Int("boost", 1, "LogicalChannelConfig priority to apply on stall (1 highest .. 16, TS 38.331)")
	stallTicks := flag.Int("stall-ticks", 3, "backlogged ticks with no UL progress before boosting")
	flag.Parse()

	cli, err := e3client.Dial(e3client.Config{
		SetupAddr:    *setup,
		InboundAddr:  *inbound,
		OutboundAddr: *outbound,
		DAppName:     "qosguard",
		DAppVersion:  "0.1.0",
		Vendor:       "MakeMyTechnology",
	})
	if err != nil {
		log.Fatalf("qosguard: %v", err)
	}
	defer cli.Close()

	log.Printf("qosguard: connected, dApp id=%d", cli.DAppID())
	for _, fn := range cli.RanFunctions() {
		log.Printf("qosguard: RAN function %d telemetry=%v control=%v",
			fn.ID, fn.TelemetryIDs, fn.ControlIDs)
	}

	subID, err := cli.Subscribe(ranFunctionFRMCSMAC,
		[]int64{telemetryMACSnapshot}, []int64{controlQoSPriority}, *periodMs)
	if err != nil {
		log.Fatalf("qosguard: subscribe: %v", err)
	}
	log.Printf("qosguard: subscribed (id=%d, %d ms)", subID, *periodMs)
	defer cli.Unsubscribe(subID)

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	// Per-UE stall tracking: UL bytes last tick, consecutive
	// backlogged-but-stalled ticks, whether we already boosted.
	type ueState struct {
		lastULBytes uint64
		stalled     int
		boosted     bool
	}
	ues := map[int64]*ueState{}

	for {
		select {
		case <-sigs:
			log.Printf("qosguard: exiting")
			return
		case ind, ok := <-cli.Indications():
			if !ok {
				log.Printf("qosguard: indication stream closed")
				return
			}
			if ind.RanFunctionID != ranFunctionFRMCSMAC {
				continue
			}
			var snap smfrmcs.FRMCSMacTelemetryIndication
			if err := snap.UnmarshalAPER(ind.Payload); err != nil {
				log.Printf("qosguard: bad indication: %v", err)
				continue
			}
			fmt.Printf("[%d.%d] TBs=%d bytes=%d prbCeiling=%d ues=%d\n",
				snap.Sfn, snap.Slot, snap.UlTBs, snap.UlTBBytes,
				snap.PrbCeiling, len(snap.UeList))

			for _, ue := range snap.UeList {
				st := ues[ue.UeId]
				if st == nil {
					st = &ueState{}
					ues[ue.UeId] = st
				}
				backlog := ue.BsrBytes != nil && *ue.BsrBytes > 0
				progress := uint64(ue.UlBytes) > st.lastULBytes
				st.lastULBytes = uint64(ue.UlBytes)

				fmt.Printf("  ue=%d crnti=%#04x ul=%dB/%d dl=%dB/%d bsr=%v\n",
					ue.UeId, ue.Crnti, ue.UlBytes, ue.UlSdus,
					ue.DlBytes, ue.DlSdus, backlog)

				switch {
				case backlog && !progress && !st.boosted:
					st.stalled++
					if st.stalled < *stallTicks {
						continue
					}
					// The decision: UL backlog with no service for
					// N ticks — boost this UE's DRB priority now.
					ctl := smfrmcs.FRMCSDAppControlData{
						ControlPayload: smfrmcs.FRMCSDAppControlPayload{
							Present: smfrmcs.FRMCSDAppControlPayloadPresentQosPriorityControl,
							QosPriorityControl: &smfrmcs.FRMCSQoSPriorityControl{
								UeId:     ue.UeId,
								DrbId:    1,
								Priority: int64(*boost),
							},
						},
					}
					raw, err := ctl.MarshalAPER()
					if err != nil {
						log.Printf("qosguard: control encode: %v", err)
						continue
					}
					t0 := time.Now()
					if err := cli.SendControl(ranFunctionFRMCSMAC, controlQoSPriority, raw); err != nil {
						log.Printf("qosguard: control: %v", err)
						continue
					}
					st.boosted = true
					log.Printf("qosguard: BOOST ue=%d drb=1 priority=%d (stalled %d ticks, ack in %s)",
						ue.UeId, *boost, st.stalled, time.Since(t0).Round(time.Microsecond))
				case progress:
					st.stalled = 0
				}
			}
		}
	}
}
