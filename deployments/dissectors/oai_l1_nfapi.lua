-- Copyright (c) 2026 MakeMyTechnology. All rights reserved.
-- OAI nFAPI profile: the OpenAirInterface PNF/VNF framing and the nFAPI-layer
-- messages, NOT the NVIDIA SCF FAPI framing (nvIPC, little-endian).
--
-- Every layout below is taken from the OAI open-nFAPI sources that produce the
-- bytes (paths relative to openairinterface5g/nfapi/open-nFAPI):
--   framing      nfapi/src/nfapi_nr_p5.c nfapi_nr_p5_message_pack (10-byte P5
--                header; length excludes the header), nfapi/src/nfapi_nr_p7.c
--                nfapi_nr_p7_message_pack (18-byte P7 header; length includes
--                the header), nfapi/public_inc/nfapi_interface.h
--                NFAPI_P7_SET_MSS (more<<15 | segment<<8 | sequence)
--   checksum     nfapi/src/nfapi_nr_p7.c nfapi_nr_calculate_checksum: zlib
--                CRC-32 over bytes [0,10), four zero bytes, bytes [18,len),
--                then bitwise NOT; the transmit timestamp is not covered
--   reassembly   pnf/src/pnf_p7.c pnf_handle_p7_message: segment 0 keeps its
--                header, later segments contribute their bodies, all keyed by
--                the 8-bit sequence number; expected count = last segment + 1
--   PNF bodies   nfapi/src/nfapi_nr_p5.c pack_nr_pnf_*; common/src/nfapi.c
--                pack_pnf_param_general_value, pack_pnf_phy_value,
--                pack_pnf_phy_info, pack_pnf_phy_rf_config_value,
--                pack_phy_rf_config_info; nfapi/src/nfapi_lte_p5.c
--                pack_pnf_rf_value; nfapi/public_inc/nfapi_interface.h structs
--   TLVs         common/src/nfapi.c pack_nr_tlv (tag u16, length u16, value,
--                zero padding to a multiple of 4: get_tlv_padding),
--                pack_nr_generic_tlv (CONFIG.response lists: no padding),
--                pack_uint8/16/32_tlv_value, pack_ipv4/ipv6_address_value
--   PARAM/CONFIG fapi/src/nr_fapi_p5.c pack_nr_param_response (error u8,
--                numTLV u8, TLVs; the "config TLVs to report" list is tag u16,
--                length u8, value u8, padding), pack_nr_config_request (numTLV
--                u8, TLVs), pack_nr_config_response (error u8 + four u8 counts
--                + four generic TLV lists), pack_nr_start_response (error u8),
--                pack_nr_error_indication (sfn u16, slot u16, message_id u8,
--                error_code u8); common/src/nfapi.c pack_stop_response (u32)
--   P7 nFAPI     nfapi/src/nfapi_nr_p7.c pack_nr_dl_node_sync (t1 u32,
--                delta_sfn_slot i32), pack_nr_ul_node_sync (t1,t2,t3 u32),
--                pack_nr_timing_info (7 x u32 then 8 x i32)
--   tag names    nfapi/public_inc/nfapi_nr_interface_scf.h (PARAM 0x0001-
--                0x0036, CONFIG 0x1001-0x104B, nFAPI 0x0100-0x0120, error
--                enums), nfapi/public_inc/nfapi_interface.h (PNF 0x1000-0x100E,
--                nfapi_error_code_e)
-- Golden frames: codecs/gen/nfapi/oaiwire/testdata (p5_ladder.txt, p7_*.hex).
-- Field prefixes oai_l1_p5.* / oai_l1_p7.* are the display-filter names.
--
-- This is the OAI L1 nFAPI dissector (protocols oai_l1_p5 / oai_l1_p7): it is
-- the profile for an OAI L1 (nr-softmodem PNF). When an NVIDIA L1 is used,
-- NVIDIA's own SCF FAPI dissector is pinned instead.
-- The SCF FAPI P7 bodies (DL_TTI ... RACH) are handed to the endianness-aware
-- derivative of NVIDIA's SCF FAPI body parsers when they are present in this
-- chunk (deployments/dissectors/prepare-nvidia-fapi.py builds the combined
-- file; Wireshark isolates each -X lua_script, so the parsers must live in
-- this chunk's _ENV). Everything else is decoded here: the nFAPI-layer
-- messages, and the P5 TLV lists (PARAM.response, CONFIG.request,
-- CONFIG.response) by tag — NVIDIA's CONFIG.request parser names TLVs by
-- position in its own expected order, so it mislabels OAI's list (everything
-- after numUnusedRootSequences became "unusedRootSequences"), and its tables
-- do not know the OAI nFAPI tags 0x0100-0x0120. Without the NVIDIA parsers
-- the P7 SCF bodies stay header-only.
local bit = bit32 -- Wireshark 4.2 embeds Lua 5.2

local names = {
 [0x00]='PARAM.request', [0x01]='PARAM.response', [0x02]='CONFIG.request',
 [0x03]='CONFIG.response', [0x04]='START.request', [0x05]='STOP.request',
 [0x06]='STOP.indication', [0x07]='ERROR.indication',
 [0x100]='PNF_PARAM.request', [0x101]='PNF_PARAM.response',
 [0x102]='PNF_CONFIG.request', [0x103]='PNF_CONFIG.response',
 [0x104]='PNF_START.request', [0x105]='PNF_START.response',
 [0x106]='PNF_STOP.request', [0x107]='PNF_STOP.response',
 [0x108]='START.response', [0x10f]='STOP.response',
 [0x80]='DL_TTI.request', [0x81]='UL_TTI.request', [0x82]='SLOT.indication',
 [0x83]='UL_DCI.request', [0x84]='TX_DATA.request', [0x85]='RX_DATA.indication',
 [0x86]='CRC.indication', [0x87]='UCI.indication', [0x88]='SRS.indication',
 [0x89]='RACH.indication', [0x180]='DL_NODE_SYNC', [0x181]='UL_NODE_SYNC',
 [0x182]='TIMING_INFO'
}
-- nfapi_interface.h nfapi_error_code_e (PNF_*.response, STOP.response)
local pnfErrors = {
 [0]='MSG_OK', [1]='MSG_INVALID_STATE', [2]='MSG_INVALID_CONFIG', [3]='SFN_OUT_OF_SYNC',
 [4]='MSG_SUBFRAME_ERR', [5]='MSG_BCH_MISSING', [6]='MSG_INVALID_SFN', [7]='MSG_HI_ERR',
 [8]='MSG_TX_ERR', [9]='LBT_NO_PDU_IN_DL_REQ', [10]='LBT_NO_VALID_CONFIG_REQ_RECEIVED'
}
-- nfapi_nr_interface_scf.h SCF_ERROR_LIST (+ AERIAL_ERROR_LIST codes the OAI
-- VNF understands when built for Aerial); PARAM/CONFIG/START.response and
-- ERROR.indication error codes
local scfErrors = {
 [0x0]='MSG_OK', [0x1]='MSG_INVALID_STATE', [0x2]='MSG_INVALID_CONFIG', [0x3]='SFN_OUT_OF_SYNC',
 [0x4]='MSG_SLOT_ERR', [0x5]='MSG_BCH_MISSING', [0x6]='MSG_INVALID_SFN', [0x7]='MSG_UL_DCI_ERR',
 [0x8]='MSG_TX_ERR', [0x9]='MSG_INVALID_PHY_ID (Aerial)', [0xA]='MSG_UNINSTANTIATED_PHY (Aerial)',
 [0xB]='MSG_INVALID_DFE_Profile (Aerial)', [0xC]='MSG_PHY_PROFILE_SELECTION (Aerial)'
}
-- PARAM.response / CONFIG.request tags: nfapi_nr_interface_scf.h
-- NFAPI_NR_PARAM_TLV_*_TAG, NFAPI_NR_CONFIG_*_TAG, NFAPI_NR_NFAPI_*_TAG
local scfTags = {
 [0x0001]='RELEASE_CAPABILITY', [0x0002]='PHY_STATE', [0x0003]='SKIP_BLANK_DL_CONFIG',
 [0x0004]='SKIP_BLANK_UL_CONFIG', [0x0005]='NUM_CONFIG_TLVS_TO_REPORT', [0x0006]='CYCLIC_PREFIX',
 [0x0007]='SUPPORTED_SUBCARRIER_SPACINGS_DL', [0x0008]='SUPPORTED_BANDWIDTH_DL',
 [0x0009]='SUPPORTED_SUBCARRIER_SPACINGS_UL', [0x000A]='SUPPORTED_BANDWIDTH_UL',
 [0x000B]='CCE_MAPPING_TYPE', [0x000C]='CORESET_OUTSIDE_FIRST_3_OFDM_SYMS_OF_SLOT',
 [0x000D]='PRECODER_GRANULARITY_CORESET', [0x000E]='PDCCH_MU_MIMO', [0x000F]='PDCCH_PRECODER_CYCLING',
 [0x0010]='MAX_PDCCHS_PER_SLOT', [0x0011]='PUCCH_FORMATS', [0x0012]='MAX_PUCCHS_PER_SLOT',
 [0x0013]='PDSCH_MAPPING_TYPE', [0x0014]='PDSCH_ALLOCATION_TYPES', [0x0015]='PDSCH_VRB_TO_PRB_MAPPING',
 [0x0016]='PDSCH_CBG', [0x0017]='PDSCH_DMRS_CONFIG_TYPES', [0x0018]='PDSCH_DMRS_MAX_LENGTH',
 [0x0019]='PDSCH_DMRS_ADDITIONAL_POS', [0x001A]='MAX_PDSCH_S_TBS_PER_SLOT',
 [0x001B]='MAX_NUMBER_MIMO_LAYERS_PDSCH', [0x001C]='SUPPORTED_MAX_MODULATION_ORDER_DL',
 [0x001D]='MAX_MU_MIMO_USERS_DL', [0x001E]='PDSCH_DATA_IN_DMRS_SYMBOLS', [0x001F]='PREMPTION_SUPPORT',
 [0x0020]='PDSCH_NON_SLOT_SUPPORT', [0x0021]='UCI_MUX_ULSCH_IN_PUSCH', [0x0022]='UCI_ONLY_PUSCH',
 [0x0023]='PUSCH_FREQUENCY_HOPPING', [0x0024]='PUSCH_DMRS_CONFIG_TYPES', [0x0025]='PUSCH_DMRS_MAX_LEN',
 [0x0026]='PUSCH_DMRS_ADDITIONAL_POS', [0x0027]='PUSCH_CBG', [0x0028]='PUSCH_MAPPING_TYPE',
 [0x0029]='PUSCH_ALLOCATION_TYPES', [0x002A]='PUSCH_VRB_TO_PRB_MAPPING', [0x002B]='PUSCH_MAX_PTRS_PORTS',
 [0x002C]='MAX_PDUSCHS_TBS_PER_SLOT', [0x002D]='MAX_NUMBER_MIMO_LAYERS_NON_CB_PUSCH',
 [0x002E]='SUPPORTED_MODULATION_ORDER_UL', [0x002F]='MAX_MU_MIMO_USERS_UL', [0x0030]='DFTS_OFDM_SUPPORT',
 [0x0031]='PUSCH_AGGREGATION_FACTOR', [0x0032]='PRACH_LONG_FORMATS', [0x0033]='PRACH_SHORT_FORMATS',
 [0x0034]='PRACH_RESTRICTED_SETS', [0x0035]='MAX_PRACH_FD_OCCASIONS_IN_A_SLOT',
 [0x0036]='RSSI_MEASUREMENT_SUPPORT',
 [0x0100]='NFAPI_P7_VNF_ADDRESS_IPV4', [0x0101]='NFAPI_P7_VNF_ADDRESS_IPV6', [0x0102]='NFAPI_P7_VNF_PORT',
 [0x0103]='NFAPI_P7_PNF_ADDRESS_IPV4', [0x0104]='NFAPI_P7_PNF_ADDRESS_IPV6', [0x0105]='NFAPI_P7_PNF_PORT',
 [0x011E]='NFAPI_TIMING_WINDOW', [0x011F]='NFAPI_TIMING_INFO_MODE', [0x0120]='NFAPI_TIMING_INFO_PERIOD',
 [0x1001]='DL_BANDWIDTH', [0x1002]='DL_FREQUENCY', [0x1003]='DL_K0', [0x1004]='DL_GRID_SIZE',
 [0x1005]='NUM_TX_ANT', [0x1006]='UPLINK_BANDWIDTH', [0x1007]='UPLINK_FREQUENCY', [0x1008]='UL_K0',
 [0x1009]='UL_GRID_SIZE', [0x100A]='NUM_RX_ANT', [0x100B]='FREQUENCY_SHIFT_7P5KHZ', [0x100C]='PHY_CELL_ID',
 [0x100D]='FRAME_DUPLEX_TYPE', [0x100E]='SS_PBCH_POWER', [0x100F]='BCH_PAYLOAD', [0x1010]='SCS_COMMON',
 [0x1011]='PRACH_SEQUENCE_LENGTH', [0x1012]='PRACH_SUB_C_SPACING', [0x1013]='RESTRICTED_SET_CONFIG',
 [0x1014]='NUM_PRACH_FD_OCCASIONS', [0x1015]='PRACH_ROOT_SEQUENCE_INDEX', [0x1016]='NUM_ROOT_SEQUENCES',
 [0x1017]='K1', [0x1018]='PRACH_ZERO_CORR_CONF', [0x1019]='NUM_UNUSED_ROOT_SEQUENCES',
 [0x101A]='UNUSED_ROOT_SEQUENCES', [0x101B]='SSB_PER_RACH', [0x101C]='PRACH_MULTIPLE_CARRIERS_IN_A_BAND',
 [0x101D]='SSB_OFFSET_POINT_A', [0x101E]='BETA_PSS', [0x101F]='SSB_PERIOD', [0x1020]='SSB_SUBCARRIER_OFFSET',
 [0x1021]='MIB', [0x1022]='SSB_MASK', [0x1023]='BEAM_ID', [0x1024]='SS_PBCH_MULTIPLE_CARRIERS_IN_A_BAND',
 [0x1025]='MULTIPLE_CELLS_SS_PBCH_IN_A_CARRIER', [0x1026]='TDD_PERIOD', [0x1027]='SLOT_CONFIG',
 [0x1028]='RSSI_MEASUREMENT', [0x1029]='PRACH_CONFIG_INDEX', [0x1035]='TDD_TABLE',
 [0x1043]='BEAMFORMING_TABLE', [0x104B]='PRECODING_TABLE_V6',
 -- OAI vendor extensions: nfapi_nr_interface.h NFAPI_NR_FAPI_SSB_CASE_VENDOR_EXTENSION_TAG,
 -- oai_integration/vendor_ext.h VENDOR_EXT_TLV_2_TAG
 [0xA002]='OAI_SSB_CASE_VENDOR_EXTENSION', [0xF002]='OAI_VENDOR_EXT_TLV_2'
}
-- PNF_PARAM.response / PNF_CONFIG.request tags: nfapi_interface.h NFAPI_PNF_*_TAG
local pnfTags = {
 [0x1000]='PNF_PARAM_GENERAL', [0x1001]='PNF_PHY', [0x1002]='PNF_RF', [0x1003]='PNF_PHY_RF_CONFIG',
 [0x100A]='PNF_PHY_REL10', [0x100B]='PNF_PHY_REL11', [0x100C]='PNF_PHY_REL12', [0x100D]='PNF_PHY_REL13',
 [0x100E]='PNF_PHY_REL13_NB_IOT'
}
local vendorTags = setmetatable({}, { __index = function() return 'VENDOR_EXTENSION' end })
local ipv4Tags = { [0x0100]=true, [0x0103]=true }
local ipv6Tags = { [0x0101]=true, [0x0104]=true }

-- SCF FAPI body parsers of NVIDIA's dissector, by message id. TX_DATA and
-- RX_DATA take the root tree and packet info as well (MAC PDU sub-dissection).
local bodyParsers = {
 [0x80]='addDlTtiReqToTree', [0x81]='addUlTtiReqToTree', [0x82]='addSlotIndToTree',
 [0x83]='addUlDciReqToTree', [0x84]='addTxDataReqToTree', [0x85]='addRxDataIndToTree',
 [0x86]='addCrcIndToTree', [0x87]='addUciIndToTree', [0x88]='addSrsIndToTree',
 [0x89]='addRachIndToTree'
}
local bodyParsersWithRoot = { [0x84]=true, [0x85]=true }

-- zlib crc32 (IEEE 802.3 polynomial, reflected), as OAI calls it.
local crcTable = {}
for i = 0, 255 do
 local c = i
 for _ = 1, 8 do
  if bit.band(c, 1) == 1 then c = bit.bxor(bit.rshift(c, 1), 0xEDB88320) else c = bit.rshift(c, 1) end
 end
 crcTable[i] = c
end
local function crc32Update(crc, bytes)
 local c = bit.bxor(crc, 0xFFFFFFFF)
 for i = 0, bytes:len() - 1 do
  c = bit.bxor(crcTable[bit.band(bit.bxor(c, bytes:get_index(i)), 0xFF)], bit.rshift(c, 8))
 end
 return bit.bxor(c, 0xFFFFFFFF)
end
local zeros4 = ByteArray.new('00000000')
-- nfapi_nr_calculate_checksum over a complete (or reassembled) P7 datagram
local function p7Checksum(bytes)
 local c = crc32Update(0, bytes:subset(0, 10))
 c = crc32Update(c, zeros4)
 if bytes:len() > 18 then c = crc32Update(c, bytes:subset(18, bytes:len() - 18)) end
 return bit.band(bit.bnot(c), 0xFFFFFFFF)
end

local function profile(id, label, header, selector)
 local p = Proto(id, label)
 local f = {
  phy=ProtoField.uint16(id..'.phy_id','PHY ID',base.DEC),
  msg=ProtoField.uint16(id..'.message_id','Message ID',base.HEX,names),
  name=ProtoField.string(id..'.message_name','Message name'),
  length=ProtoField.uint32(id..'.message_length','Declared length',base.DEC),
  segment=ProtoField.uint16(id..'.segment_sequence','Segment/sequence',base.HEX),
  more=ProtoField.uint16(id..'.more_segments','More segments',base.DEC,nil,0x8000),
  segno=ProtoField.uint16(id..'.segment_number','Segment number',base.DEC,nil,0x7F00),
  seq=ProtoField.uint16(id..'.sequence_number','Sequence number',base.DEC,nil,0x00FF),
  checksum=ProtoField.uint32(id..'.checksum','Checksum',base.HEX),
  checksumCalc=ProtoField.uint32(id..'.checksum_calculated','Checksum (calculated)',base.HEX),
  checksumStatus=ProtoField.string(id..'.checksum_status','Checksum status'),
  timestamp=ProtoField.uint32(id..'.timestamp','Transmit timestamp',base.DEC),
  spare=ProtoField.uint16(id..'.spare','Spare',base.HEX),
  body=ProtoField.bytes(id..'.body','Undissected message body'),
  status=ProtoField.string(id..'.coverage','Decoder coverage'),
  decoder=ProtoField.string(id..'.body_decoder','Body decoder'),
  reassembledIn=ProtoField.framenum(id..'.reassembled_in','Reassembled in frame'),
  reassembledFrom=ProtoField.framenum(id..'.segment_frame','Segment frame'),
  reassembledLen=ProtoField.uint32(id..'.reassembled_length','Reassembled length',base.DEC),
  segmentCount=ProtoField.uint32(id..'.segment_count','Segments',base.DEC),
  -- nFAPI-layer bodies
  errPnf=ProtoField.uint32(id..'.error_code','Error code',base.DEC,pnfErrors),
  errScf=ProtoField.uint8(id..'.scf_error_code','Error code',base.DEC,scfErrors),
  numTlv=ProtoField.uint8(id..'.num_tlv','Number of TLVs',base.DEC),
  numInvalid=ProtoField.uint8(id..'.num_invalid_tlvs','Invalid TLVs',base.DEC),
  numInvalidIdle=ProtoField.uint8(id..'.num_invalid_tlvs_idle','Invalid TLVs configured in IDLE',base.DEC),
  numInvalidRunning=ProtoField.uint8(id..'.num_invalid_tlvs_running','Invalid TLVs configured in RUNNING',base.DEC),
  numMissing=ProtoField.uint8(id..'.num_missing_tlvs','Missing TLVs',base.DEC),
  sfn=ProtoField.uint16(id..'.sfn','SFN',base.DEC),
  slot=ProtoField.uint16(id..'.slot','Slot',base.DEC),
  errMsgId=ProtoField.uint8(id..'.error_message_id','Message ID in error',base.HEX,names),
  tlv=ProtoField.none(id..'.tlv','TLV'),
  tagScf=ProtoField.uint16(id..'.tlv.tag','Tag',base.HEX,scfTags),
  tagPnf=ProtoField.uint16(id..'.tlv.pnf_tag','Tag',base.HEX,pnfTags),
  tlvLen=ProtoField.uint16(id..'.tlv.length','Length',base.DEC),
  tlvU8=ProtoField.uint8(id..'.tlv.value_u8','Value',base.DEC),
  tlvU16=ProtoField.uint16(id..'.tlv.value_u16','Value',base.DEC),
  tlvU32=ProtoField.uint32(id..'.tlv.value_u32','Value',base.DEC),
  tlvIpv4=ProtoField.ipv4(id..'.tlv.value_ipv4','Value'),
  tlvIpv6=ProtoField.ipv6(id..'.tlv.value_ipv6','Value'),
  tlvBytes=ProtoField.bytes(id..'.tlv.value_bytes','Value'),
  tlvPad=ProtoField.bytes(id..'.tlv.padding','Padding'),
  reportLen=ProtoField.uint8(id..'.tlv.report_length','Length',base.DEC),
  reportVal=ProtoField.uint8(id..'.tlv.report_value','Value',base.DEC),
  -- PNF_PARAM_GENERAL (nfapi_pnf_param_general_t)
  syncMode=ProtoField.uint8(id..'.pnf.sync_mode','nFAPI sync mode',base.DEC),
  locMode=ProtoField.uint8(id..'.pnf.location_mode','Location mode',base.DEC),
  locLen=ProtoField.uint16(id..'.pnf.location_coordinates_length','Location coordinates length',base.DEC),
  loc=ProtoField.bytes(id..'.pnf.location_coordinates','Location coordinates'),
  dlCfgTiming=ProtoField.uint32(id..'.pnf.dl_config_timing','DL config timing',base.DEC),
  txTiming=ProtoField.uint32(id..'.pnf.tx_timing','TX timing',base.DEC),
  ulCfgTiming=ProtoField.uint32(id..'.pnf.ul_config_timing','UL config timing',base.DEC),
  hiDci0Timing=ProtoField.uint32(id..'.pnf.hi_dci0_timing','HI_DCI0 timing',base.DEC),
  maxPhys=ProtoField.uint16(id..'.pnf.maximum_number_phys','Maximum number of PHYs',base.DEC),
  maxBw=ProtoField.uint16(id..'.pnf.maximum_total_bandwidth','Maximum total bandwidth',base.DEC),
  maxDlLayers=ProtoField.uint8(id..'.pnf.maximum_total_number_dl_layers','Maximum total DL layers',base.DEC),
  maxUlLayers=ProtoField.uint8(id..'.pnf.maximum_total_number_ul_layers','Maximum total UL layers',base.DEC),
  sharedBands=ProtoField.uint8(id..'.pnf.shared_bands','Shared bands',base.DEC),
  sharedPa=ProtoField.uint8(id..'.pnf.shared_pa','Shared PA',base.DEC),
  maxPower=ProtoField.int16(id..'.pnf.maximum_total_power','Maximum total power',base.DEC),
  oui=ProtoField.bytes(id..'.pnf.oui','OUI'),
  -- PNF_PHY (nfapi_pnf_phy_t / nfapi_pnf_phy_info_t)
  numPhys=ProtoField.uint16(id..'.pnf.number_of_phys','Number of PHYs',base.DEC),
  phyEntry=ProtoField.none(id..'.pnf.phy','PHY'),
  phyCfgIdx=ProtoField.uint16(id..'.pnf.phy_config_index','PHY config index',base.DEC),
  numRfs=ProtoField.uint16(id..'.pnf.number_of_rfs','Number of RFs',base.DEC),
  rfCfgIdx=ProtoField.uint16(id..'.pnf.rf_config_index','RF config index',base.DEC),
  numRfExcl=ProtoField.uint16(id..'.pnf.number_of_rf_exclusions','Number of RF exclusions',base.DEC),
  rfExclIdx=ProtoField.uint16(id..'.pnf.excluded_rf_config_index','Excluded RF config index',base.DEC),
  dlBwSup=ProtoField.uint16(id..'.pnf.downlink_channel_bandwidth_supported','DL channel bandwidth supported',base.DEC),
  ulBwSup=ProtoField.uint16(id..'.pnf.uplink_channel_bandwidth_supported','UL channel bandwidth supported',base.DEC),
  dlLayers=ProtoField.uint8(id..'.pnf.number_of_dl_layers_supported','DL layers supported',base.DEC),
  ulLayers=ProtoField.uint8(id..'.pnf.number_of_ul_layers_supported','UL layers supported',base.DEC),
  rel=ProtoField.uint16(id..'.pnf.maximum_3gpp_release_supported','Maximum 3GPP release supported',base.DEC),
  nmm=ProtoField.uint8(id..'.pnf.nmm_modes_supported','NMM modes supported',base.DEC),
  -- PNF_RF (nfapi_pnf_rf_t / nfapi_rf_info_t)
  rfEntry=ProtoField.none(id..'.pnf.rf','RF'),
  band=ProtoField.uint16(id..'.pnf.band','Band',base.DEC),
  maxTxPower=ProtoField.int16(id..'.pnf.maximum_transmit_power','Maximum transmit power',base.DEC),
  minTxPower=ProtoField.int16(id..'.pnf.minimum_transmit_power','Minimum transmit power',base.DEC),
  numAnt=ProtoField.uint8(id..'.pnf.number_of_antennas_supported','Number of antennas supported',base.DEC),
  minDlFreq=ProtoField.uint32(id..'.pnf.minimum_downlink_frequency','Minimum DL frequency',base.DEC),
  maxDlFreq=ProtoField.uint32(id..'.pnf.maximum_downlink_frequency','Maximum DL frequency',base.DEC),
  minUlFreq=ProtoField.uint32(id..'.pnf.minimum_uplink_frequency','Minimum UL frequency',base.DEC),
  maxUlFreq=ProtoField.uint32(id..'.pnf.maximum_uplink_frequency','Maximum UL frequency',base.DEC),
  -- PNF_PHY_RF_CONFIG (nfapi_pnf_phy_rf_config_t / nfapi_phy_rf_config_info_t)
  numPhyRf=ProtoField.uint16(id..'.pnf.number_phy_rf_config_info','Number of PHY/RF config entries',base.DEC),
  phyRfEntry=ProtoField.none(id..'.pnf.phy_rf_config','PHY/RF config'),
  phyRfPhyId=ProtoField.uint16(id..'.pnf.phy_rf_config.phy_id','PHY ID',base.DEC),
  -- P7 nFAPI (nfapi_nr_dl_node_sync_t, nfapi_nr_ul_node_sync_t, nfapi_nr_timing_info_t)
  t1=ProtoField.uint32(id..'.t1','t1',base.DEC), t2=ProtoField.uint32(id..'.t2','t2',base.DEC),
  t3=ProtoField.uint32(id..'.t3','t3',base.DEC),
  deltaSfnSlot=ProtoField.int32(id..'.delta_sfn_slot','Delta SFN/slot',base.DEC),
  lastSfn=ProtoField.uint32(id..'.last_sfn','Last SFN',base.DEC),
  lastSlot=ProtoField.uint32(id..'.last_slot','Last slot',base.DEC),
  sinceLast=ProtoField.uint32(id..'.time_since_last_timing_info','Time since last TIMING_INFO',base.DEC),
  dlTtiJitter=ProtoField.uint32(id..'.dl_tti_jitter','DL_TTI jitter',base.DEC),
  txDataJitter=ProtoField.uint32(id..'.tx_data_request_jitter','TX_DATA jitter',base.DEC),
  ulTtiJitter=ProtoField.uint32(id..'.ul_tti_jitter','UL_TTI jitter',base.DEC),
  ulDciJitter=ProtoField.uint32(id..'.ul_dci_jitter','UL_DCI jitter',base.DEC),
  dlTtiLatest=ProtoField.int32(id..'.dl_tti_latest_delay','DL_TTI latest delay',base.DEC),
  txDataLatest=ProtoField.int32(id..'.tx_data_request_latest_delay','TX_DATA latest delay',base.DEC),
  ulTtiLatest=ProtoField.int32(id..'.ul_tti_latest_delay','UL_TTI latest delay',base.DEC),
  ulDciLatest=ProtoField.int32(id..'.ul_dci_latest_delay','UL_DCI latest delay',base.DEC),
  dlTtiEarliest=ProtoField.int32(id..'.dl_tti_earliest_arrival','DL_TTI earliest arrival',base.DEC),
  txDataEarliest=ProtoField.int32(id..'.tx_data_request_earliest_arrival','TX_DATA earliest arrival',base.DEC),
  ulTtiEarliest=ProtoField.int32(id..'.ul_tti_earliest_arrival','UL_TTI earliest arrival',base.DEC),
  ulDciEarliest=ProtoField.int32(id..'.ul_dci_earliest_arrival','UL_DCI earliest arrival',base.DEC),
  trailing=ProtoField.bytes(id..'.trailing','Trailing bytes')
 }
 p.fields = f
 local malformed = ProtoExpert.new(id..'.malformed','Invalid OAI framing',expert.group.MALFORMED,expert.severity.ERROR)
 local bodyfail = ProtoExpert.new(id..'.body_undecoded','Message body not decoded',expert.group.UNDECODED,expert.severity.WARN)
 local badsum = ProtoExpert.new(id..'.checksum_bad','P7 checksum mismatch',expert.group.CHECKSUM,expert.severity.ERROR)
 local segmentInfo = ProtoExpert.new(id..'.segment','P7 message segment',expert.group.REASSEMBLE,expert.severity.CHAT)
 local countNote = ProtoExpert.new(id..'.tlv_count','Declared TLV count differs from the TLVs present',expert.group.PROTOCOL,expert.severity.NOTE)
 p.experts = { malformed, bodyfail, badsum, segmentInfo, countNote }

 -- Bounds-checked slice: a short body raises, the caller reports truncation.
 local function slice(buf, off, n, what)
  if off + n > buf:len() then error(string.format('truncated in %s (need %d bytes at offset %d, have %d)', what, n, off, buf:len()), 0) end
  return buf(off, n)
 end

 local scfDecoders, pnfDecoders = {}, {}
 -- Generic TLV list (pack_nr_tlv): tag u16, length u16, value, padding to 4.
 -- count nil = until the buffer ends. Returns the offset after the list.
 local function decodeTlvs(buf, off, node, tags, tagField, decoders, count, padded, what)
  local n = 0
  while off + 4 <= buf:len() and (count == nil or n < count) do
   local tag, len = buf(off,2):uint(), buf(off+2,2):uint()
   local total = 4 + len
   if padded then total = total + (4 - len % 4) % 4 end
   local avail = math.min(total, buf:len() - off)
   local t = node:add(f.tlv, buf(off, avail))
   t:set_text(string.format('%s (0x%04x), length %d', tags[tag] or 'UNKNOWN TAG', tag, len))
   t:add(tagField, buf(off,2)); t:add(f.tlvLen, buf(off+2,2))
   if off + 4 + len > buf:len() then error(string.format('truncated TLV 0x%04x in %s', tag, what), 0) end
   local v = buf(off+4, len)
   local custom = decoders[tag]
   if custom then custom(v, t)
   elseif ipv4Tags[tag] and len == 4 then t:add(f.tlvIpv4, v)
   elseif ipv6Tags[tag] and len == 16 then t:add(f.tlvIpv6, v)
   elseif len == 1 then t:add(f.tlvU8, v)
   elseif len == 2 then t:add(f.tlvU16, v)
   elseif len == 4 then t:add(f.tlvU32, v)
   elseif len == 10 then
    -- OAI ARRAY_UINT_16 values (common/src/nfapi.c pack_nr_generic_tlv): five u16,
    -- one per numerology (DL/UL k0 and grid sizes in CONFIG.request)
    for i = 0, 4 do t:add(f.tlvU16, v(i*2, 2)) end
   elseif len > 0 then t:add(f.tlvBytes, v) end
   if total > 4 + len and off + 4 + len < buf:len() then
    t:add(f.tlvPad, buf(off+4+len, math.min(total - 4 - len, buf:len() - off - 4 - len)))
   end
   off = off + total; n = n + 1
  end
  if count ~= nil and n < count then error(string.format('%s declares %d TLVs, %d present', what, count, n), 0) end
  return off, n
 end

 -- PARAM.response 0x0005: numConfigTLVsToReport (u16) followed by that many
 -- {tag u16, length u8, value u8, padding} entries (pack_nr_param_response).
 -- The entries are decoded by the PARAM.response decoder, which knows the count.
 local function pnfGeneral(v, t)
  local o = 0
  t:add(f.syncMode, slice(v,o,1,'PNF_PARAM_GENERAL')); t:add(f.locMode, slice(v,o+1,1,'PNF_PARAM_GENERAL'))
  local locLen = slice(v,o+2,2,'PNF_PARAM_GENERAL'):uint(); t:add(f.locLen, v(o+2,2)); o = o + 4
  if locLen > 0 then t:add(f.loc, slice(v,o,locLen,'PNF_PARAM_GENERAL')); o = o + locLen end
  t:add(f.dlCfgTiming, slice(v,o,4,'PNF_PARAM_GENERAL')); t:add(f.txTiming, slice(v,o+4,4,'PNF_PARAM_GENERAL'))
  t:add(f.ulCfgTiming, slice(v,o+8,4,'PNF_PARAM_GENERAL')); t:add(f.hiDci0Timing, slice(v,o+12,4,'PNF_PARAM_GENERAL')); o = o + 16
  t:add(f.maxPhys, slice(v,o,2,'PNF_PARAM_GENERAL')); t:add(f.maxBw, slice(v,o+2,2,'PNF_PARAM_GENERAL')); o = o + 4
  t:add(f.maxDlLayers, slice(v,o,1,'PNF_PARAM_GENERAL')); t:add(f.maxUlLayers, slice(v,o+1,1,'PNF_PARAM_GENERAL'))
  t:add(f.sharedBands, slice(v,o+2,1,'PNF_PARAM_GENERAL')); t:add(f.sharedPa, slice(v,o+3,1,'PNF_PARAM_GENERAL')); o = o + 4
  t:add(f.maxPower, slice(v,o,2,'PNF_PARAM_GENERAL')); t:add(f.oui, slice(v,o+2,3,'PNF_PARAM_GENERAL')); o = o + 5
  if o ~= v:len() then error(string.format('PNF_PARAM_GENERAL value is %d bytes, layout needs %d', v:len(), o), 0) end
 end
 local function pnfPhy(v, t)
  local n = slice(v,0,2,'PNF_PHY'):uint(); t:add(f.numPhys, v(0,2)); local o = 2
  for i = 1, n do
   local start = o
   local e = t:add(f.phyEntry, v(o, 0)); e:set_text('PHY '..(i-1))
   e:add(f.phyCfgIdx, slice(v,o,2,'PNF_PHY')); local rfs = slice(v,o+2,2,'PNF_PHY'):uint(); e:add(f.numRfs, v(o+2,2)); o = o + 4
   for _ = 1, rfs do e:add(f.rfCfgIdx, slice(v,o,2,'PNF_PHY')); o = o + 2 end
   local ex = slice(v,o,2,'PNF_PHY'):uint(); e:add(f.numRfExcl, v(o,2)); o = o + 2
   for _ = 1, ex do e:add(f.rfExclIdx, slice(v,o,2,'PNF_PHY')); o = o + 2 end
   e:add(f.dlBwSup, slice(v,o,2,'PNF_PHY')); e:add(f.ulBwSup, slice(v,o+2,2,'PNF_PHY'))
   e:add(f.dlLayers, slice(v,o+4,1,'PNF_PHY')); e:add(f.ulLayers, slice(v,o+5,1,'PNF_PHY'))
   e:add(f.rel, slice(v,o+6,2,'PNF_PHY')); e:add(f.nmm, slice(v,o+8,1,'PNF_PHY')); o = o + 9
   e:set_len(o - start)
  end
  if o ~= v:len() then error(string.format('PNF_PHY value is %d bytes, layout needs %d', v:len(), o), 0) end
 end
 local function pnfRf(v, t)
  local n = slice(v,0,2,'PNF_RF'):uint(); t:add(f.numRfs, v(0,2)); local o = 2
  for i = 1, n do
   local e = t:add(f.rfEntry, slice(v,o,25,'PNF_RF')); e:set_text('RF '..(i-1))
   e:add(f.rfCfgIdx, v(o,2)); e:add(f.band, v(o+2,2)); e:add(f.maxTxPower, v(o+4,2)); e:add(f.minTxPower, v(o+6,2))
   e:add(f.numAnt, v(o+8,1)); e:add(f.minDlFreq, v(o+9,4)); e:add(f.maxDlFreq, v(o+13,4))
   e:add(f.minUlFreq, v(o+17,4)); e:add(f.maxUlFreq, v(o+21,4)); o = o + 25
  end
  if o ~= v:len() then error(string.format('PNF_RF value is %d bytes, layout needs %d', v:len(), o), 0) end
 end
 local function pnfPhyRf(v, t)
  local n = slice(v,0,2,'PNF_PHY_RF_CONFIG'):uint(); t:add(f.numPhyRf, v(0,2)); local o = 2
  for i = 1, n do
   local e = t:add(f.phyRfEntry, slice(v,o,6,'PNF_PHY_RF_CONFIG')); e:set_text('PHY/RF config '..(i-1))
   e:add(f.phyRfPhyId, v(o,2)); e:add(f.phyCfgIdx, v(o+2,2)); e:add(f.rfCfgIdx, v(o+4,2)); o = o + 6
  end
  if o ~= v:len() then error(string.format('PNF_PHY_RF_CONFIG value is %d bytes, layout needs %d', v:len(), o), 0) end
 end
 pnfDecoders[0x1000], pnfDecoders[0x1001], pnfDecoders[0x1002], pnfDecoders[0x1003] = pnfGeneral, pnfPhy, pnfRf, pnfPhyRf

 -- Anything after a fully decoded body: vendor-extension TLVs
 -- (pack_vendor_extension_tlv, tag/length/value) or an error.
 local function tail(buf, off, node)
  if off >= buf:len() then return end
  if off + 4 <= buf:len() then
   local ok = pcall(decodeTlvs, buf, off, node, vendorTags, f.tagScf, {}, nil, true, 'vendor extension TLVs')
   if ok then return end
  end
  node:add(f.trailing, buf(off))
  node:add_proto_expert_info(malformed, 'Bytes beyond the message layout')
 end

 -- nFAPI-layer body decoders: (buf = body tvb, node, pinfo) -> nothing; raise on error.
 local own = {}
 local function empty(buf, node) tail(buf, 0, node) end
 own[0x00], own[0x04], own[0x05], own[0x06] = empty, empty, empty, empty
 own[0x100], own[0x104], own[0x106] = empty, empty, empty
 own[0x101] = function(buf, node)
  node:add(f.errPnf, slice(buf,0,1,'PNF_PARAM.response')); local n = slice(buf,1,1,'PNF_PARAM.response'):uint(); node:add(f.numTlv, buf(1,1))
  local off, count = decodeTlvs(buf, 2, node, pnfTags, f.tagPnf, pnfDecoders, nil, true, 'PNF_PARAM.response')
  if count ~= n then node:add_proto_expert_info(countNote, string.format('numTLV declares %d TLVs, %d present', n, count)) end
  tail(buf, off, node)
 end
 own[0x102] = function(buf, node)
  local n = slice(buf,0,1,'PNF_CONFIG.request'):uint(); node:add(f.numTlv, buf(0,1))
  local off, count = decodeTlvs(buf, 1, node, pnfTags, f.tagPnf, pnfDecoders, nil, true, 'PNF_CONFIG.request')
  if count ~= n then node:add_proto_expert_info(countNote, string.format('numTLV declares %d TLVs, %d present', n, count)) end
  tail(buf, off, node)
 end
 own[0x103] = function(buf, node) node:add(f.errPnf, slice(buf,0,1,'PNF_CONFIG.response')); tail(buf, 1, node) end
 own[0x105] = function(buf, node) node:add(f.errPnf, slice(buf,0,4,'PNF_START.response')); tail(buf, 4, node) end
 own[0x107] = function(buf, node) node:add(f.errPnf, slice(buf,0,4,'PNF_STOP.response')); tail(buf, 4, node) end
 own[0x10f] = function(buf, node) node:add(f.errPnf, slice(buf,0,4,'STOP.response')); tail(buf, 4, node) end
 own[0x108] = function(buf, node) node:add(f.errScf, slice(buf,0,1,'START.response')); tail(buf, 1, node) end
 own[0x01] = function(buf, node)
  node:add(f.errScf, slice(buf,0,1,'PARAM.response')); local n = slice(buf,1,1,'PARAM.response'):uint(); node:add(f.numTlv, buf(1,1))
  local off, count = 2, 0
  while off + 4 <= buf:len() do
   local tag = buf(off,2):uint()
   local reports = (tag == 0x0005 and off + 6 <= buf:len()) and buf(off+4,2):uint() or 0
   off = (decodeTlvs(buf, off, node, scfTags, f.tagScf, scfDecoders, 1, true, 'PARAM.response')); count = count + 1
   -- pack_nr_param_response: the reported CONFIG TLVs follow NUM_CONFIG_TLVS_TO_REPORT
   -- as {tag u16, length u8, value u8, padding to 4 of the length}
   for i = 1, reports do
    local rtag = slice(buf,off,2,'PARAM.response config TLVs to report'):uint()
    local len = slice(buf,off+2,1,'PARAM.response config TLVs to report'):uint()
    local total = 4 + (4 - len % 4) % 4
    local e = node:add(f.tlv, slice(buf, off, total, 'PARAM.response config TLVs to report'))
    e:set_text(string.format('Config TLV to report: %s (0x%04x)', scfTags[rtag] or 'UNKNOWN TAG', rtag))
    e:add(f.tagScf, buf(off,2)); e:add(f.reportLen, buf(off+2,1)); e:add(f.reportVal, buf(off+3,1))
    if total > 4 then e:add(f.tlvPad, buf(off+4, total-4)) end
    off = off + total
   end
  end
  if count ~= n then node:add_proto_expert_info(countNote, string.format('numTLV declares %d TLVs, %d present', n, count)) end
  tail(buf, off, node)
 end
 own[0x02] = function(buf, node)
  local n = slice(buf,0,1,'CONFIG.request'):uint(); node:add(f.numTlv, buf(0,1))
  local off, count = decodeTlvs(buf, 1, node, scfTags, f.tagScf, scfDecoders, nil, true, 'CONFIG.request')
  if count ~= n then node:add_proto_expert_info(countNote, string.format('numTLV declares %d TLVs, %d present', n, count)) end
  tail(buf, off, node)
 end
 own[0x03] = function(buf, node)
  node:add(f.errScf, slice(buf,0,1,'CONFIG.response'))
  local counts = { slice(buf,1,1,'CONFIG.response'):uint(), slice(buf,2,1,'CONFIG.response'):uint(), slice(buf,3,1,'CONFIG.response'):uint(), slice(buf,4,1,'CONFIG.response'):uint() }
  node:add(f.numInvalid, buf(1,1)); node:add(f.numInvalidIdle, buf(2,1)); node:add(f.numInvalidRunning, buf(3,1)); node:add(f.numMissing, buf(4,1))
  local off = 5
  for _, c in ipairs(counts) do off = (decodeTlvs(buf, off, node, scfTags, f.tagScf, {}, c, false, 'CONFIG.response')) end
  tail(buf, off, node)
 end
 own[0x07] = function(buf, node)
  node:add(f.sfn, slice(buf,0,2,'ERROR.indication')); node:add(f.slot, slice(buf,2,2,'ERROR.indication'))
  node:add(f.errMsgId, slice(buf,4,1,'ERROR.indication')); node:add(f.errScf, slice(buf,5,1,'ERROR.indication')); tail(buf, 6, node)
 end
 own[0x180] = function(buf, node) node:add(f.t1, slice(buf,0,4,'DL_NODE_SYNC')); node:add(f.deltaSfnSlot, slice(buf,4,4,'DL_NODE_SYNC')); tail(buf, 8, node) end
 own[0x181] = function(buf, node)
  node:add(f.t1, slice(buf,0,4,'UL_NODE_SYNC')); node:add(f.t2, slice(buf,4,4,'UL_NODE_SYNC')); node:add(f.t3, slice(buf,8,4,'UL_NODE_SYNC')); tail(buf, 12, node)
 end
 own[0x182] = function(buf, node)
  local order = { f.lastSfn, f.lastSlot, f.sinceLast, f.dlTtiJitter, f.txDataJitter, f.ulTtiJitter, f.ulDciJitter,
   f.dlTtiLatest, f.txDataLatest, f.ulTtiLatest, f.ulDciLatest, f.dlTtiEarliest, f.txDataEarliest, f.ulTtiEarliest, f.ulDciEarliest }
  for i, field in ipairs(order) do node:add(field, slice(buf, (i-1)*4, 4, 'TIMING_INFO')) end
  tail(buf, 60, node)
 end

 -- P7 reassembly state (first pass fills it; later passes read it).
 local pending = {}      -- key -> { expected, received, segs = {[n]=hex}, frames = {n} }
 local completed = {}    -- final frame number -> { hex, frames }
 local segmentOf = {}    -- segment frame number -> final frame number

 local function decodeBody(body, node, tree, pinfo, msg, name)
  local decoder = own[msg]
  local parser = bodyParsers[msg] and (_ENV or _G)[bodyParsers[msg]]
  local useNvidia = type(parser) == 'function' and decoder == nil
  if useNvidia then
   if body:len() == 0 then node:add(f.decoder, 'OAI L1 nFAPI dissector: empty SCF FAPI body'); return true end
   FAPI_BODY_BIG_ENDIAN = true
   local ok, err
   if bodyParsersWithRoot[msg] then ok, err = pcall(parser, body, node, tree, pinfo, 0, body:len(), ENC_BIG_ENDIAN)
   else ok, err = pcall(parser, body, node, 0, body:len(), ENC_BIG_ENDIAN) end
   FAPI_BODY_BIG_ENDIAN = nil
   if ok then node:add(f.decoder, 'OAI L1 nFAPI dissector: SCF FAPI body'); return true end
   node:add_proto_expert_info(bodyfail, 'SCF FAPI body parser failed: '..tostring(err))
   if decoder == nil then return false end
  end
  if decoder == nil then return false end
  local ok, err = pcall(decoder, body, node, pinfo)
  if ok then node:add(f.decoder, 'OAI L1 nFAPI dissector: nFAPI layer'); return true end
  node:add_proto_expert_info(malformed, tostring(err))
  return false
 end

 function p.dissector(buffer, pinfo, tree)
  local node = tree:add(p, buffer()); pinfo.cols.protocol = label
  if buffer:len() < header then node:add(f.status, 'header-only; truncated'); node:add_proto_expert_info(malformed, 'Truncated OAI header'); return end
  local msg = buffer(2,2):uint(); local length = buffer(4,4):uint()
  local name = names[msg] or string.format('UNKNOWN(0x%04x)', msg)
  node:add(f.phy, buffer(0,2)); node:add(f.msg, buffer(2,2)); node:add(f.length, buffer(4,4))
  node:add(f.name, name)
  local more, segno, seq = 0, 0, 0
  if header == 18 then
   local ss = node:add(f.segment, buffer(8,2))
   ss:add(f.more, buffer(8,2)); ss:add(f.segno, buffer(8,2)); ss:add(f.seq, buffer(8,2))
   local raw = buffer(8,2):uint()
   more, segno, seq = bit.rshift(raw, 15), bit.band(bit.rshift(raw, 8), 0x7F), bit.band(raw, 0xFF)
   local ck = node:add(f.checksum, buffer(10,4))
   local calc = p7Checksum(buffer():bytes())
   node:add(f.checksumCalc, buffer(10,4), calc):set_generated()
   if calc == buffer(10,4):uint() then node:add(f.checksumStatus, 'good'):set_generated()
   else
    node:add(f.checksumStatus, 'bad'):set_generated()
    ck:add_proto_expert_info(badsum, string.format('Checksum 0x%08x, calculated 0x%08x (nfapi_nr_calculate_checksum)', buffer(10,4):uint(), calc))
   end
   node:add(f.timestamp, buffer(14,4))
  else node:add(f.spare, buffer(8,2)) end
  local expected = length + (header == 10 and header or 0)
  if expected ~= buffer:len() or expected < header then node:add_proto_expert_info(malformed, 'Declared size does not match captured PDU') end

  local body = buffer(header):tvb()
  local decoded
  if header == 18 and (more == 1 or segno > 0) then
   -- Segmented P7 message: collect, then decode the reassembled message on the last segment.
   local key = tostring(pinfo.src)..':'..tostring(pinfo.src_port)..'>'..tostring(pinfo.dst)..':'..tostring(pinfo.dst_port)..'/'..buffer(0,2):uint()..'/'..seq
   if not pinfo.visited and not segmentOf[pinfo.number] and not completed[pinfo.number] then
    local st = pending[key] or { received = 0, segs = {}, frames = {} }
    pending[key] = st
    if st.segs[segno] == nil then
     st.segs[segno] = (segno == 0 and buffer():bytes() or body:bytes()):tohex()
     st.received = st.received + 1; st.frames[#st.frames + 1] = pinfo.number
    end
    if more == 0 then st.expected = segno + 1 end
    if st.expected and st.received == st.expected then
     local hex = ''
     for i = 0, st.expected - 1 do if st.segs[i] == nil then hex = nil; break end; hex = hex..st.segs[i] end
     if hex then
      completed[pinfo.number] = { hex = hex, frames = st.frames }
      for _, fr in ipairs(st.frames) do segmentOf[fr] = pinfo.number end
     end
     pending[key] = nil
    end
   end
   local done = completed[pinfo.number]
   if done then
    local full = ByteArray.new(done.hex):tvb('Reassembled '..label)
    local r = node:add(f.reassembledLen, full:len()):set_generated()
    node:add(f.segmentCount, #done.frames):set_generated()
    for _, fr in ipairs(done.frames) do node:add(f.reassembledFrom, fr):set_generated() end
    body = full(18):tvb()
    decoded = decodeBody(body, node, tree, pinfo, msg, name)
    if decoded then pinfo.cols.info = label..' '..name..string.format(' [reassembled from %d segments]', #done.frames) end
   else
    node:add_proto_expert_info(segmentInfo, string.format('Segment %d of sequence %d%s', segno, seq, more == 1 and ', more follow' or ''))
    if segmentOf[pinfo.number] then node:add(f.reassembledIn, segmentOf[pinfo.number]):set_generated() end
    pinfo.cols.info = label..' '..name..string.format(' [segment %d, seq %d]', segno, seq)
    node:add(f.body, body())
    return
   end
  else
   decoded = decodeBody(body, node, tree, pinfo, msg, name)
   if decoded then pinfo.cols.info = label..' '..name end
  end
  if not decoded then
   pinfo.cols.info = label..' '..name..' [header only]'
   node:add(f.status, 'header-only; body not decoded')
   if body:len() > 0 then node:add(f.body, body()) end
  end
 end
 DissectorTable.get(selector):add_for_decode_as(p)
end
profile('oai_l1_p5','OAI-L1-P5',10,'sctp.port')
profile('oai_l1_p7','OAI-L1-P7',18,'udp.port')
