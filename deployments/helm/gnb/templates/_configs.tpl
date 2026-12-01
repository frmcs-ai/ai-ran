{{/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */}}
{{/*
  Per-NF YAML configs. Peer endpoints resolve to release-scoped
  Service DNS (<release>-<nf>), so a single `helm install` wires
  F1 / F1-U / E1 / E2 / A1 consistently — no hard-coded IPs to drift.
  Binds are 0.0.0.0 (each NF is its own pod IP) on spec ports.
  Called as: include "gnb.config.<nf>" $
*/}}

{{- define "gnb.config.ric" -}}
instance_id: {{ .Values.ric.instanceID | quote }}
log_level: {{ .Values.ric.logging.level | quote }}
log_format: {{ .Values.ric.logging.format | quote }}
log_module_levels: {{ .Values.ric.logging.moduleLevels | toJson }}
log_file: {{ .Values.ric.logging.file | quote }}
log_max_bytes: {{ .Values.ric.logging.maxBytes }}
log_max_backups: {{ .Values.ric.logging.maxBackups }}
log_ring_entries: {{ .Values.ric.logging.ringEntries }}
diagnostics:
{{ toYaml .Values.ric.diagnostics | nindent 2 }}
e2ap:
  enable: {{ .Values.ric.e2ap.enable }}
  bind_addr: {{ printf "%s:%v" .Values.ric.e2ap.bindHost .Values.ports.e2 | quote }}
  # Exact generated-codec wire fields; do not infer these octets from the
  # process-level display identity without a checked-in normative mapping.
  plmn_identity_hex: {{ .Values.ric.e2ap.plmnIdentityHex | quote }}
  ric_id: {{ .Values.ric.e2ap.ricID }}
  ppid: {{ .Values.ric.e2ap.ppid }}
  sctp_streams: {{ .Values.ric.e2ap.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_max_associations: {{ .Values.ric.e2ap.maxAssociations }}
  subscription_timeout: {{ .Values.ric.e2ap.subscriptionTimeout }}
  subscription_delete_timeout: {{ .Values.ric.e2ap.subscriptionDeleteTimeout }}
  subscription_fsm_queue_entries: {{ .Values.ric.e2ap.subscriptionFSMQueueEntries }}
  accepted_ran_functions: {{ .Values.ric.e2ap.acceptedRANFunctions | toJson }}
service_models:
{{ toYaml .Values.ric.serviceModels | nindent 2 }}
xapp:
{{ toYaml .Values.ric.xapp | nindent 2 }}

conflict:
{{ toYaml .Values.ric.conflict | nindent 2 }}

a1:
{{ toYaml .Values.ric.a1 | nindent 2 }}
oam:
{{ toYaml .Values.ric.oam | nindent 2 }}
{{- end -}}

{{- define "gnb.config.ocu-cp" -}}
log_level: {{ .Values.ocuCp.logging.level }}
log_format: {{ .Values.ocuCp.logging.format }}
log_module_levels: {{ .Values.ocuCp.logging.moduleLevels | toJson }}
log_file: {{ .Values.ocuCp.logging.file }}
log_ring_entries: {{ .Values.ocuCp.logging.ringEntries }}
log_file_max_bytes: {{ .Values.ocuCp.logging.fileMaxBytes }}
log_file_max_backups: {{ .Values.ocuCp.logging.fileMaxBackups }}

diagnostics:
  schema_version: {{ .Values.ocuCp.diagnostics.schemaVersion }}
  enabled: {{ .Values.ocuCp.diagnostics.enabled }}

# The RRC procedure guards, the orchestrator policy and the NG Setup
# content are the O1 datastore (files/ocu-cp-o1-cm.json), not startup
# configuration (ocu/internal/config/o1scope.go).
rrc:
  fsm_queue_entries: {{ .Values.ocuCp.rrc.fsmQueueEntries }}

ngap:
  enable: {{ .Values.ocuCp.ngap.enable }}
  sctp_streams: {{ .Values.ocuCp.ngap.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
  sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
  sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
  sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
  sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
  sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
  setup_response_timeout: {{ .Values.ocuCp.ngap.setupResponseTimeout }}
  fsm_queue_entries: {{ .Values.ocuCp.ngap.fsmQueueEntries }}
  ue_timers:
    initial_context_setup_timeout: {{ .Values.ocuCp.ngap.ueTimers.initialContextSetupTimeout }}
    context_release_timeout: {{ .Values.ocuCp.ngap.ueTimers.contextReleaseTimeout }}
    context_modification_timeout: {{ .Values.ocuCp.ngap.ueTimers.contextModificationTimeout }}
    fsm_queue_entries: {{ .Values.ocuCp.ngap.ueTimers.fsmQueueEntries }}
xnap:
  enable: {{ .Values.ocuCp.xnap.enable }}
  sctp_streams: {{ .Values.ocuCp.xnap.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
  sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
  sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
  sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
  sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
  sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
  setup_response_timeout: {{ .Values.ocuCp.xnap.setupResponseTimeout }}
  fsm_queue_entries: {{ .Values.ocuCp.xnap.fsmQueueEntries }}
  handover_timers:
    preparation_timeout: {{ .Values.ocuCp.xnap.handoverTimers.preparationTimeout }}
    execution_timeout: {{ .Values.ocuCp.xnap.handoverTimers.executionTimeout }}
    fsm_queue_entries: {{ .Values.ocuCp.xnap.handoverTimers.fsmQueueEntries }}
  local_addr: {{ .Values.ocuCp.xnap.localAddr | quote }}
  up_transport_addr: {{ .Values.ocuCp.xnap.upTransportAddr | quote }}
f1ap:
  enable: {{ .Values.ocuCp.f1.enable }}
  rrc_version_enhanced: {{ .Values.ocuCp.f1.rrcVersionEnhanced | toJson }}
  sctp_streams: {{ .Values.ocuCp.f1.sctpStreams }}
  dscp: {{ .Values.ocuCp.f1.dscp }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_max_associations: {{ .Values.sctp.maxAssociations }}
  ue_timers:
    setup_timeout: {{ .Values.ocuCp.f1.ueTimers.setupTimeout }}
    release_timeout: {{ .Values.ocuCp.f1.ueTimers.releaseTimeout }}
    modification_timeout: {{ .Values.ocuCp.f1.ueTimers.modificationTimeout }}
    fsm_queue_entries: {{ .Values.ocuCp.f1.ueTimers.fsmQueueEntries }}
  bind_addr: {{ printf "%s:%v" .Values.ocuCp.f1.bindHost .Values.ports.f1c | quote }}
e1ap:
  enable: {{ .Values.ocuCp.e1.enable }}
  sctp_streams: {{ .Values.ocuCp.e1.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_max_associations: {{ .Values.sctp.maxAssociations }}
  setup_response_timeout: {{ .Values.ocuCp.e1.setupResponseTimeout }}
  fsm_queue_entries: {{ .Values.ocuCp.e1.fsmQueueEntries }}
  bearer_timers:
    setup_timeout: {{ .Values.ocuCp.e1.bearerTimers.setupTimeout }}
    modification_timeout: {{ .Values.ocuCp.e1.bearerTimers.modificationTimeout }}
    release_timeout: {{ .Values.ocuCp.e1.bearerTimers.releaseTimeout }}
    fsm_queue_entries: {{ .Values.ocuCp.e1.bearerTimers.fsmQueueEntries }}
  role: {{ .Values.ocuCp.e1.role }}
  local_addr: {{ printf "%s:%v" .Values.ocuCp.e1.bindHost .Values.ports.e1 | quote }}
e2ap:
  enable: {{ .Values.ocuCp.e2.enable }}
  ric: [{{ printf "%s-%s:%v" .Release.Name .Values.ocuCp.e2.ricServiceSuffix .Values.ports.e2 | quote }}]
  local_addr: {{ .Values.ocuCp.e2.localAddr | quote }}
  sctp_streams: {{ .Values.ocuCp.e2.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
  sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
  sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
  sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
  sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
  sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
  procedure_timeout: {{ .Values.ocuCp.e2.procedureTimeout }}
  fsm_queue_entries: {{ .Values.ocuCp.e2.fsmQueueEntries }}
  kpm_indication_period: {{ .Values.ocuCp.e2.kpmIndicationPeriod }}
  ran_functions:
{{ toYaml .Values.ocuCp.e2.ranFunctions | nindent 4 }}
oam:
{{ toYaml .Values.ocuCp.oam | nindent 2 }}
{{- end -}}

{{- define "gnb.config.ocu-up" -}}
log_level: {{ .Values.ocuUp.logging.level }}
log_format: {{ .Values.ocuUp.logging.format }}
log_module_levels: {{ .Values.ocuUp.logging.moduleLevels | toJson }}
log_file: {{ .Values.ocuUp.logging.file }}
log_ring_entries: {{ .Values.ocuUp.logging.ringEntries }}
log_file_max_bytes: {{ .Values.ocuUp.logging.fileMaxBytes }}
log_file_max_backups: {{ .Values.ocuUp.logging.fileMaxBackups }}
diagnostics:
  schema_version: {{ .Values.ocuUp.diagnostics.schemaVersion }}
  enabled: {{ .Values.ocuUp.diagnostics.enabled }}
runtime:
  cu_up_counter_check_interval: {{ .Values.ocuUp.runtime.counterCheckInterval }}
  cu_up_cmd_ring_slots: {{ .Values.ocuUp.runtime.cmdRingSlots }}
  cu_up_event_ring_slots: {{ .Values.ocuUp.runtime.eventRingSlots }}
  cu_up_dl_in_ring_slots: {{ .Values.ocuUp.runtime.dlInRingSlots }}
  cu_up_ul_out_ring_slots: {{ .Values.ocuUp.runtime.ulOutRingSlots }}
  cu_up_f1u_rx_ring_slots: {{ .Values.ocuUp.runtime.f1uRxRingSlots }}
  cu_up_n3_rx_ring_slots: {{ .Values.ocuUp.runtime.n3RxRingSlots }}
  cu_up_max_active_ues: {{ .Values.ocuUp.runtime.maxActiveUEs }}
  cu_up_ring_slot_bytes: {{ .Values.ocuUp.runtime.ringSlotBytes }}
  cu_up_max_user_plane_sdu_bytes: {{ .Values.ocuUp.runtime.maxUserPlaneSDUBytes }}
  cu_up_teid_table_entries: {{ .Values.ocuUp.runtime.teidTableEntries }}
  cu_up_teid_allocation_attempts: {{ .Values.ocuUp.runtime.teidAllocationAttempts }}
  cu_up_pdcp_tx_slots: {{ .Values.ocuUp.runtime.pdcpTXSlots }}
  cu_up_pdcp_rx_slots: {{ .Values.ocuUp.runtime.pdcpRXSlots }}
  cu_up_pdcp_control_bitmap_bytes: {{ .Values.ocuUp.runtime.pdcpControlBitmapBytes }}
  cu_up_pdcp_codec_scratch_overhead_bytes: {{ .Values.ocuUp.runtime.pdcpCodecScratchOverheadBytes }}
  cu_up_l2_delivery_batch: {{ .Values.ocuUp.runtime.l2DeliveryBatch }}
  cu_up_l2_idle_nanoseconds: {{ .Values.ocuUp.runtime.l2IdleNanoseconds }}
  cu_up_gtpu_datagram_bytes: {{ .Values.ocuUp.runtime.gtpuDatagramBytes }}
  cu_up_sdap_max_drbs_per_session: {{ .Values.ocuUp.runtime.sdapMaxDRBsPerSession }}
  cu_up_pdcp_max_entities_per_ue: {{ .Values.ocuUp.runtime.pdcpMaxEntitiesPerUE }}
  cu_up_sdap_max_sessions_per_ue: {{ .Values.ocuUp.runtime.sdapMaxSessionsPerUE }}

e1ap:
  enable: {{ .Values.ocuUp.e1.enable }}
  sctp_streams: {{ .Values.ocuUp.e1.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
  sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
  sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
  sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
  sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
  sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
  setup_response_timeout: {{ .Values.ocuUp.e1.setupResponseTimeout }}
  fsm_queue_entries: {{ .Values.ocuUp.e1.fsmQueueEntries }}
  bearer_timers:
    setup_timeout: {{ .Values.ocuUp.e1.bearerTimers.setupTimeout }}
    modification_timeout: {{ .Values.ocuUp.e1.bearerTimers.modificationTimeout }}
    release_timeout: {{ .Values.ocuUp.e1.bearerTimers.releaseTimeout }}
    fsm_queue_entries: {{ .Values.ocuUp.e1.bearerTimers.fsmQueueEntries }}
  role: {{ .Values.ocuUp.e1.role }}
  cu_cp: [{{ printf "%s-%s:%v" .Release.Name .Values.ocuUp.e1.cuCPServiceSuffix .Values.ports.e1 | quote }}]
  local_addr: {{ .Values.ocuUp.e1.localAddr | quote }}
e2ap:
  enable: {{ .Values.ocuUp.e2.enable }}
  ric: [{{ printf "%s-%s:%v" .Release.Name .Values.ocuUp.e2.ricServiceSuffix .Values.ports.e2 | quote }}]
  local_addr: {{ .Values.ocuUp.e2.localAddr | quote }}
  sctp_streams: {{ .Values.ocuUp.e2.sctpStreams }}
  sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
  sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
  sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
  sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
  sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
  sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
  sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
  sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
  sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
  sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
  procedure_timeout: {{ .Values.ocuUp.e2.procedureTimeout }}
  fsm_queue_entries: {{ .Values.ocuUp.e2.fsmQueueEntries }}
  kpm_indication_period: {{ .Values.ocuUp.e2.kpmIndicationPeriod }}
  ran_functions:
{{ toYaml .Values.ocuUp.e2.ranFunctions | nindent 4 }}
gtpu:
  f1u_bind_addr: "{{ .Values.ocuUp.gtpu.f1uBindHost }}:{{ .Values.ports.f1u }}"
  f1u_peer_port: {{ .Values.ocuUp.gtpu.f1uPeerPort }}
  n3_bind_addr: {{ .Values.ocuUp.gtpu.n3BindAddr | quote }}
  n3_peer_port: {{ .Values.ocuUp.gtpu.n3PeerPort }}
  keepalive_enabled: {{ .Values.ocuUp.gtpu.keepaliveEnabled }}
  keepalive_poll_ms: {{ .Values.ocuUp.gtpu.keepalivePollMS }}
  keepalive_echo_period_ms: {{ .Values.ocuUp.gtpu.keepaliveEchoPeriodMS }}
  keepalive_miss_threshold: {{ .Values.ocuUp.gtpu.keepaliveMissThreshold }}
  keepalive_max_peers: {{ .Values.ocuUp.gtpu.keepaliveMaxPeers }}
oam:
{{ toYaml .Values.ocuUp.oam | nindent 2 }}
{{- end -}}

{{- define "gnb.config.odu" -}}
log_level: {{ .Values.odu.logging.level | quote }}
log_format: {{ .Values.odu.logging.format | quote }}
log_module_levels: {{ toJson .Values.odu.logging.moduleLevels }}
c_log_module_levels: {{ toJson .Values.odu.logging.cModuleLevels }}
log_file: {{ .Values.odu.logging.file | quote }}
log_file_max_bytes: {{ .Values.odu.logFileMaxBytes }}
log_file_max_backups: {{ .Values.odu.logFileMaxBackups }}
log_ring_entries: {{ .Values.odu.logRingEntries }}
diagnostics:
  schema_version: {{ .Values.odu.diagnostics.schemaVersion | quote }}
  enabled: {{ .Values.odu.diagnostics.enabled }}
access:
  pending_ra_entries: {{ .Values.odu.access.pendingRAEntries }}
  pending_ra_ttl: {{ .Values.odu.access.pendingRATTL }}
  drb_logical_channel:
    lcid_offset: {{ .Values.odu.access.drbLogicalChannel.lcidOffset }}
    default_lcg: {{ .Values.odu.access.drbLogicalChannel.defaultLCG }}
    default_priority: {{ .Values.odu.access.drbLogicalChannel.defaultPriority }}
    non_gbr_pbr_kbps: {{ .Values.odu.access.drbLogicalChannel.nonGBRPBRKbps }}
    bucket_size_duration_ms: {{ .Values.odu.access.drbLogicalChannel.bucketSizeDurationMS }}
    five_qi_rules: {{ toJson .Values.odu.access.drbLogicalChannel.fiveQIRules }}
  drb_rlc:
    am:
      sn_field_length: {{ .Values.odu.access.drbRLC.am.snFieldLength }}
      t_reassembly_ms: {{ .Values.odu.access.drbRLC.am.tReassemblyMS }}
      t_poll_retransmit_ms: {{ .Values.odu.access.drbRLC.am.tPollRetransmitMS }}
      t_status_prohibit_ms: {{ .Values.odu.access.drbRLC.am.tStatusProhibitMS }}
      poll_pdu: {{ .Values.odu.access.drbRLC.am.pollPDU }}
      poll_byte_bytes: {{ .Values.odu.access.drbRLC.am.pollByteBytes }}
      max_retx_threshold: {{ .Values.odu.access.drbRLC.am.maxRetxThreshold }}
    um_bidirectional:
      sn_field_length: {{ .Values.odu.access.drbRLC.umBidirectional.snFieldLength }}
      t_reassembly_ms: {{ .Values.odu.access.drbRLC.umBidirectional.tReassemblyMS }}

pm:
  tick_interval: {{ .Values.odu.pm.tickInterval }}
  buffer_length: {{ .Values.odu.pm.bufferLength }}
  meas_info_id: {{ .Values.odu.pm.measInfoID | quote }}
  meas_object_ldn: {{ .Values.odu.pm.measObjectLDN | quote }}
  subscriber_queue_entries: {{ .Values.odu.pm.subscriberQueueEntries }}
  file_dir: {{ .Values.odu.pm.fileDir | quote }}
  file_prefix: {{ .Values.odu.pm.filePrefix | quote }}
  vendor: {{ .Values.odu.pm.vendor | quote }}
  dn_prefix: {{ .Values.odu.pm.dnPrefix | quote }}
  mkdirs: {{ .Values.odu.pm.mkdirs }}
bridge:
  hot_cores: {{ toJson .Values.odu.bridge.hotCores }}
  socket_mem_mb: {{ toJson .Values.odu.bridge.socketMemMB }}
  huge_dir: {{ .Values.odu.bridge.hugeDir | quote }}
  file_prefix: {{ .Values.odu.bridge.filePrefix | quote }}
  memory_backend: {{ .Values.odu.bridge.memoryBackend | quote }}
  cmd_ring_slots: {{ .Values.odu.bridge.cmdRingSlots }}
  event_ring_slots: {{ .Values.odu.bridge.eventRingSlots }}
  slot_ring_slots: {{ .Values.odu.bridge.slotRingSlots }}
  f1u_rx_ring_slots: {{ .Values.odu.bridge.f1uRxRingSlots }}
  l2_max_catchup_slots: {{ .Values.odu.bridge.l2MaxCatchupSlots }}
  worker_idle_sleep_us: {{ .Values.odu.bridge.workerIdleSleepUS }}
  shutdown_drain_timeout_ms: {{ .Values.odu.bridge.shutdownDrainTimeoutMS }}
  shutdown_drain_poll_us: {{ .Values.odu.bridge.shutdownDrainPollUS }}
  f1u_ddds_period_ms: {{ .Values.odu.bridge.f1uDDDSPeriodMS }}
  f1u_desired_buffer_bytes: {{ .Values.odu.bridge.f1uDesiredBufferBytes }}
  ra_load_window_ms: {{ .Values.odu.bridge.raLoadWindowMS }}
  gtp_keepalive_enabled: {{ .Values.odu.bridge.gtpKeepaliveEnabled }}
  gtp_keepalive_poll_ms: {{ .Values.odu.bridge.gtpKeepalivePollMS }}
  gtp_keepalive_echo_period_ms: {{ .Values.odu.bridge.gtpKeepaliveEchoPeriodMS }}
  gtp_keepalive_miss_threshold: {{ .Values.odu.bridge.gtpKeepaliveMissThreshold }}
  nfapi_phy_supports_srs: {{ .Values.odu.bridge.nfapiPhySupportsSRS }}
  nfapi_phy_supports_csi_rs: {{ .Values.odu.bridge.nfapiPhySupportsCSIRS }}
  nfapi_phy_supports_pucch: {{ .Values.odu.bridge.nfapiPhySupportsPUCCH }}
  ul_stats_log_every_pdus: {{ .Values.odu.bridge.ulStatsLogEveryPDUs }}
  oai_stats_log_period_frames: {{ .Values.odu.bridge.oaiStatsLogPeriodFrames }}
  emit_timing_log_every_errors: {{ .Values.odu.bridge.emitTimingLogEveryErrors }}
management:
  protocols:
    f1:
      enable: {{ .Values.odu.f1.enable }}
      local_addr: {{ .Values.odu.f1.localAddr | quote }}
      cu: ["{{ .Release.Name }}-{{ .Values.odu.f1.cuServiceName }}:{{ .Values.ports.f1c }}"]
      sctp_streams: {{ .Values.odu.f1.sctpStreams }}
      dscp: {{ .Values.odu.f1.dscp }}
      sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
      sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
      sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
      sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
      sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
      sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
      sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
      sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
      sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
      sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
      rrc_version_enhanced: {{ .Values.odu.f1.rrcVersionEnhanced | toJson }}
      proc_timeout_secs: {{ .Values.odu.f1.procTimeoutSecs }}
      setup_max_retries: {{ .Values.odu.f1.setupMaxRetries }}
      setup_backoff_secs: {{ .Values.odu.f1.setupBackoffSecs }}
      setup_backoff_max_secs: {{ .Values.odu.f1.setupBackoffMaxSecs }}
      setup_missing_time_to_wait_secs: {{ .Values.odu.f1.setupMissingTimeToWaitSecs }}
      fsm_queue_entries: {{ .Values.odu.f1.fsmQueueEntries }}
      ue_fsm_queue_entries: {{ .Values.odu.f1.ueFSMQueueEntries }}
      ue_ctx_setup_timeout_secs: {{ .Values.odu.f1.ueContextSetupTimeoutSecs }}
      ue_ctx_mod_timeout_secs: {{ .Values.odu.f1.ueContextModificationTimeoutSecs }}
      ue_ctx_release_timeout_secs: {{ .Values.odu.f1.ueContextReleaseTimeoutSecs }}
      graceful_stop_wait_secs: {{ .Values.odu.f1.gracefulStopWaitSecs }}
    e2:
      enable: {{ .Values.odu.e2.enable }}
      ric: ["{{ .Release.Name }}-{{ .Values.odu.e2.ricServiceName }}:{{ .Values.ports.e2 }}"]
      local_addr: {{ .Values.odu.e2.localAddr | quote }}
      sctp_streams: {{ .Values.odu.e2.sctpStreams }}
      sctp_receive_fragment_bytes: {{ .Values.sctp.receiveFragmentBytes }}
      sctp_max_message_bytes: {{ .Values.sctp.maxMessageBytes }}
      sctp_receive_queue_entries: {{ .Values.sctp.receiveQueueEntries }}
      sctp_send_queue_entries: {{ .Values.sctp.sendQueueEntries }}
      sctp_dial_timeout: {{ .Values.sctp.dialTimeout }}
      sctp_reconnect_min: {{ .Values.sctp.reconnectMin }}
      sctp_reconnect_max: {{ .Values.sctp.reconnectMax }}
      sctp_reconnect_factor: {{ .Values.sctp.reconnectFactor }}
      sctp_reconnect_jitter_min_factor: {{ .Values.sctp.reconnectJitterMinFactor }}
      sctp_reconnect_reset_after: {{ .Values.sctp.reconnectResetAfter }}
      kpm_header:
        sender_name: {{ .Values.odu.e2.kpmSenderName | quote }}
        sender_type: {{ .Values.odu.e2.kpmSenderType | quote }}
        vendor_name: {{ .Values.odu.e2.kpmVendorName | quote }}
      procedure_timeout: {{ .Values.odu.e2.procedureTimeout }}
      fsm_queue_entries: {{ .Values.odu.e2.fsmQueueEntries }}
      subscription_timeout: {{ .Values.odu.e2.subscriptionTimeout }}
      subscription_delete_timeout: {{ .Values.odu.e2.subscriptionDeleteTimeout }}
      subscription_fsm_queue_entries: {{ .Values.odu.e2.subscriptionFSMQueueEntries }}
      graceful_stop_wait: {{ .Values.odu.e2.gracefulStopWait }}
      setup_missing_time_to_wait: {{ .Values.odu.e2.setupMissingTimeToWait }}
      ran_functions:
{{ toYaml .Values.odu.e2.ranFunctions | nindent 8 }}
    o1:
      enable: {{ .Values.odu.o1.enable }}
      store_path: {{ .Values.odu.o1.storePath }}
      rest_enable: {{ .Values.odu.o1.restEnable }}
      fm_forwarder_enable: {{ .Values.odu.o1.fmForwarderEnable }}
      max_frame_bytes: {{ .Values.odu.o1.maxFrameBytes }}
      session_notification_queue_entries: {{ .Values.odu.o1.sessionNotificationQueueEntries }}
      rest_max_header_bytes: {{ .Values.odu.o1.restMaxHeaderBytes }}
      rest_metrics_node_identity: {{ .Values.odu.o1.restMetricsNodeIdentity | quote }}
    e3:
      enable: {{ .Values.odu.e3.enable }}
      lake_ul_tb_ring_bytes: {{ .Values.odu.e3.lakeULTBRingBytes }}
nfapi:
  enabled: {{ .Values.odu.nfapi.enabled }}
  phy_id: {{ .Values.odu.nfapi.phyID }}
  pnf_phy_id: {{ .Values.odu.nfapi.pnfPhyID }}
  peer_profile: {{ .Values.odu.nfapi.peerProfile | quote }}
  p5_listen_addr: {{ .Values.odu.nfapi.p5ListenAddr | quote }}
  p5_max_associations: {{ .Values.odu.nfapi.p5MaxAssociations }}
  p5_ppid: {{ .Values.odu.nfapi.p5PPID }}
  p7_vnf_addr: {{ .Values.odu.nfapi.p7VNFAddr | quote }}
  p5_response_timeout: {{ .Values.odu.nfapi.p5ResponseTimeout }}
  p5_start_response_timeout: {{ .Values.odu.nfapi.p5StartResponseTimeout }}
  pnf_phy_config: {{ .Values.odu.nfapi.pnfPhyConfig | quote }}
  p7_external: {{ .Values.odu.nfapi.p7External }}
  p7_bind_addr: {{ .Values.odu.nfapi.p7BindAddr | quote }}
  p7_peer_addr: {{ .Values.odu.nfapi.p7PeerAddr | quote }}
  p7_peer_port: {{ .Values.odu.nfapi.p7PeerPort }}
  p7_bind_port: {{ .Values.odu.nfapi.p7BindPort }}
  slot_advance: {{ .Values.odu.nfapi.slotAdvance }}
  timing_window: {{ .Values.odu.nfapi.timingWindow }}
  timing_info_mode: {{ .Values.odu.nfapi.timingInfoMode }}
  timing_info_period: {{ .Values.odu.nfapi.timingInfoPeriod }}
{{- if not .Values.odu.nfapi.p7External }}
  internal_phy_pending_entries: {{ .Values.odu.nfapi.internalPhyPendingEntries }}
{{- end }}
  bch_payload_flag: {{ .Values.odu.nfapi.bchPayloadFlag }}
  mib: {{ .Values.odu.nfapi.mib }}
  beam_ids: {{ toJson .Values.odu.nfapi.beamIDs }}
  rssi_measurement: {{ .Values.odu.nfapi.rssiMeasurement }}
  vendor_tag_f002: {{ .Values.odu.nfapi.vendorTagF002 }}
  vendor_tag_a002: {{ .Values.odu.nfapi.vendorTagA002 }}
gtpu:
  f1u_bind_addr: {{ .Values.odu.gtpu.f1uBindAddr | quote }}
  f1u_peer_port: {{ .Values.odu.gtpu.f1uPeerPort }}
webservice:
  enabled: {{ .Values.odu.webservice.enabled }}
  listen_addr: {{ .Values.odu.webservice.listenAddr | quote }}
  log_default_entries: {{ .Values.odu.webservice.logDefaultEntries }}
  log_max_entries: {{ .Values.odu.webservice.logMaxEntries }}

# The cell (identity, radio, broadcast, dedicated RRC, scheduler, DRB and
# slice policies) is not startup configuration: it is the O1 datastore the
# chart seeds from files/odu-o1-cm.json (odu/internal/config/o1scope.go).
{{- end -}}

{{- define "gnb.config.smo" -}}
{{ tpl .Values.smo.config . }}
{{- end -}}
