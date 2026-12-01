// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"context"
	"errors"
	"fmt"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"strings"
	"sync"
	"time"

	e2apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2ap"
	"github.com/mmt/mmt-studio-gnb/internal/protocolmeta"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// Config — YAML slice for the RIC E2AP server.
type Config struct {
	Enable   bool   `yaml:"enable"`
	BindAddr string `yaml:"bind_addr"` // "ip:port"
	// PLMNIdentityHex and RICID are the exact wire identity fields. The local
	// E2AP generated codec constrains them to 3 octets and 20 bits. They are
	// configured in wire form because no checked-in local specification binds
	// MCC/MNC text to the E2AP octet encoding.
	PLMNIdentityHex             string                   `yaml:"plmn_identity_hex"`
	RICID                       uint32                   `yaml:"ric_id"`
	PPID                        uint32                   `yaml:"ppid"`
	SCTPStreams                 uint16                   `yaml:"sctp_streams"`
	SCTPPolicy                  sctp.ServerRuntimePolicy `yaml:",inline"`
	SubscriptionTimeout         time.Duration            `yaml:"subscription_timeout"`
	SubscriptionDeleteTimeout   time.Duration            `yaml:"subscription_delete_timeout"`
	SubscriptionFSMQueueEntries int                      `yaml:"subscription_fsm_queue_entries"`

	// AcceptedRANFunctions is the mandatory local policy list of RAN function
	// IDs the RIC will admit during E2 Setup. Empty is rejected rather than
	// interpreted as open-ended admission.
	AcceptedRANFunctions []uint16 `yaml:"accepted_ran_functions"`
}

// maxRANFunctionID mirrors the valueUB:4095 constraint on RANfunctionID in
// the checked-in generated E2AP codec. Keeping it named prevents configuration
// from reaching a value that the codec cannot encode.
const maxRANFunctionID uint16 = 4095

// Validate rejects incomplete local E2 deployment policy before binding SCTP.
// O-RAN.WG3.TS.E2AP-R004-v08.00 governs protocol behavior; timing, capacity,
// and admission limits remain explicit deployment policy.
func (c Config) Validate() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}

	require(c.Enable, "e2ap: disabled in config")
	require(strings.TrimSpace(c.BindAddr) != "", "e2ap: bind_addr is required")
	require(c.PPID > 0, "e2ap: ppid must be greater than zero")
	if _, err := parseRICID(c.PLMNIdentityHex, c.RICID); err != nil {
		problems = append(problems, err)
	}
	if err := c.SCTPPolicy.Validate("e2ap"); err != nil {
		problems = append(problems, err)
	}
	require(c.SCTPStreams > 0, "e2ap: sctp_streams must be greater than zero")
	require(c.SubscriptionTimeout > 0, "e2ap: subscription_timeout must be greater than zero")
	require(c.SubscriptionDeleteTimeout > 0, "e2ap: subscription_delete_timeout must be greater than zero")
	require(c.SubscriptionFSMQueueEntries > 0, "e2ap: subscription_fsm_queue_entries must be greater than zero")
	require(len(c.AcceptedRANFunctions) > 0, "e2ap: accepted_ran_functions is required")
	seen := make(map[uint16]struct{}, len(c.AcceptedRANFunctions))
	for i, id := range c.AcceptedRANFunctions {
		if id > maxRANFunctionID {
			require(false, "e2ap: accepted_ran_functions[%d]=%d exceeds the generated codec range 0..%d", i, id, maxRANFunctionID)
		}
		if _, duplicate := seen[id]; duplicate {
			require(false, "e2ap: accepted_ran_functions[%d] duplicates id %d", i, id)
		}
		seen[id] = struct{}{}
	}
	return errors.Join(problems...)
}

// Logger is the minimal interface (mirrors odu/ocu packages).
type Logger = logpkg.Logger

// IndicationConsumer is what a Service Model implementation registers
// to receive routed RIC Indications. Keyed by RANFunctionID.
type IndicationConsumer interface {
	OnIndication(assoc sctp.AssocID, pdu *DecodedPDU)
}

// Server is the RIC-side E2AP endpoint: one SCTP listener, per-
// association reader/writer goroutines, and a per-AssocID dispatcher.
// xApps reach down through Subscribe / Control to drive specific
// nodes; e2sm consumers register via SetIndicationConsumer to receive
// inbound RIC Indications.
type Server struct {
	cfg Config
	log Logger
	srv *sctp.Server

	ric       RICIdentity
	nodes     *NodeTable
	subs      *subRegistry
	controls  *controlRegistry
	txCounter uint32

	mu            sync.RWMutex
	consumers     map[uint16]IndicationConsumer
	nodeConsumers map[nodeFnKey]IndicationConsumer
	subConsumers  map[subConsumerKey]IndicationConsumer

	deleteRequiredMu       sync.RWMutex
	onDeleteRequired       SubscriptionDeleteRequiredConsumer
	modRequiredMu          sync.RWMutex
	onModificationRequired SubscriptionModificationRequiredConsumer
	assistanceMu           sync.RWMutex
	onAssistance           AssistanceConsumer
	resourceMu             sync.RWMutex
	onResourceStatus       ResourceStatusConsumer

	// Per-subscription FSM table — one *fsm.Machine per active
	// subscription, keyed by a synthetic 64-bit ID derived from
	// (Requestor, Instance). See subfsm_wiring.go.
	subFSMMu           sync.Mutex
	subFSMQueueEntries int
	subFSMs            map[uint64]*fsm.Machine
	subFSMTimers       SubTimerConfig
}

func New(cfg Config, log Logger) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	ric, err := parseRICID(cfg.PLMNIdentityHex, cfg.RICID)
	if err != nil {
		return nil, err
	}
	transport := cfg.SCTPPolicy.ServerConfig(sctp.ServerConfig{
		Name:     "ric-e2ap",
		BindAddr: cfg.BindAddr,
		PPID:     cfg.PPID,
		Streams:  cfg.SCTPStreams,
	})
	srv, err := sctp.NewServer(transport, sctpLog{log})
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg: cfg,
		log: logpkg.WithScope(log, func() string {
			return fmt.Sprintf("RIC plmn_identity_hex=%q ric_id=%d listener=%q", cfg.PLMNIdentityHex, cfg.RICID, cfg.BindAddr)
		}),
		srv:       srv,
		ric:       ric,
		nodes:     NewNodeTable(),
		subs:      newSubRegistry(),
		controls:  newControlRegistry(),
		consumers: make(map[uint16]IndicationConsumer),
		subFSMTimers: SubTimerConfig{
			Subscription: cfg.SubscriptionTimeout,
			Delete:       cfg.SubscriptionDeleteTimeout,
		},
		subFSMQueueEntries: cfg.SubscriptionFSMQueueEntries,
		subFSMs:            make(map[uint64]*fsm.Machine),
	}, nil
}

func (s *Server) Nodes() *NodeTable { return s.nodes }

// SetIndicationConsumer binds a consumer to a RANFunctionID. Used by
// service-model packages (e2sm/kpm, e2sm/rc).
//
// All inbound RIC Indications matching ranFnID will be routed to this
// consumer regardless of which E2 Node sourced them. For per-node
// filtering use SetIndicationConsumerForNode.
func (s *Server) SetIndicationConsumer(ranFnID uint16, c IndicationConsumer) {
	s.mu.Lock()
	s.consumers[ranFnID] = c
	s.mu.Unlock()
}

// SetIndicationConsumerForNode binds a consumer to a (RANFunctionID,
// assoc) pair. Used when an xApp wants Indications from a specific
// E2 Node only — overrides the broad SetIndicationConsumer registration
// for the same fn ID on that assoc.
func (s *Server) SetIndicationConsumerForNode(ranFnID uint16, assoc sctp.AssocID, c IndicationConsumer) {
	s.mu.Lock()
	if s.nodeConsumers == nil {
		s.nodeConsumers = make(map[nodeFnKey]IndicationConsumer)
	}
	s.nodeConsumers[nodeFnKey{assoc, ranFnID}] = c
	s.mu.Unlock()
}

// ClearIndicationConsumerForNode removes a per-(assoc, fn) binding.
func (s *Server) ClearIndicationConsumerForNode(ranFnID uint16, assoc sctp.AssocID) {
	s.mu.Lock()
	delete(s.nodeConsumers, nodeFnKey{assoc, ranFnID})
	s.mu.Unlock()
}

// SetIndicationConsumerForSub binds a consumer to a specific (assoc,
// SubID) so xApps see only their own subscription's Indications.
func (s *Server) SetIndicationConsumerForSub(assoc sctp.AssocID, id SubID, c IndicationConsumer) {
	s.mu.Lock()
	if s.subConsumers == nil {
		s.subConsumers = make(map[subConsumerKey]IndicationConsumer)
	}
	s.subConsumers[subConsumerKey{assoc, id}] = c
	s.mu.Unlock()
}

// ClearIndicationConsumerForSub removes a per-(assoc, SubID) binding.
func (s *Server) ClearIndicationConsumerForSub(assoc sctp.AssocID, id SubID) {
	s.mu.Lock()
	delete(s.subConsumers, subConsumerKey{assoc, id})
	s.mu.Unlock()
}

type nodeFnKey struct {
	Assoc sctp.AssocID
	FnID  uint16
}

type subConsumerKey struct {
	Assoc sctp.AssocID
	ID    SubID
}

// ClearIndicationConsumer removes a previously-registered consumer.
// Called by the Hub when the last xApp for that fn ID unregisters.
func (s *Server) ClearIndicationConsumer(ranFnID uint16) {
	s.mu.Lock()
	delete(s.consumers, ranFnID)
	s.mu.Unlock()
}

// Start binds the SCTP socket and launches the dispatch goroutine.
func (s *Server) Start(ctx context.Context) error {
	s.srv.OnDrop(s.onAssocDrop)
	if err := s.srv.Start(ctx); err != nil {
		return err
	}
	go s.run(ctx)
	return nil
}

// onAssocDrop tears down per-association state when an E2 Node
// disappears: drops the NodeTable entry, fails any pending
// subscription/control outcomes against that association.
func (s *Server) onAssocDrop(assoc sctp.AssocID) {
	// Post EvE2NodeLost to every subscription bound to this assoc
	// BEFORE we wipe the registries — the FSM's onSubscriptionDeleted
	// callback only needs the subID lookup.
	for _, sub := range s.SubscriptionsSnapshot() {
		if sub.Assoc == uint64(assoc) {
			s.subFSM(SubKey(int64(sub.RequestorID), int64(sub.InstanceID))).
				Send(fsm.Event{Type: EvE2NodeLost})
		}
	}
	s.nodes.Drop(assoc)
	s.subs.dropAssoc(assoc)
	s.controls.dropAssoc(assoc)
}

// Stop terminates the server.
func (s *Server) Stop() { s.srv.Close() }

func (s *Server) run(ctx context.Context) {
	frames := s.srv.Frames()
	for {
		select {
		case <-ctx.Done():
			return
		case af, ok := <-frames:
			if !ok {
				return
			}
			pdu, err := DecodePDU(af.Frame.Payload)
			if err != nil {
				s.log.Warnf("[e2ap] decode error from assoc %d: %v", af.Assoc, err)
				continue
			}
			s.tracePDU("received", af.Assoc, af.Frame.StreamID, af.Frame.Payload, nil)
			s.dispatch(af.Assoc, af.Frame.StreamID, pdu)
		}
	}
}

func (s *Server) dispatch(assoc sctp.AssocID, streamID uint16, pdu *DecodedPDU) {
	switch pdu.ProcedureCode {
	case ProcE2Setup:
		if pdu.Present == PresentInitiatingMessage {
			s.handleE2SetupRequest(assoc, streamID, pdu.Body)
		}
	case ProcRICIndication:
		s.handleRICIndication(assoc, pdu)
	case ProcRICSubscription:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleSubscriptionResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			s.handleSubscriptionFailure(assoc, pdu.Body)
		}
	case ProcRICSubscriptionDelete:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleSubscriptionDeleteResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			s.handleSubscriptionDeleteFailure(assoc, pdu.Body)
		}
	case ProcRICSubscriptionModification:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleSubscriptionModificationResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			s.handleSubscriptionModificationFailure(assoc, pdu.Body)
		}
	case ProcRICControl:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleControlAcknowledge(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			s.handleControlFailure(assoc, pdu.Body)
		}
	case ProcReset:
		switch pdu.Present {
		case PresentInitiatingMessage:
			s.handleResetRequest(assoc, streamID, pdu.Body)
		case PresentSuccessfulOutcome:
			s.log.Infof("[e2ap] Reset Acknowledge from assoc %d", assoc)
		}
	case ProcRICServiceUpdate:
		s.handleRICServiceUpdate(assoc, streamID, pdu.Body)
	case ProcE2NodeConfigurationUpdate:
		s.handleE2NodeConfigurationUpdate(assoc, streamID, pdu.Body)
	case ProcE2ConnectionUpdate:
		s.handleE2ConnectionUpdateAck(assoc, pdu.Body)
	case ProcRICSubscriptionDeleteRequired:
		s.handleSubscriptionDeleteRequired(assoc, streamID, pdu.Body)
	case ProcE2Removal:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleE2RemovalResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			s.handleE2RemovalFailure(assoc, pdu.Body)
		}
	case ProcRICSubscriptionModificationRequired:
		s.handleSubscriptionModificationRequired(assoc, streamID, pdu.Body)
	case ProcRICServiceLoadUpdate:
		s.handleRICServiceLoadUpdate(assoc, streamID, pdu.Body)
	case ProcRICServiceLoadStatus:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleRICServiceLoadStatusResponse(assoc, pdu.Body)
		}
	case ProcRICQuery:
		switch pdu.Present {
		case PresentSuccessfulOutcome:
			s.handleRICQueryResponse(assoc, pdu.Body)
		case PresentUnsuccessfulOutcome:
			s.handleRICQueryFailure(assoc, pdu.Body)
		}
	case ProcRICSubscriptionAudit:
		if pdu.Present == PresentSuccessfulOutcome {
			s.handleRICSubscriptionAuditResponse(assoc, pdu.Body)
		}
	case ProcRICSubscriptionStateControl:
		if pdu.Present == PresentSuccessfulOutcome {
			s.handleRICSubscriptionStateControlResponse(assoc, pdu.Body)
		}
	case ProcRICAssistance:
		if pdu.Present == PresentSuccessfulOutcome {
			s.handleRICAssistanceResponse(assoc, pdu.Body)
		}
	case ProcRICAssistanceIndication:
		s.handleRICAssistanceIndication(assoc, pdu.Body)
	case ProcE2ResourceStatusReportingInit:
		if pdu.Present == PresentSuccessfulOutcome {
			s.handleE2ResourceStatusResponse(assoc, pdu.Body)
		}
	case ProcE2ResourceStatusUpdate:
		s.handleE2ResourceStatusUpdate(assoc, pdu.Body)
	case ProcErrorIndication:
		s.log.Warnf("[e2ap] ErrorIndication from assoc %d", assoc)
	default:
		s.log.Warnf("[e2ap] assoc %d unhandled procedureCode=%d", assoc, pdu.ProcedureCode)
	}
}

// handleE2SetupRequest decodes the inbound Setup Request, registers
// the node, and emits E2 Setup Response with the curated accepted
// RAN function list.
func (s *Server) handleE2SetupRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &e2apgen.E2setupRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		s.log.Warnf("[e2ap] decode E2setupRequest from assoc %d: %v", assoc, err)
		return
	}
	var (
		txID       int64
		globalName string
		advertised []ranFunctionRef
	)
	for _, ie := range req.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		case int64(e2apgen.IdGlobalE2nodeID):
			globalName = describeGlobalE2NodeID(ie.Value.GlobalE2nodeID)
		case int64(e2apgen.IdRANfunctionsAdded):
			if ie.Value.RANfunctionsList != nil {
				for _, fn := range *ie.Value.RANfunctionsList {
					if item := fn.Value.RANfunctionItem; item != nil {
						advertised = append(advertised, ranFunctionRef{
							ID:       uint16(int64(item.RanFunctionID)),
							Revision: uint16(int64(item.RanFunctionRevision)),
						})
					}
				}
			}
		}
	}

	accepted := s.filterAcceptedFns(advertised)
	logpkg.Module(s.log, "e2ap.setup").Infof("E2SetupRequest RX received from=E2-node to=RIC %s association_id=%d node=%q %s stream=%d next=RAN-function-admission", s.srv.Endpoints(assoc), assoc, globalName, protocolmeta.E2SetupRequestSummary(req), streamID)
	s.nodes.Track(assoc)

	// If the mandatory configured admission list and the node advertisement do
	// not intersect, fail setup using the generated codec's named
	// RanFunctionNotSupported cause. No numeric cause value is invented here.
	if len(accepted) == 0 {
		s.log.Warnf("[e2ap] E2 Setup from assoc %d: no admissible RAN functions (advertised=%v whitelist=%v)",
			assoc, advertised, s.cfg.AcceptedRANFunctions)
		s.sendE2SetupFailure(assoc, streamID, txID, causeRANFunctionNotSupported())
		return
	}
	acceptedIDs := make([]uint16, 0, len(accepted))
	for _, fn := range accepted {
		acceptedIDs = append(acceptedIDs, fn.ID)
	}
	s.nodes.Bind(assoc, globalName, acceptedIDs)
	s.log.Infof("[e2ap] E2 Setup from assoc %d gNB=%q txID=%d advertised=%v accepted=%v",
		assoc, globalName, txID, advertised, accepted)

	resp := buildE2SetupResponse(txID, s.ric, accepted)
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcE2Setup, CriticalityReject, resp)
	if err != nil {
		s.log.Warnf("[e2ap] encode E2 Setup Response: %v", err)
		return
	}
	if err := s.sendLogged(assoc, streamID, enc); err != nil {
		s.log.Warnf("[e2ap] send E2 Setup Response to assoc %d: %v", assoc, err)
	} else {
		logpkg.Module(s.log, "e2ap.setup").Infof("E2SetupResponse TX queued from=RIC to=E2-node %s association_id=%d node=%q transaction_id=%d accepted_functions=%v stream=%d wire_bytes=%d peer_receipt=not-observed", s.srv.Endpoints(assoc), assoc, globalName, txID, accepted, streamID, len(enc))
	}
}

// sendE2SetupFailure emits the E2 Setup Failure PDU.
func (s *Server) sendE2SetupFailure(assoc sctp.AssocID, streamID uint16, txID int64, cause *e2apgen.Cause) {
	fail := &e2apgen.E2setupFailure{}
	tx := e2apgen.TransactionID(txID)
	fail.ProtocolIEs = append(fail.ProtocolIEs, e2apgen.E2setupFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdTransactionID),
		Criticality: e2apgen.Criticality(CriticalityReject),
		Value: e2apgen.E2setupFailureIEsValue{
			Present:       e2apgen.E2setupFailureIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	fail.ProtocolIEs = append(fail.ProtocolIEs, e2apgen.E2setupFailureIEsEntry{
		Id:          e2apgen.ProtocolIEID(e2apgen.IdCause),
		Criticality: e2apgen.Criticality(CriticalityIgnore),
		Value: e2apgen.E2setupFailureIEsValue{
			Present: e2apgen.E2setupFailureIEsValuePresentCause,
			Cause:   cause,
		},
	})
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcE2Setup, CriticalityReject, fail)
	if err != nil {
		s.log.Warnf("[e2ap] encode E2 Setup Failure: %v", err)
		return
	}
	if err := s.sendLogged(assoc, streamID, enc); err != nil {
		s.log.Warnf("[e2ap] send E2 Setup Failure to assoc %d: %v", assoc, err)
	}
}

// causeRANFunctionNotSupported uses the checked-in generated ASN.1 enum.
func causeRANFunctionNotSupported() *e2apgen.Cause {
	v := e2apgen.CauseRICservice_RanFunctionNotSupported
	return &e2apgen.Cause{
		Present:    e2apgen.CausePresentRicService,
		RicService: &v,
	}
}

// filterAcceptedFns intersects the advertised RANFunctionIDs with the
// mandatory deployment-owned admission list while preserving each node-
// supplied revision for the setup response.
func (s *Server) filterAcceptedFns(advertised []ranFunctionRef) []ranFunctionRef {
	allow := make(map[uint16]struct{}, len(s.cfg.AcceptedRANFunctions))
	for _, id := range s.cfg.AcceptedRANFunctions {
		allow[id] = struct{}{}
	}
	out := make([]ranFunctionRef, 0, len(advertised))
	for _, fn := range advertised {
		if _, ok := allow[fn.ID]; ok {
			out = append(out, fn)
		}
	}
	return out
}

// handleRICIndication routes the indication to the registered
// per-RANFunctionID consumer. Decoding into typed E2SM payloads is
// the consumer's job.
func (s *Server) handleRICIndication(assoc sctp.AssocID, pdu *DecodedPDU) {
	// We don't decode the inner RICindication PDU here — that's the
	// consumer's job. But we need the RANFunctionID to route, which
	// requires decoding at least one IE. Parse the body partially.
	ind := &e2apgen.RICindication{}
	if err := ind.UnmarshalAPER(pdu.Body); err != nil {
		s.log.Warnf("[e2ap] decode RICindication from assoc %d: %v", assoc, err)
		return
	}
	var (
		ranFnID uint16
		subID   SubID
	)
	for _, ie := range ind.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(e2apgen.IdRANfunctionID):
			if ie.Value.RANfunctionID != nil {
				ranFnID = uint16(int64(*ie.Value.RANfunctionID))
			}
		case int64(e2apgen.IdRICrequestID):
			if ie.Value.RICrequestID != nil {
				subID = SubID{
					RequestorID: uint16(ie.Value.RICrequestID.RicRequestorID),
					InstanceID:  uint16(ie.Value.RICrequestID.RicInstanceID),
				}
			}
		}
	}
	// Routing priority: (assoc, subID) → (assoc, fnID) → fnID.
	s.mu.RLock()
	c := s.subConsumers[subConsumerKey{assoc, subID}]
	if c == nil {
		c = s.nodeConsumers[nodeFnKey{assoc, ranFnID}]
	}
	if c == nil {
		c = s.consumers[ranFnID]
	}
	s.mu.RUnlock()
	if c == nil {
		s.log.Warnf("[e2ap] indication assoc=%d fn=%d sub=%+v: no consumer", assoc, ranFnID, subID)
		return
	}
	c.OnIndication(assoc, pdu)
}

// describeGlobalE2NodeID renders a short human-readable label
// (e.g. "gNB:00f110/12345/7"). Best-effort — we read the PLMN + the
// gNB-ID bits where present and stringify; unknown shapes return "?".
func describeGlobalE2NodeID(g *e2apgen.GlobalE2nodeID) string {
	if g == nil {
		return ""
	}
	switch g.Present {
	case e2apgen.GlobalE2nodeIDPresentGNB:
		if g.GNB == nil {
			return "gNB:?"
		}
		plmn := fmt.Sprintf("%x", []byte(g.GNB.GlobalGNBID.PlmnId))
		var gnbid string
		if g.GNB.GlobalGNBID.GnbId.GnbID != nil {
			b := g.GNB.GlobalGNBID.GnbId.GnbID.Bytes
			gnbid = fmt.Sprintf("%x", b)
		}
		if g.GNB.GNBDUID != nil {
			return fmt.Sprintf("gNB:%s/%s/%d", plmn, gnbid, int64(*g.GNB.GNBDUID))
		}
		return fmt.Sprintf("gNB:%s/%s", plmn, gnbid)
	case e2apgen.GlobalE2nodeIDPresentEnGNB:
		return "en-gNB:?"
	case e2apgen.GlobalE2nodeIDPresentNgENB:
		return "ng-eNB:?"
	case e2apgen.GlobalE2nodeIDPresentENB:
		return "eNB:?"
	}
	return "?"
}

// sctpLog adapts our Logger to the sctp.Logger interface.
type sctpLog struct{ Logger }

func (l sctpLog) Infof(f string, a ...any)  { l.Logger.Infof(f, a...) }
func (l sctpLog) Warnf(f string, a ...any)  { l.Logger.Warnf(f, a...) }
func (l sctpLog) Errorf(f string, a ...any) { l.Logger.Errorf(f, a...) }
