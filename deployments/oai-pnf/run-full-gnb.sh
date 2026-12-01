#!/usr/bin/env bash
# run-full-gnb.sh — one command: bring up the FULL O-RAN gNB estate
# (SMO + Near-RT RIC + O-CU-CP + O-CU-UP + O-DU) against OAI's real L1
# (nr-softmodem as the nFAPI PNF) and an OAI rfsim UE, registering the
# UE through the live mmt-5gc core. No stubs, no manual steps.
#
#   RAN topology (all loopback):
#     SMO 127.0.0.1  RIC 127.0.0.2  CU-CP 127.0.0.3  CU-UP 127.0.0.4  O-DU 127.0.0.5
#     O-DU -F1-> CU-CP -N2-> AMF(core)   O-DU -E2-> RIC   O-DU -E3-> dApps
#     OAI PHY -nFAPI(P5 SCTP:50001 / P7 UDP:50010-11)-> O-DU   OAI UE -rfsim:4043-> OAI PHY
#
#   Environment selects paths only: BIN DEPLOY LAB RUN KUBECONFIG,
#   OAI_ODU_CONFIG, OAI_RIG_CONFIG and OAI_PEER_CONFIG. Operational values
#   live in those files.
#   OAI_PNF_WRAP / OAI_UE_WRAP: optional launch-prefix for the OAI
#   processes (e.g. a systemd-run CPU-quota scope — on fast hosts rfsim
#   runs faster than real time and must be paced SMOOTHLY; see
#   deployments/aws-devbox/run-rig.sh).
set -uo pipefail
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

log(){ echo "[$(date +%H:%M:%S)] $*"; }
FAILURE_REASON=
CURRENT_STAGE=configuration-validation
die(){ FAILURE_REASON=$*; echo "ERROR: $*" >&2; exit 1; }

: "${OAI_RIG_CONFIG:?OAI_RIG_CONFIG must select the protected local rig data file}"
: "${OAI_PEER_CONFIG:?OAI_PEER_CONFIG must select the exact OAI peer data file}"
RIG_CONFIG_PATH=$OAI_RIG_CONFIG
PEER_CONFIG_PATH=$OAI_PEER_CONFIG

validate_data_file() {
  local path=$1 sensitivity=$2 owner mode mode_value
  [ -f "$path" ] && [ -r "$path" ] && [ ! -L "$path" ] ||
    die "configuration must be a readable regular non-symlink file: $path"
  owner=$(stat -c '%u' "$path") || die "cannot inspect configuration owner: $path"
  [ "$owner" -eq "$(id -u)" ] || die "configuration must be owned by the runtime user: $path"
  mode=$(stat -c '%a' "$path") || die "cannot inspect configuration mode: $path"
  [[ "$mode" =~ ^[0-7]{3,4}$ ]] || die "configuration has an unsupported mode: $path"
  mode_value=$((8#$mode))
  if [ "$sensitivity" = secret ]; then
    [ $((mode_value & 0077)) -eq 0 ] ||
      die "secret-bearing rig configuration must deny group/other access: $path"
  else
    [ $((mode_value & 0022)) -eq 0 ] ||
      die "peer configuration must not be group/other writable: $path"
  fi
}

declare -A loaded_config_keys=()
load_data_file() {
  local path=$1 line_no=0 raw key encoded value
  while IFS= read -r raw || [ -n "$raw" ]; do
    line_no=$((line_no + 1))
    raw=${raw%$'\r'}
    case "$raw" in
      ""|\#*) continue ;;
    esac
    [[ "$raw" =~ ^([A-Z][A-Z0-9_]*)=(.*)$ ]] ||
      die "$path:$line_no must be KEY=VALUE data"
    key=${BASH_REMATCH[1]}
    encoded=${BASH_REMATCH[2]}
    [ -z "${loaded_config_keys[$key]+x}" ] ||
      die "$path:$line_no duplicates configuration key $key"
    if [[ "$encoded" == \'*\' ]]; then
      [ "${#encoded}" -ge 2 ] && [ "${encoded: -1}" = "'" ] ||
        die "$path:$line_no has an unterminated single-quoted value"
      value=${encoded:1:${#encoded}-2}
      [[ "$value" != *"'"* ]] || die "$path:$line_no contains an embedded single quote"
    elif [[ "$encoded" == \"*\" ]]; then
      [ "${#encoded}" -ge 2 ] && [ "${encoded: -1}" = '"' ] ||
        die "$path:$line_no has an unterminated double-quoted value"
      value=${encoded:1:${#encoded}-2}
      [[ "$value" != *'$'* && "$value" != *'\'* ]] ||
        die "$path:$line_no double-quoted values cannot contain shell expansion or escapes"
    else
      [[ "$encoded" != *[[:space:]]* && "$encoded" != *[\;\&\|\<\>\(\)\'\"\$\\]* ]] ||
        die "$path:$line_no unquoted value contains shell syntax"
      value=$encoded
    fi
    [ -n "$value" ] || die "$path:$line_no contains an empty value for $key"
    printf -v "$key" '%s' "$value"
    export -n "$key" 2>/dev/null || true
    loaded_config_keys["$key"]=1
  done < "$path"
}

validate_data_file "$RIG_CONFIG_PATH" secret
validate_data_file "$PEER_CONFIG_PATH" public
load_data_file "$RIG_CONFIG_PATH"
load_data_file "$PEER_CONFIG_PATH"
UE_RUNTIME_LIB="$SCRIPT_DIR/../aws-devbox/ue-runtime-lib.sh"
[ -r "$UE_RUNTIME_LIB" ] || die "shared UE runtime contract is not readable: $UE_RUNTIME_LIB"
# shellcheck source=../aws-devbox/ue-runtime-lib.sh
. "$UE_RUNTIME_LIB"

required_rig_keys=(
  ESTATE_BIN_DIR ESTATE_DEPLOY_CONFIG_DIR ESTATE_RUN_DIR OAI_RIG_LOG_FILE
  KUBECONFIG_FILE
  OAI_ODU_CONFIG OAI_PNF_CONFIG OAI_PNF_RUNTIME_CONFIG
  OAI_UE_RUNTIME_CONFIG OAI_PNF_LOG_FILE OAI_UE_LOG_FILE
  ESTATE_PROCESS_SUPERVISION_MODE
  ESTATE_SYSTEMD_UNIT_PREFIX
  SMO_STATE_DIR RIC_STATE_DIR CU_CP_STATE_DIR CU_UP_STATE_DIR ODU_STATE_DIR
  SMO_LOG_DIR RIC_LOG_DIR CU_CP_LOG_DIR CU_UP_LOG_DIR ODU_LOG_DIR
  SMO_LOG_FILE RIC_LOG_FILE CU_CP_LOG_FILE CU_UP_LOG_FILE ODU_LOG_FILE
  IMSI SUBSCRIBER_K SUBSCRIBER_OPC SUBSCRIBER_AUTH_METHOD
  SUBSCRIBER_AMF SUBSCRIBER_SQN UE_MNC_SIZE UE_PDU_SESSION_ID
  UE_PDU_SESSION_TYPE UE_PDU_SESSION_DNN UE_PDU_SESSION_SST
  UE_PDU_SESSION_SD UE_SUBSCRIPTION_UE_AMBR_UPLINK
  UE_SUBSCRIPTION_UE_AMBR_DOWNLINK UE_SUBSCRIPTION_SESSION_AMBR_UPLINK
  UE_SUBSCRIPTION_SESSION_AMBR_DOWNLINK UE_SUBSCRIPTION_5QI
  UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL
  UE_TUNNEL_INTERFACE UE_TUNNEL_EXPECTED_CIDR
  UE_DATA_TEST_TARGET UE_DATA_PING_COUNT UE_DATA_PING_DEADLINE_SECONDS
  PDU_SESSION_ATTEMPTS PDU_SESSION_POLL_SECONDS UE_TEST_EVIDENCE_FILE
  CORE_NAMESPACE CORE_REQUIRED_NFS
  CORE_READY_NF_REGEX AMF_SERVICE AMF_PORT_NAME UDR_SERVICE UDR_PORT_NAME
  POSTGRES_POD POSTGRES_USER
  POSTGRES_DATABASE AMF_DEPLOYMENT AUSF_DEPLOYMENT AMF_ADDRESS_SOURCE
  UPF_DEPLOYMENT SMF_DEPLOYMENT CORE_UPF_CONFIGMAP CORE_SMF_CONFIGMAP
  CORE_EXPECTED_UPF_MODE CORE_EXPECTED_DEFAULT_QFI
  K3D_SERVER_CONTAINER
  K3D_NODE_NAME CORE_POD_CIDR CU_UP_N3_BIND_ADDR CORE_HOST_ROUTE_MODE
  CU_CP_N2_LOCAL_ADDR
  OAI_PNF_TRACE_LEVEL OAI_UE_RESOURCE_BLOCKS OAI_UE_NUMEROLOGY
  OAI_UE_BAND OAI_UE_CENTER_FREQUENCY_HZ OAI_UE_RX_ANTENNAS
  SMO_DASHBOARD_LISTEN_ADDR SMO_DASHBOARD_PUBLIC_HOST
  SMO_DASHBOARD_TLS_CERT_FILE SMO_DASHBOARD_TLS_KEY_FILE
  SMO_DASHBOARD_TLS_CERTIFICATE_POLICY SMO_DASHBOARD_TLS_VALID_DAYS
  SMO_A1_STATUS_CALLBACK_LISTENER_MODE SMO_A1_STATUS_CALLBACK_LISTEN_ADDR
  SMO_A1_STATUS_CALLBACK_URL
  SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE RIC_A1_CALLBACK_BEARER_TOKEN_FILE
  SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES
  SMO_A1_STATUS_CALLBACK_READ_HEADER_TIMEOUT
  SMO_A1_STATUS_CALLBACK_READ_TIMEOUT SMO_A1_STATUS_CALLBACK_WRITE_TIMEOUT
  SMO_A1_STATUS_CALLBACK_SHUTDOWN_TIMEOUT
  SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES
  SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT RIC_NODES_URL
  RIC_HTTP_REQUEST_TIMEOUT_SECONDS
  SMO_DASHBOARD_AUTH_MODE SMO_DASHBOARD_AUTH_USERNAME
  SMO_DASHBOARD_AUTH_PASSWORD SMO_DASHBOARD_AUTH_USERS_FILE
  SMO_DASHBOARD_AUTH_REALM
  NETCONF_USERNAME NETCONF_PASSWORD
  SMO_TOPOLOGY_TEMPLATE SMO_NETCONF_PASSWORD_FILE
  SMO_TOPOLOGY_FILE
  OAI_ODU_O1_CONFIG CU_CP_O1_CONFIG CU_UP_O1_CONFIG RIC_O1_CONFIG
  ODU_O1_CONFIG_DESTINATION CU_CP_O1_CONFIG_DESTINATION
  CU_UP_O1_CONFIG_DESTINATION RIC_O1_CONFIG_DESTINATION
  RIC_NETCONF_HOST_KEY_FILE CU_CP_NETCONF_HOST_KEY_FILE
  CU_UP_NETCONF_HOST_KEY_FILE ODU_NETCONF_HOST_KEY_FILE
  RIC_NETCONF_USERS_FILE CU_CP_NETCONF_USERS_FILE
  CU_UP_NETCONF_USERS_FILE ODU_NETCONF_USERS_FILE
  SMO_RUNTIME_CONFIG RIC_RUNTIME_CONFIG CU_CP_STARTUP_CONFIG
  CU_UP_STARTUP_CONFIG ODU_STARTUP_CONFIG
  SMO_TOPOLOGY_POLICY
  O1_CM_BOOTSTRAP_POLICY
  LOCAL_STARTUP_CONFIG_POLICY
  ODU_LOCAL_CONFIG_TOKEN CU_CP_LOCAL_CONFIG_TOKEN CU_UP_LOCAL_CONFIG_TOKEN
  ODU_LOCAL_CONFIG_TOKEN_FILE CU_CP_LOCAL_CONFIG_TOKEN_FILE
  CU_UP_LOCAL_CONFIG_TOKEN_FILE
  RIC_HTTP_BEARER_TOKEN RIC_HTTP_BEARER_TOKEN_FILE
  EXPECTED_E2_NODES CORE_LOG_LOOKBACK STALE_WAIT_ATTEMPTS
  STALE_KILL_AFTER_ATTEMPT STALE_POLL_SECONDS CLUSTER_READY_ATTEMPTS
  CLUSTER_READY_STREAK CLUSTER_READY_POLL_SECONDS CORE_READY_ATTEMPTS
  CORE_READY_POLL_SECONDS RIC_STARTUP_DELAY_SECONDS SMO_STARTUP_DELAY_SECONDS
  SMO_HTTPS_READY_ATTEMPTS SMO_HTTPS_READY_POLL_SECONDS
  CU_CP_STARTUP_DELAY_SECONDS CU_UP_STARTUP_DELAY_SECONDS
  ODU_STARTUP_DELAY_SECONDS PNF_READY_ATTEMPTS PNF_READY_POLL_SECONDS
  REGISTRATION_ATTEMPTS REGISTRATION_POLL_SECONDS ESTATE_IDLE_POLL_SECONDS
  DIAGNOSTICS_DIR N3_CAPTURE_INTERFACE N3_CAPTURE_UDP_PORT N3_CAPTURE_FILE
  F1U_CAPTURE_INTERFACE F1U_CAPTURE_UDP_PORT F1U_CAPTURE_FILE
  FAILURE_RETENTION_POLICY
)
required_peer_keys=(
  OAI_SOURCE_DIR OAI_SOURCE_REVISION OAI_PATCH_SERIES_DIR
  OAI_PROCESS_SUPERVISION_MODE OAI_PNF_CPU_PERCENT OAI_UE_CPU_PERCENT
  OAI_CPU_QUOTA_PERIOD OAI_UE_AMBIENT_CAPABILITIES
)
allowed_peer_runner_keys=(
  OAI_SHA OAI_PROCESS_WAIT_ATTEMPTS OAI_PROCESS_WAIT_SECONDS
  OAI_SUMMARY_WAIT_ATTEMPTS OAI_SUMMARY_WAIT_SECONDS OAI_STALE_STOP_WAIT_SECONDS
  OAI_RIG_CONFIG
)
allowed_rig_extension_keys=(TWO_UE_SECONDARY_IMSI NUE_IMSI_PREFIX NUE_IMSI_START
  CORE_HOST_ROUTE_GATEWAY CORE_HOST_ROUTE_DEVICE)
declare -A allowed_config_keys=()
for key in "${required_rig_keys[@]}" "${required_peer_keys[@]}" \
  "${allowed_peer_runner_keys[@]}" "${allowed_rig_extension_keys[@]}"; do
  allowed_config_keys["$key"]=1
done
for key in "${!loaded_config_keys[@]}"; do
  [ -n "${allowed_config_keys[$key]+x}" ] ||
    die "unknown configuration key $key in selected rig/peer data"
done
for key in "${required_rig_keys[@]}"; do
  [ -n "${!key-}" ] || die "missing required $key in $RIG_CONFIG_PATH"
done
for key in "${required_peer_keys[@]}"; do
  [ -n "${!key-}" ] || die "missing required $key in $PEER_CONFIG_PATH"
done

BIN=$ESTATE_BIN_DIR
DEPLOY=$ESTATE_DEPLOY_CONFIG_DIR
RUN=$ESTATE_RUN_DIR
export KUBECONFIG=$KUBECONFIG_FILE
[ "$ESTATE_PROCESS_SUPERVISION_MODE" = systemd-system-units ] ||
  die "ESTATE_PROCESS_SUPERVISION_MODE must be systemd-system-units"
[[ "$ESTATE_SYSTEMD_UNIT_PREFIX" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$ ]] ||
  die "ESTATE_SYSTEMD_UNIT_PREFIX must be a portable systemd unit prefix"
[ "$OAI_PROCESS_SUPERVISION_MODE" = systemd-user-scope ] ||
  die "OAI_PROCESS_SUPERVISION_MODE must be systemd-user-scope"
for path_key in ESTATE_BIN_DIR ESTATE_DEPLOY_CONFIG_DIR ESTATE_RUN_DIR OAI_RIG_LOG_FILE KUBECONFIG_FILE \
  OAI_ODU_CONFIG OAI_PNF_CONFIG OAI_PNF_RUNTIME_CONFIG OAI_UE_RUNTIME_CONFIG \
  OAI_PNF_LOG_FILE OAI_UE_LOG_FILE OAI_SOURCE_DIR OAI_PATCH_SERIES_DIR UE_TEST_EVIDENCE_FILE \
  SMO_STATE_DIR RIC_STATE_DIR CU_CP_STATE_DIR CU_UP_STATE_DIR ODU_STATE_DIR \
  SMO_LOG_DIR RIC_LOG_DIR CU_CP_LOG_DIR CU_UP_LOG_DIR ODU_LOG_DIR \
  SMO_LOG_FILE RIC_LOG_FILE CU_CP_LOG_FILE CU_UP_LOG_FILE ODU_LOG_FILE \
  SMO_DASHBOARD_TLS_CERT_FILE SMO_DASHBOARD_TLS_KEY_FILE \
  SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE RIC_A1_CALLBACK_BEARER_TOKEN_FILE \
  SMO_DASHBOARD_AUTH_USERS_FILE SMO_NETCONF_PASSWORD_FILE \
  RIC_HTTP_BEARER_TOKEN_FILE ODU_LOCAL_CONFIG_TOKEN_FILE \
  CU_CP_LOCAL_CONFIG_TOKEN_FILE CU_UP_LOCAL_CONFIG_TOKEN_FILE \
  SMO_TOPOLOGY_TEMPLATE OAI_ODU_O1_CONFIG \
  CU_CP_O1_CONFIG CU_UP_O1_CONFIG RIC_O1_CONFIG SMO_TOPOLOGY_FILE \
  ODU_O1_CONFIG_DESTINATION \
  CU_CP_O1_CONFIG_DESTINATION CU_UP_O1_CONFIG_DESTINATION \
  RIC_O1_CONFIG_DESTINATION RIC_NETCONF_HOST_KEY_FILE \
  CU_CP_NETCONF_HOST_KEY_FILE CU_UP_NETCONF_HOST_KEY_FILE \
  ODU_NETCONF_HOST_KEY_FILE RIC_NETCONF_USERS_FILE \
  CU_CP_NETCONF_USERS_FILE CU_UP_NETCONF_USERS_FILE \
  ODU_NETCONF_USERS_FILE SMO_RUNTIME_CONFIG RIC_RUNTIME_CONFIG \
  CU_CP_STARTUP_CONFIG CU_UP_STARTUP_CONFIG ODU_STARTUP_CONFIG \
  DIAGNOSTICS_DIR N3_CAPTURE_FILE F1U_CAPTURE_FILE; do
  [[ "${!path_key}" = /* ]] || die "$path_key must be an absolute path"
done
[ "$(dirname -- "$N3_CAPTURE_FILE")" = "$DIAGNOSTICS_DIR" ] ||
  die "N3_CAPTURE_FILE must be located directly in DIAGNOSTICS_DIR"
[ "$(dirname -- "$F1U_CAPTURE_FILE")" = "$DIAGNOSTICS_DIR" ] ||
  die "F1U_CAPTURE_FILE must be located directly in DIAGNOSTICS_DIR"
[[ "$N3_CAPTURE_INTERFACE" =~ ^[A-Za-z0-9_.:-]{1,64}$ ]] ||
  die "N3_CAPTURE_INTERFACE must be an explicit portable interface name"
[[ "$F1U_CAPTURE_INTERFACE" =~ ^[A-Za-z0-9_.:-]{1,64}$ ]] ||
  die "F1U_CAPTURE_INTERFACE must be an explicit portable interface name"
[[ "$N3_CAPTURE_UDP_PORT" =~ ^[0-9]+$ ]] &&
  [ "$N3_CAPTURE_UDP_PORT" -ge 1 ] && [ "$N3_CAPTURE_UDP_PORT" -le 65535 ] ||
  die "N3_CAPTURE_UDP_PORT must be in 1..65535"
[[ "$F1U_CAPTURE_UDP_PORT" =~ ^[0-9]+$ ]] &&
  [ "$F1U_CAPTURE_UDP_PORT" -ge 1 ] && [ "$F1U_CAPTURE_UDP_PORT" -le 65535 ] ||
  die "F1U_CAPTURE_UDP_PORT must be in 1..65535"
[[ "$CORE_EXPECTED_DEFAULT_QFI" =~ ^[0-9]+$ ]] &&
  [ "$CORE_EXPECTED_DEFAULT_QFI" -ge 1 ] && [ "$CORE_EXPECTED_DEFAULT_QFI" -le 63 ] ||
  die "CORE_EXPECTED_DEFAULT_QFI must be in 1..63"
[ "$CORE_EXPECTED_UPF_MODE" = socket ] ||
  die "the AWS host-to-pod N3 architecture requires CORE_EXPECTED_UPF_MODE=socket"
case "$FAILURE_RETENTION_POLICY" in
  retain-estate-for-diagnostics|stop-all) ;;
  *) die "FAILURE_RETENTION_POLICY must be retain-estate-for-diagnostics or stop-all" ;;
esac
[ -d "$BIN" ] || die "estate binary directory is missing: $BIN"
[ -d "$DEPLOY" ] || die "estate deployment directory is missing: $DEPLOY"
[ -r "$KUBECONFIG" ] || die "Kubernetes configuration is not readable: $KUBECONFIG"
[ -r "$OAI_ODU_CONFIG" ] || die "required O-DU config is not readable: $OAI_ODU_CONFIG"
[ -r "$OAI_PNF_CONFIG" ] || die "required OAI PNF config is not readable: $OAI_PNF_CONFIG"
[ -d "$OAI_PATCH_SERIES_DIR" ] || die "OAI patch series directory is missing: $OAI_PATCH_SERIES_DIR"
[ "$(dirname -- "$OAI_PNF_RUNTIME_CONFIG")" = "$RUN" ] ||
  die "OAI_PNF_RUNTIME_CONFIG must be directly inside ESTATE_RUN_DIR"
[ "$(dirname -- "$OAI_UE_RUNTIME_CONFIG")" = "$RUN" ] ||
  die "OAI_UE_RUNTIME_CONFIG must be directly inside ESTATE_RUN_DIR"
[ "$(dirname -- "$OAI_PNF_LOG_FILE")" = "$RUN" ] ||
  die "OAI_PNF_LOG_FILE must be directly inside ESTATE_RUN_DIR"
[ "$(dirname -- "$OAI_UE_LOG_FILE")" = "$RUN" ] ||
  die "OAI_UE_LOG_FILE must be directly inside ESTATE_RUN_DIR"
[ "$(dirname -- "$SMO_RUNTIME_CONFIG")" = "$RUN" ] ||
  die "SMO_RUNTIME_CONFIG must be directly inside ESTATE_RUN_DIR"
[ "$(dirname -- "$RIC_RUNTIME_CONFIG")" = "$RUN" ] ||
  die "RIC_RUNTIME_CONFIG must be directly inside ESTATE_RUN_DIR"

[[ "$IMSI" =~ ^[0-9]{15}$ ]] || die "IMSI must contain exactly 15 digits"
[[ "$SUBSCRIBER_K" =~ ^[[:xdigit:]]{32}$ ]] || die "SUBSCRIBER_K must contain 32 hexadecimal digits"
[[ "$SUBSCRIBER_OPC" =~ ^[[:xdigit:]]{32}$ ]] || die "SUBSCRIBER_OPC must contain 32 hexadecimal digits"
[[ "$SUBSCRIBER_AUTH_METHOD" =~ ^[A-Z0-9_]+$ ]] || die "SUBSCRIBER_AUTH_METHOD contains unsupported characters"
[[ "$SUBSCRIBER_AMF" =~ ^[[:xdigit:]]{4}$ ]] || die "SUBSCRIBER_AMF must contain 4 hexadecimal digits"
[[ "$SUBSCRIBER_SQN" =~ ^[[:xdigit:]]{12}$ ]] || die "SUBSCRIBER_SQN must contain 12 hexadecimal digits"
ue_runtime_validate_common || die "protected UE runtime contract is invalid"
[ "$UE_PDU_SESSION_TYPE" = IPv4 ] ||
  die "the one-UE IPv4 data-plane gate requires UE_PDU_SESSION_TYPE=IPv4"
for ambr_key in UE_SUBSCRIPTION_UE_AMBR_UPLINK UE_SUBSCRIPTION_UE_AMBR_DOWNLINK \
  UE_SUBSCRIPTION_SESSION_AMBR_UPLINK UE_SUBSCRIPTION_SESSION_AMBR_DOWNLINK; do
  [[ "${!ambr_key}" =~ ^[1-9][0-9]*\ (bps|Kbps|Mbps|Gbps|Tbps)$ ]] ||
    die "$ambr_key must be an explicit 3GPP BitRate value"
done
[[ "$UE_SUBSCRIPTION_5QI" =~ ^[0-9]+$ ]] &&
  [ "$UE_SUBSCRIPTION_5QI" -ge 1 ] && [ "$UE_SUBSCRIPTION_5QI" -le 255 ] ||
  die "UE_SUBSCRIPTION_5QI must be in 1..255"
[[ "$UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL" =~ ^[0-9]+$ ]] &&
  [ "$UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL" -ge 1 ] &&
  [ "$UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL" -le 15 ] ||
  die "UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL must be in 1..15"
[ "$AMF_ADDRESS_SOURCE" = load-balancer-ip ] ||
  die "AMF_ADDRESS_SOURCE must explicitly select load-balancer-ip"

is_ipv4() {
  local candidate=$1 octet
  local -a octets
  [[ "$candidate" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || return 1
  IFS=. read -r -a octets <<< "$candidate"
  for octet in "${octets[@]}"; do
    [ "$((10#$octet))" -le 255 ] || return 1
  done
}

[[ "$CORE_POD_CIDR" =~ ^([^/]+)/([0-9]{1,2})$ ]] ||
  die "CORE_POD_CIDR must be an explicit IPv4 CIDR"
CORE_POD_NETWORK=${BASH_REMATCH[1]}
CORE_POD_PREFIX=${BASH_REMATCH[2]}
is_ipv4 "$CORE_POD_NETWORK" || die "CORE_POD_CIDR has an invalid IPv4 network"
[ "$((10#$CORE_POD_PREFIX))" -le 32 ] || die "CORE_POD_CIDR prefix must be 0..32"
[[ "$CU_UP_N3_BIND_ADDR" =~ ^([^:]+):([0-9]{1,5})$ ]] ||
  die "CU_UP_N3_BIND_ADDR must be an explicit IPv4:port endpoint"
CU_UP_N3_BIND_HOST=${BASH_REMATCH[1]}
CU_UP_N3_BIND_PORT=${BASH_REMATCH[2]}
is_ipv4 "$CU_UP_N3_BIND_HOST" || die "CU_UP_N3_BIND_ADDR host must be IPv4"
[[ "$CU_UP_N3_BIND_HOST" != 127.* && "$CU_UP_N3_BIND_HOST" != 0.0.0.0 ]] ||
  die "CU_UP_N3_BIND_ADDR must be a non-loopback, non-wildcard host address"
[ "$((10#$CU_UP_N3_BIND_PORT))" -ge 1 ] &&
  [ "$((10#$CU_UP_N3_BIND_PORT))" -le 65535 ] ||
  die "CU_UP_N3_BIND_ADDR port must be in 1..65535"
# Where the core's pod network is reached from this host. `k3d-local`: the
# k3d node runs on this host and the pod route goes via its Docker bridge
# (resolved from live container state). `gateway`: the core runs on another
# host that forwards into its k3d/pod networks; the pod route goes via that
# host's address on the named local device (the two-box gnb-dev/gnb-access
# split).
case "$CORE_HOST_ROUTE_MODE" in
  k3d-local) ;;
  gateway)
    is_ipv4 "$CORE_HOST_ROUTE_GATEWAY" ||
      die "CORE_HOST_ROUTE_GATEWAY must be the IPv4 address of the host that routes into the core when CORE_HOST_ROUTE_MODE=gateway"
    [[ "$CORE_HOST_ROUTE_DEVICE" =~ ^[A-Za-z0-9_.:-]{1,64}$ ]] ||
      die "CORE_HOST_ROUTE_DEVICE must be the local interface toward CORE_HOST_ROUTE_GATEWAY when CORE_HOST_ROUTE_MODE=gateway"
    ;;
  *) die "CORE_HOST_ROUTE_MODE must be k3d-local or gateway" ;;
esac

ipv4_to_uint32() {
  local candidate=$1 output_name=$2
  local a b c d
  is_ipv4 "$candidate" || return 1
  IFS=. read -r a b c d <<< "$candidate"
  printf -v "$output_name" '%u' "$(((10#$a << 24) | (10#$b << 16) | (10#$c << 8) | 10#$d))"
}

[[ "$UE_TUNNEL_INTERFACE" =~ ^[A-Za-z0-9_.:-]{1,15}$ ]] ||
  die "UE_TUNNEL_INTERFACE must be a portable Linux interface name"
[[ "$UE_TUNNEL_EXPECTED_CIDR" =~ ^([^/]+)/([0-9]{1,2})$ ]] ||
  die "UE_TUNNEL_EXPECTED_CIDR must be an explicit IPv4 CIDR"
UE_EXPECTED_NETWORK=${BASH_REMATCH[1]}
UE_EXPECTED_PREFIX=${BASH_REMATCH[2]}
is_ipv4 "$UE_EXPECTED_NETWORK" || die "UE_TUNNEL_EXPECTED_CIDR has an invalid IPv4 network"
[ "$((10#$UE_EXPECTED_PREFIX))" -le 32 ] || die "UE_TUNNEL_EXPECTED_CIDR prefix must be 0..32"
ipv4_to_uint32 "$UE_EXPECTED_NETWORK" UE_EXPECTED_NETWORK_INT ||
  die "cannot normalize UE_TUNNEL_EXPECTED_CIDR"
if [ "$UE_EXPECTED_PREFIX" -eq 0 ]; then
  UE_EXPECTED_MASK_INT=0
else
  UE_EXPECTED_MASK_INT=$(((0xFFFFFFFF << (32 - 10#$UE_EXPECTED_PREFIX)) & 0xFFFFFFFF))
fi
[ "$((UE_EXPECTED_NETWORK_INT & UE_EXPECTED_MASK_INT))" -eq "$UE_EXPECTED_NETWORK_INT" ] ||
  die "UE_TUNNEL_EXPECTED_CIDR must contain a network-aligned base address"
is_ipv4 "$UE_DATA_TEST_TARGET" || die "UE_DATA_TEST_TARGET must be a numeric IPv4 address"
[ "$(dirname -- "$UE_TEST_EVIDENCE_FILE")" = "$RUN" ] ||
  die "UE_TEST_EVIDENCE_FILE must be located directly in ESTATE_RUN_DIR"

ric_url_pattern='^http://([^:]+):([0-9]+)/nodes$'
[[ "$RIC_NODES_URL" =~ $ric_url_pattern ]] ||
  die "RIC_NODES_URL must be the explicit loopback HTTP /nodes endpoint"
RIC_NODES_HOST=${BASH_REMATCH[1]}
RIC_NODES_PORT=${BASH_REMATCH[2]}
is_ipv4 "$RIC_NODES_HOST" && [[ "$RIC_NODES_HOST" == 127.* ]] ||
  die "RIC_NODES_URL must use a loopback IPv4 host"
[ "$RIC_NODES_PORT" -ge 1 ] && [ "$RIC_NODES_PORT" -le 65535 ] ||
  die "RIC_NODES_URL port must be 1..65535"

for mapping in \
  "$SMO_LOG_DIR:$SMO_LOG_FILE" "$RIC_LOG_DIR:$RIC_LOG_FILE" \
  "$CU_CP_LOG_DIR:$CU_CP_LOG_FILE" "$CU_UP_LOG_DIR:$CU_UP_LOG_FILE" \
  "$ODU_LOG_DIR:$ODU_LOG_FILE"; do
  configured_log_dir=${mapping%%:*}
  configured_log_file=${mapping#*:}
  [ "$(dirname -- "$configured_log_file")" = "$configured_log_dir" ] ||
    die "configured log file must be directly inside its configured component log directory: $configured_log_file"
done

path_belongs_to_state_dir() {
  local path=$1 state_dir=$2 label=$3
  case "$path" in
    "$state_dir"/*) ;;
    *) die "$label must be inside its component state directory" ;;
  esac
}
path_belongs_to_state_dir "$SMO_DASHBOARD_TLS_CERT_FILE" "$SMO_STATE_DIR" SMO_DASHBOARD_TLS_CERT_FILE
path_belongs_to_state_dir "$SMO_DASHBOARD_TLS_KEY_FILE" "$SMO_STATE_DIR" SMO_DASHBOARD_TLS_KEY_FILE
path_belongs_to_state_dir "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" "$SMO_STATE_DIR" SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE
path_belongs_to_state_dir "$SMO_DASHBOARD_AUTH_USERS_FILE" "$SMO_STATE_DIR" SMO_DASHBOARD_AUTH_USERS_FILE
path_belongs_to_state_dir "$SMO_NETCONF_PASSWORD_FILE" "$SMO_STATE_DIR" SMO_NETCONF_PASSWORD_FILE
path_belongs_to_state_dir "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" "$RIC_STATE_DIR" RIC_A1_CALLBACK_BEARER_TOKEN_FILE
path_belongs_to_state_dir "$RIC_HTTP_BEARER_TOKEN_FILE" "$RIC_STATE_DIR" RIC_HTTP_BEARER_TOKEN_FILE
path_belongs_to_state_dir "$ODU_LOCAL_CONFIG_TOKEN_FILE" "$ODU_STATE_DIR" ODU_LOCAL_CONFIG_TOKEN_FILE
path_belongs_to_state_dir "$CU_CP_LOCAL_CONFIG_TOKEN_FILE" "$CU_CP_STATE_DIR" CU_CP_LOCAL_CONFIG_TOKEN_FILE
path_belongs_to_state_dir "$CU_UP_LOCAL_CONFIG_TOKEN_FILE" "$CU_UP_STATE_DIR" CU_UP_LOCAL_CONFIG_TOKEN_FILE
path_belongs_to_state_dir "$SMO_TOPOLOGY_FILE" "$SMO_STATE_DIR" SMO_TOPOLOGY_FILE
path_belongs_to_state_dir "$RIC_O1_CONFIG_DESTINATION" "$RIC_STATE_DIR" RIC_O1_CONFIG_DESTINATION
path_belongs_to_state_dir "$CU_CP_O1_CONFIG_DESTINATION" "$CU_CP_STATE_DIR" CU_CP_O1_CONFIG_DESTINATION
path_belongs_to_state_dir "$CU_UP_O1_CONFIG_DESTINATION" "$CU_UP_STATE_DIR" CU_UP_O1_CONFIG_DESTINATION
path_belongs_to_state_dir "$ODU_O1_CONFIG_DESTINATION" "$ODU_STATE_DIR" ODU_O1_CONFIG_DESTINATION
path_belongs_to_state_dir "$RIC_NETCONF_HOST_KEY_FILE" "$RIC_STATE_DIR" RIC_NETCONF_HOST_KEY_FILE
path_belongs_to_state_dir "$CU_CP_NETCONF_HOST_KEY_FILE" "$CU_CP_STATE_DIR" CU_CP_NETCONF_HOST_KEY_FILE
path_belongs_to_state_dir "$CU_UP_NETCONF_HOST_KEY_FILE" "$CU_UP_STATE_DIR" CU_UP_NETCONF_HOST_KEY_FILE
path_belongs_to_state_dir "$ODU_NETCONF_HOST_KEY_FILE" "$ODU_STATE_DIR" ODU_NETCONF_HOST_KEY_FILE
path_belongs_to_state_dir "$RIC_NETCONF_USERS_FILE" "$RIC_STATE_DIR" RIC_NETCONF_USERS_FILE
path_belongs_to_state_dir "$CU_CP_NETCONF_USERS_FILE" "$CU_CP_STATE_DIR" CU_CP_NETCONF_USERS_FILE
path_belongs_to_state_dir "$CU_UP_NETCONF_USERS_FILE" "$CU_UP_STATE_DIR" CU_UP_NETCONF_USERS_FILE
path_belongs_to_state_dir "$ODU_NETCONF_USERS_FILE" "$ODU_STATE_DIR" ODU_NETCONF_USERS_FILE
path_belongs_to_state_dir "$CU_CP_STARTUP_CONFIG" "$CU_CP_STATE_DIR" CU_CP_STARTUP_CONFIG
path_belongs_to_state_dir "$CU_UP_STARTUP_CONFIG" "$CU_UP_STATE_DIR" CU_UP_STARTUP_CONFIG
path_belongs_to_state_dir "$ODU_STARTUP_CONFIG" "$ODU_STATE_DIR" ODU_STARTUP_CONFIG

dashboard_bind_pattern='^([^:]+):([0-9]+)$'
[[ "$SMO_DASHBOARD_LISTEN_ADDR" =~ $dashboard_bind_pattern ]] ||
  die "SMO_DASHBOARD_LISTEN_ADDR must be an explicit IPv4:port"
DASHBOARD_BIND_HOST=${BASH_REMATCH[1]}
DASHBOARD_BIND_PORT=${BASH_REMATCH[2]}
is_ipv4 "$DASHBOARD_BIND_HOST" || die "SMO_DASHBOARD_LISTEN_ADDR host must be IPv4"
[ "$DASHBOARD_BIND_HOST" != "0.0.0.0" ] && [[ "$DASHBOARD_BIND_HOST" != 127.* ]] ||
  die "SMO_DASHBOARD_LISTEN_ADDR must be the instance private IPv4, not wildcard or loopback"
[ "$DASHBOARD_BIND_PORT" -ge 1 ] && [ "$DASHBOARD_BIND_PORT" -le 65535 ] ||
  die "SMO_DASHBOARD_LISTEN_ADDR port must be 1..65535"

[[ "$SMO_DASHBOARD_PUBLIC_HOST" != REPLACE_WITH_* ]] ||
  die "SMO_DASHBOARD_PUBLIC_HOST must be operator supplied"
if is_ipv4 "$SMO_DASHBOARD_PUBLIC_HOST"; then
  DASHBOARD_TLS_SAN="IP:$SMO_DASHBOARD_PUBLIC_HOST"
  DASHBOARD_TLS_HOST_KIND=ip
else
  [[ "$SMO_DASHBOARD_PUBLIC_HOST" != *[!0-9.]* ]] &&
    die "SMO_DASHBOARD_PUBLIC_HOST resembles an invalid IPv4 address"
  [ "${#SMO_DASHBOARD_PUBLIC_HOST}" -le 253 ] ||
    die "SMO_DASHBOARD_PUBLIC_HOST DNS name exceeds 253 characters"
  IFS=. read -r -a dashboard_dns_labels <<< "$SMO_DASHBOARD_PUBLIC_HOST"
  [ "${#dashboard_dns_labels[@]}" -gt 0 ] || die "SMO_DASHBOARD_PUBLIC_HOST DNS name is empty"
  dashboard_dns_label_pattern='^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$'
  for label in "${dashboard_dns_labels[@]}"; do
    [[ "$label" =~ $dashboard_dns_label_pattern ]] ||
      die "SMO_DASHBOARD_PUBLIC_HOST contains an invalid DNS label"
  done
  DASHBOARD_TLS_SAN="DNS:$SMO_DASHBOARD_PUBLIC_HOST"
  DASHBOARD_TLS_HOST_KIND=dns
fi
[[ "$SMO_DASHBOARD_TLS_CERT_FILE" = /* ]] ||
  die "SMO_DASHBOARD_TLS_CERT_FILE must be an absolute path"
[[ "$SMO_DASHBOARD_TLS_KEY_FILE" = /* ]] ||
  die "SMO_DASHBOARD_TLS_KEY_FILE must be an absolute path"
[ "$SMO_DASHBOARD_TLS_CERT_FILE" != "$SMO_DASHBOARD_TLS_KEY_FILE" ] ||
  die "dashboard TLS certificate and key paths must differ"
case "$SMO_DASHBOARD_TLS_CERTIFICATE_POLICY" in
  replace|initialize-missing) ;;
  *) die "SMO_DASHBOARD_TLS_CERTIFICATE_POLICY must be replace or initialize-missing" ;;
esac
[[ "$SMO_DASHBOARD_TLS_VALID_DAYS" =~ ^[0-9]+$ ]] &&
  [ "$SMO_DASHBOARD_TLS_VALID_DAYS" -ge 1 ] && [ "$SMO_DASHBOARD_TLS_VALID_DAYS" -le 825 ] ||
  die "SMO_DASHBOARD_TLS_VALID_DAYS must be 1..825"

[ "$SMO_A1_STATUS_CALLBACK_LISTENER_MODE" = "dedicated-loopback" ] ||
  die "SMO_A1_STATUS_CALLBACK_LISTENER_MODE must be dedicated-loopback for AWS"
[[ "$SMO_A1_STATUS_CALLBACK_LISTEN_ADDR" =~ $dashboard_bind_pattern ]] ||
  die "SMO_A1_STATUS_CALLBACK_LISTEN_ADDR must be an explicit IPv4:port"
A1_CALLBACK_BIND_HOST=${BASH_REMATCH[1]}
A1_CALLBACK_BIND_PORT=${BASH_REMATCH[2]}
is_ipv4 "$A1_CALLBACK_BIND_HOST" && [[ "$A1_CALLBACK_BIND_HOST" == 127.* ]] ||
  die "SMO_A1_STATUS_CALLBACK_LISTEN_ADDR must use a loopback IPv4 host"
[ "$A1_CALLBACK_BIND_PORT" -ge 1 ] && [ "$A1_CALLBACK_BIND_PORT" -le 65535 ] ||
  die "SMO_A1_STATUS_CALLBACK_LISTEN_ADDR port must be 1..65535"
[ "$SMO_A1_STATUS_CALLBACK_URL" = "http://$SMO_A1_STATUS_CALLBACK_LISTEN_ADDR/a1/status" ] ||
  die "SMO_A1_STATUS_CALLBACK_URL must exactly match the dedicated loopback listener"
[[ "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" = /* ]] ||
  die "SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE must be an absolute path"
[[ "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" = /* ]] ||
  die "RIC_A1_CALLBACK_BEARER_TOKEN_FILE must be an absolute path"
[ "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" ] ||
  die "RIC sender and SMO receiver must use component-owned callback bearer files"
[[ "$SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES" =~ ^[0-9]+$ ]] &&
  [ "$SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES" -gt 0 ] ||
  die "SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES must be greater than zero"
command -v openssl >/dev/null 2>&1 || die "openssl is required for dashboard TLS provisioning"
command -v curl >/dev/null 2>&1 || die "curl is required for dashboard HTTPS readiness verification"
[ "$SMO_DASHBOARD_AUTH_MODE" = "basic" ] ||
  die "SMO_DASHBOARD_AUTH_MODE must be explicitly basic for the AWS public dashboard"
[[ "$SMO_DASHBOARD_AUTH_USERNAME" != REPLACE_WITH_* ]] ||
  die "SMO_DASHBOARD_AUTH_USERNAME must be operator supplied"
[[ "$SMO_DASHBOARD_AUTH_PASSWORD" != REPLACE_WITH_* ]] ||
  die "SMO_DASHBOARD_AUTH_PASSWORD must be operator supplied"
[[ "$SMO_DASHBOARD_AUTH_REALM" != REPLACE_WITH_* ]] ||
  die "SMO_DASHBOARD_AUTH_REALM must be operator supplied"
[[ "$SMO_DASHBOARD_AUTH_USERNAME" =~ ^[A-Za-z_][A-Za-z0-9_.-]{0,63}$ ]] ||
  die "SMO_DASHBOARD_AUTH_USERNAME must be a portable 1..64 character account name"
# Lab policy: dashboard password length relaxed to admit simple operator
# credentials (e.g. admin/admin) on the functional-test lab. Production
# hardening restores the >=16 minimum.
[ "${#SMO_DASHBOARD_AUTH_PASSWORD}" -ge 4 ] ||
  die "SMO_DASHBOARD_AUTH_PASSWORD must contain at least 4 characters"
[ "${#SMO_DASHBOARD_AUTH_PASSWORD}" -le 4096 ] ||
  die "SMO_DASHBOARD_AUTH_PASSWORD must contain no more than 4096 characters"
[[ "$SMO_DASHBOARD_AUTH_PASSWORD" != *$'\r'* && "$SMO_DASHBOARD_AUTH_PASSWORD" != *$'\n'* ]] ||
  die "SMO_DASHBOARD_AUTH_PASSWORD must be a single line"
[[ "$SMO_DASHBOARD_AUTH_USERS_FILE" = /* ]] ||
  die "SMO_DASHBOARD_AUTH_USERS_FILE must be an absolute path"
[ "$SMO_DASHBOARD_AUTH_USERS_FILE" != "$SMO_NETCONF_PASSWORD_FILE" ] ||
  die "dashboard and NETCONF credentials must use different files"
[ "$SMO_DASHBOARD_TLS_KEY_FILE" != "$SMO_DASHBOARD_AUTH_USERS_FILE" ] &&
  [ "$SMO_DASHBOARD_TLS_KEY_FILE" != "$SMO_NETCONF_PASSWORD_FILE" ] &&
  [ "$SMO_DASHBOARD_TLS_CERT_FILE" != "$SMO_DASHBOARD_AUTH_USERS_FILE" ] &&
  [ "$SMO_DASHBOARD_TLS_CERT_FILE" != "$SMO_NETCONF_PASSWORD_FILE" ] ||
  die "dashboard TLS material must not share a credential file path"
[ "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_DASHBOARD_AUTH_USERS_FILE" ] &&
  [ "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_NETCONF_PASSWORD_FILE" ] &&
  [ "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_DASHBOARD_TLS_KEY_FILE" ] &&
  [ "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_DASHBOARD_TLS_CERT_FILE" ] ||
  die "A1 callback bearer must use its own credential file"
[ "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_DASHBOARD_AUTH_USERS_FILE" ] &&
  [ "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_NETCONF_PASSWORD_FILE" ] &&
  [ "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_DASHBOARD_TLS_KEY_FILE" ] &&
  [ "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" != "$SMO_DASHBOARD_TLS_CERT_FILE" ] ||
  die "RIC A1 callback bearer must use its own component-owned file"
dashboard_realm_pattern='^[A-Za-z0-9][A-Za-z0-9._/@ -]{0,127}$'
[[ "$SMO_DASHBOARD_AUTH_REALM" =~ $dashboard_realm_pattern ]] ||
  die "SMO_DASHBOARD_AUTH_REALM must be 1..128 portable display characters"
[ "${#RIC_HTTP_BEARER_TOKEN}" -ge 32 ] || die "RIC_HTTP_BEARER_TOKEN must contain at least 32 characters"
[ "$RIC_HTTP_BEARER_TOKEN_FILE" != "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" ] ||
  die "RIC HTTP and A1 callback bearer credentials must use different files"
[ "${#ODU_LOCAL_CONFIG_TOKEN}" -ge 32 ] || die "ODU_LOCAL_CONFIG_TOKEN must contain at least 32 characters"
[ "${#CU_CP_LOCAL_CONFIG_TOKEN}" -ge 32 ] || die "CU_CP_LOCAL_CONFIG_TOKEN must contain at least 32 characters"
[ "${#CU_UP_LOCAL_CONFIG_TOKEN}" -ge 32 ] || die "CU_UP_LOCAL_CONFIG_TOKEN must contain at least 32 characters"
[[ "$NETCONF_USERNAME" =~ ^[A-Za-z_][A-Za-z0-9_.-]{0,63}$ ]] ||
  die "NETCONF_USERNAME must be a portable 1..64 character account name"
[ "${#NETCONF_PASSWORD}" -ge 16 ] || die "NETCONF_PASSWORD must contain at least 16 characters"
[[ "$SMO_NETCONF_PASSWORD_FILE" = /* ]] ||
  die "SMO_NETCONF_PASSWORD_FILE must be an absolute path"
for cfg in "$SMO_TOPOLOGY_TEMPLATE" "$OAI_ODU_O1_CONFIG" "$CU_CP_O1_CONFIG" "$CU_UP_O1_CONFIG" "$RIC_O1_CONFIG"; do
  [ -r "$cfg" ] || die "required management config is not readable: $cfg"
done
jq -e '
    .schema_version == "mmt.smo.topology/v3" and
    .revision == 0 and
    (.components | type == "array" and length == 4) and
    ([.components[].role] | sort == ["near-rt-ric", "o-cu-cp", "o-cu-up", "o-du"]) and
    (.gnbs | type == "array" and length == 1) and
    all(.components[];
      (.o1.address | type == "string" and length > 0) and
      (.observability.snapshot_url | type == "string" and length > 0) and
      (.observability | has("effective_config_instance")) and
      (.observability | has("auth_mode")) and
      (if .role == "near-rt-ric" then
         .observability.scope == "ric-domain" and
         .observability.effective_config_url == "" and
         .observability.effective_config_instance == "" and
         .observability.auth_mode == "bearer-file" and
         (.observability.bearer_token_file | startswith("/"))
       elif .role == "o-cu-cp" then
         .observability.scope == "gnb" and
         (.observability.effective_config_url | length > 0) and
         .observability.effective_config_instance == "dev-cu-cp" and
         .observability.auth_mode == "none" and
         .observability.bearer_token_file == ""
       elif .role == "o-cu-up" then
         .observability.scope == "gnb" and
         (.observability.effective_config_url | length > 0) and
         .observability.effective_config_instance == "dev-cu-up" and
         .observability.auth_mode == "none" and
         .observability.bearer_token_file == ""
       elif .role == "o-du" then
         .observability.scope == "gnb" and
         (.observability.effective_config_url | length > 0) and
         .observability.effective_config_instance == "oai-du-1" and
         .observability.auth_mode == "none" and
         .observability.bearer_token_file == ""
       else false end))
  ' "$SMO_TOPOLOGY_TEMPLATE" >/dev/null ||
  die "SMO topology template must satisfy the revision-0 v1 component and observability contract"
for cfg in "$OAI_ODU_O1_CONFIG" "$CU_CP_O1_CONFIG" "$CU_UP_O1_CONFIG" "$RIC_O1_CONFIG"; do
  jq -e 'type == "object"' "$cfg" >/dev/null ||
    die "O1 CM config must be a JSON object: $cfg"
done
case "$SMO_TOPOLOGY_POLICY" in
  replace|initialize-missing) ;;
  *) die "SMO_TOPOLOGY_POLICY must be replace or initialize-missing" ;;
esac
case "$O1_CM_BOOTSTRAP_POLICY" in
  replace|initialize-missing) ;;
  *) die "O1_CM_BOOTSTRAP_POLICY must be replace or initialize-missing" ;;
esac
case "$LOCAL_STARTUP_CONFIG_POLICY" in
  replace|initialize-missing) ;;
  *) die "LOCAL_STARTUP_CONFIG_POLICY must be replace or initialize-missing" ;;
esac
[[ "$OAI_SOURCE_REVISION" =~ ^[0-9a-f]{40}$ ]] || die "OAI_SOURCE_REVISION must be one exact 40-character commit"
[ -d "$OAI_SOURCE_DIR/.git" ] || die "OAI_SOURCE_DIR is not a Git checkout: $OAI_SOURCE_DIR"
OAI_ACTUAL_REVISION=$(git -C "$OAI_SOURCE_DIR" rev-parse HEAD 2>/dev/null) || die "cannot read OAI revision from $OAI_SOURCE_DIR"
[ "$OAI_ACTUAL_REVISION" = "$OAI_SOURCE_REVISION" ] || die "OAI revision mismatch: required $OAI_SOURCE_REVISION, found $OAI_ACTUAL_REVISION"
bash "$SCRIPT_DIR/apply-oai-patches.sh" \
  "$OAI_SOURCE_DIR" "$OAI_SOURCE_REVISION" "$OAI_PATCH_SERIES_DIR" --check-only ||
  die "OAI checkout does not exactly match the configured revision and patch series"
OAI="$OAI_SOURCE_DIR/cmake_targets/ran_build/build"

[ -r "$DEPLOY/smo.yaml" ] || die "required SMO deployment config is not readable: $DEPLOY/smo.yaml"
SMO_BASE_TOPOLOGY_FILE=$(awk '$1 == "topology_file:" { print $2; exit }' "$DEPLOY/smo.yaml")
[[ "$SMO_BASE_TOPOLOGY_FILE" = /* ]] ||
  die "dashboard.topology_file in $DEPLOY/smo.yaml must be an absolute path"
[ "$SMO_BASE_TOPOLOGY_FILE" = "$SMO_TOPOLOGY_FILE" ] ||
  die "SMO_TOPOLOGY_FILE must match dashboard.topology_file in the selected SMO base config"

integer_rig_keys=(
  CORE_REQUIRED_NFS OAI_UE_RESOURCE_BLOCKS OAI_UE_NUMEROLOGY OAI_UE_BAND
  OAI_UE_CENTER_FREQUENCY_HZ OAI_UE_RX_ANTENNAS EXPECTED_E2_NODES
  UE_DATA_PING_COUNT UE_DATA_PING_DEADLINE_SECONDS
  UE_SUBSCRIPTION_5QI UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL
  PDU_SESSION_ATTEMPTS PDU_SESSION_POLL_SECONDS
  RIC_HTTP_REQUEST_TIMEOUT_SECONDS
  SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES
  STALE_WAIT_ATTEMPTS STALE_KILL_AFTER_ATTEMPT STALE_POLL_SECONDS
  CLUSTER_READY_ATTEMPTS CLUSTER_READY_STREAK CLUSTER_READY_POLL_SECONDS
  CORE_READY_ATTEMPTS CORE_READY_POLL_SECONDS RIC_STARTUP_DELAY_SECONDS
  SMO_STARTUP_DELAY_SECONDS CU_CP_STARTUP_DELAY_SECONDS
  SMO_HTTPS_READY_ATTEMPTS SMO_HTTPS_READY_POLL_SECONDS
  CU_UP_STARTUP_DELAY_SECONDS ODU_STARTUP_DELAY_SECONDS PNF_READY_ATTEMPTS
  PNF_READY_POLL_SECONDS REGISTRATION_ATTEMPTS REGISTRATION_POLL_SECONDS
  ESTATE_IDLE_POLL_SECONDS
)
for key in "${integer_rig_keys[@]}"; do
  [[ "${!key}" =~ ^[0-9]+$ ]] || die "$key must be a non-negative integer"
done
positive_rig_keys=(
  CORE_REQUIRED_NFS OAI_UE_RESOURCE_BLOCKS OAI_UE_BAND
  OAI_UE_CENTER_FREQUENCY_HZ OAI_UE_RX_ANTENNAS EXPECTED_E2_NODES
  UE_DATA_PING_COUNT UE_DATA_PING_DEADLINE_SECONDS
  PDU_SESSION_ATTEMPTS PDU_SESSION_POLL_SECONDS
  RIC_HTTP_REQUEST_TIMEOUT_SECONDS
  SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES
  STALE_WAIT_ATTEMPTS STALE_KILL_AFTER_ATTEMPT STALE_POLL_SECONDS
  CLUSTER_READY_ATTEMPTS CLUSTER_READY_STREAK CLUSTER_READY_POLL_SECONDS
  CORE_READY_ATTEMPTS CORE_READY_POLL_SECONDS PNF_READY_ATTEMPTS
  SMO_HTTPS_READY_ATTEMPTS SMO_HTTPS_READY_POLL_SECONDS
  PNF_READY_POLL_SECONDS REGISTRATION_ATTEMPTS REGISTRATION_POLL_SECONDS
  ESTATE_IDLE_POLL_SECONDS
)
for key in "${positive_rig_keys[@]}"; do
  [ "${!key}" -gt 0 ] || die "$key must be greater than zero"
done
[ "$STALE_KILL_AFTER_ATTEMPT" -le "$STALE_WAIT_ATTEMPTS" ] || die "STALE_KILL_AFTER_ATTEMPT exceeds STALE_WAIT_ATTEMPTS"
[ "$CLUSTER_READY_STREAK" -le "$CLUSTER_READY_ATTEMPTS" ] || die "CLUSTER_READY_STREAK exceeds CLUSTER_READY_ATTEMPTS"
for key in OAI_PNF_CPU_PERCENT OAI_UE_CPU_PERCENT; do
  [[ "${!key}" =~ ^[0-9]+$ ]] && [ "${!key}" -ge 1 ] && [ "${!key}" -le "$((100 * $(nproc)))" ] ||
    die "$key must be an integer percentage from 1 through $((100 * $(nproc))) (systemd CPUQuota; 100 = one CPU, a 100 MHz rfsim L1 needs several)"
done
[[ "$OAI_CPU_QUOTA_PERIOD" =~ ^[1-9][0-9]*(us|ms|s)$ ]] ||
  die "OAI_CPU_QUOTA_PERIOD must be an explicit positive systemd duration"
[[ "$OAI_UE_AMBIENT_CAPABILITIES" = "CAP_NET_ADMIN" ]] ||
  die "OAI_UE_AMBIENT_CAPABILITIES must explicitly be CAP_NET_ADMIN for TUN interface lifecycle"
[[ "$SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT" =~ ^[1-9][0-9]*(ms|s|m)$ ]] ||
  die "SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT must be an explicit positive duration"
for required_command in curl git ip jq kubectl openssl ping ssh-keygen stat sudo systemctl systemd-run tcpdump tshark; do
  command -v "$required_command" >/dev/null 2>&1 || die "$required_command is required"
done

case "${1-}" in
  --check-config)
    log "local OAI rig configuration is complete"
    exit 0
    ;;
  "") ;;
  *) die "usage: $0 [--check-config]" ;;
esac
# Installed bundles own their lifecycle. This standalone rig must never tear
# down a persistent DU or replace its supervised L1 with a user-scope process.
DU_UNIT="$ESTATE_SYSTEMD_UNIT_PREFIX-odu.service"
DU_FRAGMENT=$(systemctl show "$DU_UNIT" -p FragmentPath --value) ||
  die "cannot inspect DU lifecycle ownership"
case "$DU_FRAGMENT" in
  /etc/systemd/system/*|/usr/lib/systemd/system/*|/lib/systemd/system/*)
    die "$DU_UNIT is installed; use its lifecycle Start/Stop controls (see docs/du-l1-bundle.md), not the standalone rig"
    ;;
esac
mkdir -p "$RUN" || die "cannot create run directory: $RUN"
[ ! -L "$RUN" ] || die "ESTATE_RUN_DIR must not be a symbolic link"
chmod 0700 "$RUN" || die "cannot protect ESTATE_RUN_DIR"
[ "$(stat -c '%u:%a' "$RUN")" = "$(id -u):700" ] ||
  die "ESTATE_RUN_DIR must be owned by the runtime user with mode 0700"
: "${XDG_RUNTIME_DIR:?XDG_RUNTIME_DIR must select the active systemd user manager}"
[[ "$XDG_RUNTIME_DIR" = /* ]] || die "XDG_RUNTIME_DIR must be absolute"

ESTATE_UNITS=(
  "$ESTATE_SYSTEMD_UNIT_PREFIX-o2-deployment-manager.service"
  "$ESTATE_SYSTEMD_UNIT_PREFIX-ric.service"
  "$ESTATE_SYSTEMD_UNIT_PREFIX-smo.service"
  "$ESTATE_SYSTEMD_UNIT_PREFIX-ocu-cp.service"
  "$ESTATE_SYSTEMD_UNIT_PREFIX-ocu-up.service"
  "$ESTATE_SYSTEMD_UNIT_PREFIX-odu.service"
)
OAI_PNF_SCOPE="$ESTATE_SYSTEMD_UNIT_PREFIX-oai-pnf.scope"
OAI_UE_SERVICE="$ESTATE_SYSTEMD_UNIT_PREFIX-oai-ue.service"
N3_CAPTURE_SERVICE="$ESTATE_SYSTEMD_UNIT_PREFIX-n3-capture.service"
F1U_CAPTURE_SERVICE="$ESTATE_SYSTEMD_UNIT_PREFIX-f1u-capture.service"
OAI_SYSTEM_UNITS=("$OAI_UE_SERVICE" "$N3_CAPTURE_SERVICE" "$F1U_CAPTURE_SERVICE")
OAI_SCOPE_UNITS=("$OAI_PNF_SCOPE")
declare -a OAI_RUNNER_PIDS=()

stop_exact_units() {
  # Dispatch every stop before waiting. A component that fails to complete
  # graceful shutdown must not prevent the remaining exact units from
  # receiving their own stop request.
  sudo systemctl stop --no-block "${ESTATE_UNITS[@]}" "${OAI_SYSTEM_UNITS[@]}" >/dev/null 2>&1 || true
  systemctl --user stop --no-block "${OAI_SCOPE_UNITS[@]}" >/dev/null 2>&1 || true
}

reset_exact_units() {
  sudo systemctl reset-failed "${ESTATE_UNITS[@]}" "${OAI_SYSTEM_UNITS[@]}" >/dev/null 2>&1 || true
  systemctl --user reset-failed "${OAI_SCOPE_UNITS[@]}" >/dev/null 2>&1 || true
}

force_stop_exact_units() {
  sudo systemctl kill --kill-whom=all --signal=SIGKILL \
    "${ESTATE_UNITS[@]}" "${OAI_SYSTEM_UNITS[@]}" >/dev/null 2>&1 || true
  systemctl --user kill --kill-whom=all --signal=SIGKILL \
    "${OAI_SCOPE_UNITS[@]}" >/dev/null 2>&1 || true
}

wait_for_exact_units_to_stop() {
  local i
  for i in $(seq 1 "$STALE_WAIT_ATTEMPTS"); do
    if managed_units_stopped; then
      reset_exact_units
      return 0
    fi
    sleep "$STALE_POLL_SECONDS"
    [ "$i" -lt "$STALE_KILL_AFTER_ATTEMPT" ] || force_stop_exact_units
  done
  return 1
}

managed_units_stopped() {
  local unit state
  for unit in "${ESTATE_UNITS[@]}"; do
    state=$(sudo systemctl show "$unit" --property=ActiveState --value 2>/dev/null || true)
    case "$state" in inactive|failed|"") ;; *) return 1 ;; esac
  done
  for unit in "${OAI_SYSTEM_UNITS[@]}"; do
    state=$(sudo systemctl show "$unit" --property=ActiveState --value 2>/dev/null || true)
    case "$state" in inactive|failed|"") ;; *) return 1 ;; esac
  done
  for unit in "${OAI_SCOPE_UNITS[@]}"; do
    state=$(systemctl --user show "$unit" --property=ActiveState --value 2>/dev/null || true)
    case "$state" in inactive|failed|"") ;; *) return 1 ;; esac
  done
  return 0
}

unmanaged_estate_processes_running() {
  local process
  for process in ric smo ocu-cp ocu-up odu nr-softmodem nr-uesoftmodem; do
    pgrep -x "$process" >/dev/null 2>&1 && return 0
  done
  return 1
}

TLS_CANDIDATE_KEY=
TLS_CANDIDATE_CERT=
N3_CAPTURE_STARTED=0
F1U_CAPTURE_STARTED=0
SHUTDOWN_REQUESTED=0
DIAGNOSTIC_BUNDLE=

stop_packet_captures() {
  local service capture_file label started
  for label in n3 f1u; do
    case "$label" in
      n3)
        service=$N3_CAPTURE_SERVICE
        capture_file=$N3_CAPTURE_FILE
        started=$N3_CAPTURE_STARTED
        ;;
      f1u)
        service=$F1U_CAPTURE_SERVICE
        capture_file=$F1U_CAPTURE_FILE
        started=$F1U_CAPTURE_STARTED
        ;;
    esac
    [ "$started" -eq 1 ] || continue
    sudo systemctl stop "$service" >/dev/null 2>&1 || true
    if [ -f "$capture_file" ]; then
      sudo chown "$runtime_uid:$runtime_gid" "$capture_file" ||
        log "ERROR: cannot transfer $label capture ownership to the runtime user"
      chmod 0600 "$capture_file" ||
        log "ERROR: cannot protect the stopped $label capture"
    fi
  done
  N3_CAPTURE_STARTED=0
  F1U_CAPTURE_STARTED=0
}

collect_failure_diagnostics() {
  local exit_status=$1 timestamp bundle unit
  timestamp=$(date -u +%Y%m%dT%H%M%SZ)
  bundle="$DIAGNOSTICS_DIR/run-$timestamp-$$"
  mkdir -p "$bundle" || { log "ERROR: cannot create diagnostic bundle $bundle"; return; }
  chmod 0700 "$bundle" || true
  DIAGNOSTIC_BUNDLE=$bundle
  {
    printf 'schema_version=1\n'
    printf 'captured_at=%s\n' "$timestamp"
    printf 'exit_status=%s\n' "$exit_status"
    printf 'stage=%s\n' "$CURRENT_STAGE"
    printf 'reason=%s\n' "${FAILURE_REASON:-launcher exited without an explicit reason}"
    printf 'retention_policy=%s\n' "$FAILURE_RETENTION_POLICY"
  } >"$bundle/summary.txt"
  for unit in "${ESTATE_UNITS[@]}" "${OAI_SYSTEM_UNITS[@]}"; do
    sudo systemctl show "$unit" --no-pager \
      --property=Id,LoadState,ActiveState,SubState,Result,ExecMainCode,ExecMainStatus \
      >>"$bundle/systemd-units.txt" 2>&1 || true
  done
  for unit in "${OAI_SCOPE_UNITS[@]}"; do
    systemctl --user show "$unit" --no-pager \
      --property=Id,LoadState,ActiveState,SubState,Result,ExecMainCode,ExecMainStatus \
      >>"$bundle/systemd-units.txt" 2>&1 || true
  done
  kubectl get pods -n "$CORE_NAMESPACE" -o wide >"$bundle/core-pods.txt" 2>&1 || true
  kubectl logs -n "$CORE_NAMESPACE" "deploy/$AMF_DEPLOYMENT" --tail=500 >"$bundle/amf.log" 2>&1 || true
  kubectl logs -n "$CORE_NAMESPACE" "deploy/$SMF_DEPLOYMENT" --tail=500 >"$bundle/smf.log" 2>&1 || true
  kubectl logs -n "$CORE_NAMESPACE" "deploy/$UPF_DEPLOYMENT" --tail=500 >"$bundle/upf.log" 2>&1 || true
  ip -4 route show >"$bundle/ipv4-routes.txt" 2>&1 || true
  ip -4 -o addr show >"$bundle/ipv4-addresses.txt" 2>&1 || true
  ip -s link show dev "$UE_TUNNEL_INTERFACE" >"$bundle/ue-tunnel.txt" 2>&1 || true
  for source in "$SMO_LOG_FILE" "$RIC_LOG_FILE" "$CU_CP_LOG_FILE" \
    "$CU_UP_LOG_FILE" "$ODU_LOG_FILE" "$OAI_PNF_LOG_FILE" "$OAI_UE_LOG_FILE"; do
    [ -f "$source" ] && cp -- "$source" "$bundle/$(basename -- "$source")" || true
  done
  if [ -f "$N3_CAPTURE_FILE" ]; then
    cp -- "$N3_CAPTURE_FILE" "$bundle/n3.pcap" || true
    tshark -r "$N3_CAPTURE_FILE" -Y "udp.port == $N3_CAPTURE_UDP_PORT" \
      -T fields -E separator='|' -e frame.number -e frame.time_relative \
      -e ip.src -e ip.dst -e udp.length -e gtp.flags -e gtp.teid \
      >"$bundle/n3-gtpu-summary.txt" 2>&1 || true
  fi
  if [ -f "$F1U_CAPTURE_FILE" ]; then
    cp -- "$F1U_CAPTURE_FILE" "$bundle/f1u.pcap" || true
    tshark -r "$F1U_CAPTURE_FILE" -Y "udp.port == $F1U_CAPTURE_UDP_PORT" \
      -T fields -E separator='|' -e frame.number -e frame.time_relative \
      -e ip.src -e ip.dst -e udp.length -e gtp.flags -e gtp.teid \
      >"$bundle/f1u-gtpu-summary.txt" 2>&1 || true
  fi
  jq -n --arg captured_at "$timestamp" --arg stage "$CURRENT_STAGE" \
    --arg reason "${FAILURE_REASON:-launcher exited without an explicit reason}" \
    --arg bundle "$bundle" --arg retention "$FAILURE_RETENTION_POLICY" \
    --argjson exit_status "$exit_status" \
    '{schema_version:1,captured_at:$captured_at,result:"fail",exit_status:$exit_status,
      stage:$stage,reason:$reason,diagnostic_bundle:$bundle,retention_policy:$retention}' \
    >"$UE_TEST_EVIDENCE_FILE" 2>/dev/null || true
  chmod 0600 "$UE_TEST_EVIDENCE_FILE" 2>/dev/null || true
  log "failure diagnostics: $bundle"
}

stop_all() {
  local pid
  log "stopping managed estate units..."
  stop_exact_units
  for pid in "${OAI_RUNNER_PIDS[@]}"; do
    kill "$pid" >/dev/null 2>&1 || true
  done
  wait_for_exact_units_to_stop ||
    log "ERROR: exact managed units did not stop within the configured cleanup window"
  [ -z "$TLS_CANDIDATE_KEY" ] || rm -f -- "$TLS_CANDIDATE_KEY"
  [ -z "$TLS_CANDIDATE_CERT" ] || rm -f -- "$TLS_CANDIDATE_CERT"
}

handle_exit() {
  local status=$?
  trap - EXIT HUP INT TERM
  stop_packet_captures
  if [ "$status" -ne 0 ]; then
    collect_failure_diagnostics "$status"
  fi
  if [ "$status" -eq 0 ] || [ "$SHUTDOWN_REQUESTED" -eq 1 ] ||
    [ "$FAILURE_RETENTION_POLICY" = stop-all ]; then
    stop_all
  else
    log "retaining managed estate for diagnosis; the next run will clear these exact units"
    log "SMO logs: https://$SMO_DASHBOARD_PUBLIC_HOST:$DASHBOARD_BIND_PORT/logs"
  fi
  [ -z "$TLS_CANDIDATE_KEY" ] || rm -f -- "$TLS_CANDIDATE_KEY"
  [ -z "$TLS_CANDIDATE_CERT" ] || rm -f -- "$TLS_CANDIDATE_CERT"
  exit "$status"
}
request_shutdown() { SHUTDOWN_REQUESTED=1; exit "$1"; }
trap handle_exit EXIT
trap 'request_shutdown 129' HUP
trap 'request_shutdown 130' INT
trap 'request_shutdown 143' TERM

# 0. stale-estate hygiene ----------------------------------------------
# Stop only the exact configured transient units before any listener opens.
# Unmanaged duplicate processes are never guessed at or killed by pattern.
log "clearing exact configured systemd units..."
stop_exact_units
wait_for_exact_units_to_stop || die "configured transient units did not stop"
unmanaged_estate_processes_running &&
  die "unmanaged estate/OAI processes are running; stop them explicitly before bring-up"
log "  managed units clear; no unmanaged duplicates found"
# 1. cluster + core ----------------------------------------------------
log "ensuring k3s cluster + core..."
CURRENT_STAGE=core-readiness
if ! kubectl get --raw /readyz >/dev/null 2>&1; then
  [ "$CORE_HOST_ROUTE_MODE" = k3d-local ] &&
    sudo docker start "$K3D_SERVER_CONTAINER" >/dev/null 2>&1 || true
  ok=0
  for i in $(seq 1 "$CLUSTER_READY_ATTEMPTS"); do
    kubectl get --raw /readyz >/dev/null 2>&1 && ok=$((ok+1)) || ok=0
    [ "$ok" -ge "$CLUSTER_READY_STREAK" ] && break
    sleep "$CLUSTER_READY_POLL_SECONDS"
  done
  [ "$ok" -ge "$CLUSTER_READY_STREAK" ] || die "cluster did not become ready"
fi
kubectl uncordon "$K3D_NODE_NAME" >/dev/null 2>&1 || die "cannot uncordon $K3D_NODE_NAME"

core_ready=0
for i in $(seq 1 "$CORE_READY_ATTEMPTS"); do
  r=$(kubectl get pods -n "$CORE_NAMESPACE" --no-headers 2>/dev/null | grep -E "$CORE_READY_NF_REGEX" | grep -c ' 1/1 ')
  if [ "${r:-0}" -ge "$CORE_REQUIRED_NFS" ]; then
    core_ready=1
    log "core healthy ($r/$CORE_REQUIRED_NFS NFs Running)"
    break
  fi
  sleep "$CORE_READY_POLL_SECONDS"
done
[ "$core_ready" -eq 1 ] || die "core did not reach $CORE_REQUIRED_NFS ready NFs"

# Fail before radio startup if the live core does not match the selected local
# deployment contract. N3 socket mode and the default QFI are mandatory inputs
# to TS 29.281/TS 38.415 PDU Session Container handling; neither is inferred.
LIVE_UPF_MODE=$(kubectl get configmap -n "$CORE_NAMESPACE" "$CORE_UPF_CONFIGMAP" \
  -o jsonpath='{.data.UPF_MODE}') || die "cannot read live UPF mode"
[ "$LIVE_UPF_MODE" = "$CORE_EXPECTED_UPF_MODE" ] ||
  die "live UPF_MODE=$LIVE_UPF_MODE differs from configured $CORE_EXPECTED_UPF_MODE"
LIVE_DEFAULT_QFI=$(kubectl get configmap -n "$CORE_NAMESPACE" "$CORE_SMF_CONFIGMAP" \
  -o jsonpath='{.data.SMF_DEFAULT_QFI}') || die "cannot read live SMF default QFI"
[ "$LIVE_DEFAULT_QFI" = "$CORE_EXPECTED_DEFAULT_QFI" ] ||
  die "live SMF_DEFAULT_QFI=$LIVE_DEFAULT_QFI differs from configured $CORE_EXPECTED_DEFAULT_QFI"
log "  core user-plane contract: UPF_MODE=$LIVE_UPF_MODE SMF_DEFAULT_QFI=$LIVE_DEFAULT_QFI"

AMF=$(kubectl get svc -n "$CORE_NAMESPACE" "$AMF_SERVICE" -o jsonpath='{.status.loadBalancer.ingress[0].ip}' 2>/dev/null)
AMF_PORT=$(kubectl get svc -n "$CORE_NAMESPACE" "$AMF_SERVICE" -o "jsonpath={.spec.ports[?(@.name==\"$AMF_PORT_NAME\")].port}" 2>/dev/null)
[ -n "$AMF" ] && is_ipv4 "$AMF" ||
  die "AMF service has no IPv4 at the configured load-balancer-ip source"
[ -n "$AMF_PORT" ] || die "AMF service has no port named $AMF_PORT_NAME"
[[ "$AMF_PORT" =~ ^[0-9]+$ ]] && [ "$AMF_PORT" -ge 1 ] && [ "$AMF_PORT" -le 65535 ] ||
  die "AMF service returned an invalid port for $AMF_PORT_NAME"
AMF_ENDPOINT="$AMF:$AMF_PORT"
log "AMF NGAP = $AMF_ENDPOINT (read only from configured source $AMF_ADDRESS_SOURCE)"

# 2. UE subscriber (lab-only credentials from OAI_RIG_CONFIG) ----------
log "provisioning the configured test subscriber..."
ue_runtime_render_config "$OAI_UE_RUNTIME_CONFIG" "$IMSI" ||
  die "cannot render the protected one-UE runtime configuration"
UE_TEST_IMSI=$IMSI
if [ "$((UE_PDU_SESSION_SD))" -eq $((0xFFFFFF)) ]; then
  SM_SUBSCRIPTION_SNSSAI=$(jq -cn --argjson sst "$UE_PDU_SESSION_SST" '{sst: $sst}')
else
  printf -v UE_SUBSCRIPTION_SD_HEX '%06x' "$((UE_PDU_SESSION_SD))"
  SM_SUBSCRIPTION_SNSSAI=$(jq -cn \
    --argjson sst "$UE_PDU_SESSION_SST" --arg sd "$UE_SUBSCRIPTION_SD_HEX" \
    '{sst: $sst, sd: $sd}')
fi
SM_SUBSCRIPTION_JSON=$(jq -cn \
  --argjson snssai "$SM_SUBSCRIPTION_SNSSAI" \
  --arg dnn "$UE_PDU_SESSION_DNN" \
  --arg uplink "$UE_SUBSCRIPTION_SESSION_AMBR_UPLINK" \
  --arg downlink "$UE_SUBSCRIPTION_SESSION_AMBR_DOWNLINK" \
  --argjson five_qi "$UE_SUBSCRIPTION_5QI" \
  --argjson arp "$UE_SUBSCRIPTION_ARP_PRIORITY_LEVEL" \
  '[{singleNssai: $snssai, dnnConfigurations: {($dnn): {
    sessionAmbr: {uplink: $uplink, downlink: $downlink},
    "5gQosProfile": {"5qi": $five_qi, priorityLevel: $arp}
  }}}]') || die "cannot render configured Session Management subscription data"
AM_SUBSCRIPTION_JSON=$(jq -cn \
  --argjson snssai "$SM_SUBSCRIPTION_SNSSAI" \
  --arg uplink "$UE_SUBSCRIPTION_UE_AMBR_UPLINK" \
  --arg downlink "$UE_SUBSCRIPTION_UE_AMBR_DOWNLINK" \
  '{subscribedUeAmbr: {uplink: $uplink, downlink: $downlink},
    nssai: {defaultSingleNssais: [$snssai], singleNssais: [$snssai]}}') ||
  die "cannot render configured Access and Mobility subscription data"
# SMF Selection Subscription Data (TS 29.503 clause 6.1.6.2.6): the AMF
# resolves the PDU session's DNN against subscribedSnssaiInfos for the
# exact S-NSSAI (TS 23.502 clause 4.3.2.2.1) and refuses establishment
# when the record is absent. Same S-NSSAI and DNN as the SM data above;
# the map key is "<sst>" or "<sst>-<sd>" as the UDM/AMF parse it.
SMF_SEL_SUBSCRIPTION_JSON=$(jq -cn \
  --argjson snssai "$SM_SUBSCRIPTION_SNSSAI" \
  --arg dnn "$UE_PDU_SESSION_DNN" \
  '{subscribedSnssaiInfos: {
     (if $snssai.sd then "\($snssai.sst)-\($snssai.sd)" else "\($snssai.sst)" end):
       {dnnInfos: [{dnn: $dnn, defaultDnnIndicator: true}]}}}') ||
  die "cannot render configured SMF Selection subscription data"
if ! kubectl exec -i -n "$CORE_NAMESPACE" "$POSTGRES_POD" -- \
  psql -U "$POSTGRES_USER" -d "$POSTGRES_DATABASE" -q >/dev/null 2>&1 <<SQL
INSERT INTO auth_subscription
  (supi,authentication_method,enc_permanent_key,enc_opc_key,authentication_management_field,sqn)
VALUES
  ('imsi-$IMSI','$SUBSCRIBER_AUTH_METHOD','$SUBSCRIBER_K','$SUBSCRIBER_OPC','$SUBSCRIBER_AMF','$SUBSCRIBER_SQN')
ON CONFLICT (supi) DO UPDATE SET
  authentication_method=EXCLUDED.authentication_method,
  enc_permanent_key=EXCLUDED.enc_permanent_key,
  enc_opc_key=EXCLUDED.enc_opc_key,
  authentication_management_field=EXCLUDED.authentication_management_field;
INSERT INTO sm_subscription (supi,data)
VALUES ('imsi-$IMSI','$SM_SUBSCRIPTION_JSON'::jsonb)
ON CONFLICT (supi) DO UPDATE SET data=EXCLUDED.data;
INSERT INTO am_subscription (supi,data)
VALUES ('imsi-$IMSI','$AM_SUBSCRIPTION_JSON'::jsonb)
ON CONFLICT (supi) DO UPDATE SET data=EXCLUDED.data;
SQL
then
  die "subscriber provisioning failed"
fi
# The UDR keeps SMF Selection Subscription Data in its own storage encoding
# (unlike the raw am/sm documents above), so this resource is provisioned
# through its Nudr_DR API (TS 29.505 clause 5.2.2.2 PUT, then read back)
# over a transient port-forward to the configured UDR SBI service.
UDR_SBI_PORT=$(kubectl get svc -n "$CORE_NAMESPACE" "$UDR_SERVICE" \
  -o "jsonpath={.spec.ports[?(@.name==\"$UDR_PORT_NAME\")].port}" 2>/dev/null)
[[ "$UDR_SBI_PORT" =~ ^[0-9]+$ ]] || die "UDR service has no port named $UDR_PORT_NAME"
UE_PLMN=${IMSI:0:$((3 + UE_MNC_SIZE))}   # TS 23.003 clause 2.2: IMSI = MCC MNC MSIN
UDR_PF_LOG=$(mktemp)
kubectl port-forward -n "$CORE_NAMESPACE" "svc/$UDR_SERVICE" ":$UDR_SBI_PORT" \
  >"$UDR_PF_LOG" 2>&1 &
UDR_PF_PID=$!
UDR_LOCAL_PORT=""
for _ in $(seq 1 50); do
  UDR_LOCAL_PORT=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) -> .*/\1/p' "$UDR_PF_LOG" | head -1)
  [ -n "$UDR_LOCAL_PORT" ] && break
  sleep 0.2
done
[ -n "$UDR_LOCAL_PORT" ] || { kill "$UDR_PF_PID" 2>/dev/null; die "cannot port-forward to the UDR SBI service"; }
SMF_SEL_URL="http://127.0.0.1:$UDR_LOCAL_PORT/subscription-data/imsi-$IMSI/$UE_PLMN/provisioned-data/smf-selection-subscription-data"
SMF_SEL_PUT_STATUS=$(curl --noproxy '*' --silent --output /dev/null --write-out '%{http_code}' \
  --max-time 10 -X PUT -H 'Content-Type: application/json' \
  --data-binary "$SMF_SEL_SUBSCRIPTION_JSON" "$SMF_SEL_URL")
SMF_SEL_READBACK=$(curl --noproxy '*' --silent --max-time 10 "$SMF_SEL_URL")
kill "$UDR_PF_PID" 2>/dev/null; wait "$UDR_PF_PID" 2>/dev/null; rm -f "$UDR_PF_LOG"
case "$SMF_SEL_PUT_STATUS" in
  200|201|204) ;;
  *) die "SMF Selection subscription PUT returned HTTP $SMF_SEL_PUT_STATUS" ;;
esac
jq -e --argjson want "$SMF_SEL_SUBSCRIPTION_JSON" \
  '.subscribedSnssaiInfos == $want.subscribedSnssaiInfos' <<<"$SMF_SEL_READBACK" >/dev/null ||
  die "SMF Selection subscription read-back differs from what was provisioned: $SMF_SEL_READBACK"
unset AM_SUBSCRIPTION_JSON SM_SUBSCRIPTION_JSON SMF_SEL_SUBSCRIPTION_JSON SM_SUBSCRIPTION_SNSSAI UE_SUBSCRIPTION_SD_HEX
unset SMF_SEL_URL SMF_SEL_PUT_STATUS SMF_SEL_READBACK UDR_LOCAL_PORT UDR_PF_PID UDR_PF_LOG UDR_SBI_PORT
unset IMSI SUBSCRIBER_AUTH_METHOD SUBSCRIBER_K SUBSCRIBER_OPC SUBSCRIBER_AMF SUBSCRIBER_SQN
export -n IMSI SUBSCRIBER_AUTH_METHOD SUBSCRIBER_K SUBSCRIBER_OPC SUBSCRIBER_AMF SUBSCRIBER_SQN 2>/dev/null || true
log "  subscriber ready"
# 3. local network prerequisites ---------------------------------------
log "applying local network prerequisites..."
CURRENT_STAGE=network-prerequisites
[ -r "$DEPLOY/setup.sh" ] || die "required setup script is not readable: $DEPLOY/setup.sh"
[ -x "$BIN/smo" ] || die "required executable is missing: $BIN/smo"
sudo bash "$DEPLOY/setup.sh" >/dev/null 2>&1 || die "local network setup failed"

# The CU-UP runs on the host while the UPF N3 endpoint runs on the k3d pod
# network. A loopback N3 bind cannot reach that network (and gives the UPF an
# unusable downlink FAR). Resolve the already-selected k3d node's one Docker
# network, then install the explicitly configured pod route. All mutable
# values come from the protected rig file or live node/container state.
LIVE_CORE_POD_CIDR=$(kubectl get node "$K3D_NODE_NAME" -o jsonpath='{.spec.podCIDR}') ||
  die "cannot resolve live pod CIDR for $K3D_NODE_NAME"
[ "$LIVE_CORE_POD_CIDR" = "$CORE_POD_CIDR" ] ||
  die "configured CORE_POD_CIDR=$CORE_POD_CIDR differs from live node podCIDR=$LIVE_CORE_POD_CIDR"
if [ "$CORE_HOST_ROUTE_MODE" = k3d-local ]; then
  K3D_NETWORK_ROW=$(sudo docker inspect "$K3D_SERVER_CONTAINER" |
    jq -er '.[0].NetworkSettings.Networks | to_entries |
      map(select(.value.IPAddress != "")) |
      if length == 1 then .[0] | [.key, .value.IPAddress] | @tsv
      else error("k3d server must have exactly one addressed Docker network") end') ||
    die "cannot resolve the configured k3d server Docker network"
  IFS=$'\t' read -r K3D_DOCKER_NETWORK K3D_SERVER_IPV4 <<< "$K3D_NETWORK_ROW"
  K3D_BRIDGE_ROUTE=$(ip -4 route get "$K3D_SERVER_IPV4" |
    awk 'NR == 1 { for (i=1; i<=NF; i++) { if ($i=="dev") dev=$(i+1); if ($i=="src") src=$(i+1) }
                     if (dev != "" && src != "") print dev "\t" src }') ||
    die "cannot resolve the host side of Docker network $K3D_DOCKER_NETWORK"
  IFS=$'\t' read -r K3D_BRIDGE_DEVICE K3D_HOST_BRIDGE_IPV4 <<< "$K3D_BRIDGE_ROUTE"
  [ "$K3D_HOST_BRIDGE_IPV4" = "$CU_UP_N3_BIND_HOST" ] ||
    die "configured CU-UP N3 host $CU_UP_N3_BIND_HOST differs from $K3D_DOCKER_NETWORK host bridge address $K3D_HOST_BRIDGE_IPV4"
  N3_ROUTE_GATEWAY=$K3D_SERVER_IPV4
  N3_ROUTE_DEVICE=$K3D_BRIDGE_DEVICE
else
  # gateway mode: the core host forwards into its k3d/pod networks; this
  # host's CU-UP N3 address must be the one on the device toward it, or the
  # UPF's downlink FAR would point at an address the pods cannot reach.
  ip -4 -o addr show dev "$CORE_HOST_ROUTE_DEVICE" 2>/dev/null |
    grep -Fq " inet $CU_UP_N3_BIND_HOST/" ||
    die "configured CU-UP N3 host $CU_UP_N3_BIND_HOST is not an address of CORE_HOST_ROUTE_DEVICE=$CORE_HOST_ROUTE_DEVICE"
  N3_ROUTE_GATEWAY=$CORE_HOST_ROUTE_GATEWAY
  N3_ROUTE_DEVICE=$CORE_HOST_ROUTE_DEVICE
fi
sudo ip route replace "$CORE_POD_CIDR" via "$N3_ROUTE_GATEWAY" \
  dev "$N3_ROUTE_DEVICE" src "$CU_UP_N3_BIND_HOST" ||
  die "cannot install the configured host-to-UPF N3 route"
ip -4 route show "$CORE_POD_CIDR" |
  grep -Fq "$CORE_POD_CIDR via $N3_ROUTE_GATEWAY dev $N3_ROUTE_DEVICE" ||
  die "host-to-UPF N3 route postcondition failed"
log "  N3 route ready ($CORE_HOST_ROUTE_MODE): $CORE_POD_CIDR via $N3_ROUTE_GATEWAY dev $N3_ROUTE_DEVICE src $CU_UP_N3_BIND_HOST"
[ "$N3_ROUTE_DEVICE" = "$N3_CAPTURE_INTERFACE" ] ||
  die "configured N3_CAPTURE_INTERFACE=$N3_CAPTURE_INTERFACE differs from live N3 route device $N3_ROUTE_DEVICE"
mkdir -p "$DIAGNOSTICS_DIR" || die "cannot create diagnostics directory: $DIAGNOSTICS_DIR"
[ ! -L "$DIAGNOSTICS_DIR" ] || die "DIAGNOSTICS_DIR must not be a symbolic link"
chmod 0700 "$DIAGNOSTICS_DIR" || die "cannot protect DIAGNOSTICS_DIR"
sudo systemctl stop "$N3_CAPTURE_SERVICE" >/dev/null 2>&1 || true
rm -f -- "$N3_CAPTURE_FILE"
sudo systemd-run --unit="$N3_CAPTURE_SERVICE" --collect --quiet --service-type=exec \
  --property=UMask=0077 --property=NoNewPrivileges=yes \
  --property=ProtectSystem=strict --property="ReadWritePaths=$DIAGNOSTICS_DIR" \
  -- tcpdump -i "$N3_CAPTURE_INTERFACE" -U -s 0 -n \
  -w "$N3_CAPTURE_FILE" "udp port $N3_CAPTURE_UDP_PORT" ||
  die "cannot start configured N3 capture"
N3_CAPTURE_STARTED=1
log "  N3 capture: $N3_CAPTURE_FILE on $N3_CAPTURE_INTERFACE UDP/$N3_CAPTURE_UDP_PORT"
ip link show dev "$F1U_CAPTURE_INTERFACE" >/dev/null 2>&1 ||
  die "configured F1U capture interface is unavailable: $F1U_CAPTURE_INTERFACE"
sudo systemctl stop "$F1U_CAPTURE_SERVICE" >/dev/null 2>&1 || true
rm -f -- "$F1U_CAPTURE_FILE"
sudo systemd-run --unit="$F1U_CAPTURE_SERVICE" --collect --quiet --service-type=exec \
  --property=UMask=0077 --property=NoNewPrivileges=yes \
  --property=ProtectSystem=strict --property="ReadWritePaths=$DIAGNOSTICS_DIR" \
  -- tcpdump -i "$F1U_CAPTURE_INTERFACE" -U -s 0 -n \
  -w "$F1U_CAPTURE_FILE" "udp port $F1U_CAPTURE_UDP_PORT" ||
  die "cannot start configured F1-U capture"
F1U_CAPTURE_STARTED=1
log "  F1-U capture: $F1U_CAPTURE_FILE on $F1U_CAPTURE_INTERFACE UDP/$F1U_CAPTURE_UDP_PORT"
umask 077

runtime_uid=$(id -u)
runtime_gid=$(id -g)
for state_dir in "$SMO_STATE_DIR" "$RIC_STATE_DIR" "$CU_CP_STATE_DIR" \
  "$CU_UP_STATE_DIR" "$ODU_STATE_DIR"; do
  [ ! -L "$state_dir" ] || die "component state directory must not be a symbolic link: $state_dir"
  sudo install -d -m 0700 -o "$runtime_uid" -g "$runtime_gid" "$state_dir" ||
    die "cannot provision component state directory: $state_dir"
  [ "$(stat -c '%u:%g:%a' "$state_dir")" = "$runtime_uid:$runtime_gid:700" ] ||
    die "component state directory owner/mode postcondition failed: $state_dir"
done
for log_dir in "$SMO_LOG_DIR" "$RIC_LOG_DIR" "$CU_CP_LOG_DIR" \
  "$CU_UP_LOG_DIR" "$ODU_LOG_DIR"; do
  [ ! -L "$log_dir" ] || die "component log directory must not be a symbolic link: $log_dir"
  sudo install -d -m 0700 -o "$runtime_uid" -g "$runtime_gid" "$log_dir" ||
    die "cannot provision component log directory: $log_dir"
  [ "$(stat -c '%u:%g:%a' "$log_dir")" = "$runtime_uid:$runtime_gid:700" ] ||
    die "component log directory owner/mode postcondition failed: $log_dir"
done

install_secret_value() {
  local value=$1 destination=$2 directory temporary
  directory=$(dirname -- "$destination")
  [ -d "$directory" ] && [ ! -L "$directory" ] ||
    die "secret parent must be an existing non-symlink directory: $directory"
  [ "$(stat -c '%u:%a' "$directory")" = "$runtime_uid:700" ] ||
    die "secret parent must be runtime-user-owned mode 0700: $directory"
  if [ -e "$destination" ] || [ -L "$destination" ]; then
    [ -f "$destination" ] && [ ! -L "$destination" ] ||
      die "secret destination must be a regular non-symlink file: $destination"
  fi
  temporary=$(mktemp "$directory/.secret.XXXXXX") ||
    die "cannot allocate secret candidate in $directory"
  printf '%s\n' "$value" > "$temporary" || {
    rm -f -- "$temporary"
    die "cannot write secret candidate for $destination"
  }
  chmod 0600 "$temporary" || {
    rm -f -- "$temporary"
    die "cannot protect secret candidate for $destination"
  }
  mv -f -- "$temporary" "$destination" ||
    die "cannot atomically install secret file: $destination"
  [ -f "$destination" ] && [ ! -L "$destination" ] &&
    [ "$(stat -c '%u:%a' "$destination")" = "$runtime_uid:600" ] ||
    die "secret file owner/mode postcondition failed: $destination"
}

validate_dashboard_certificate() {
  local cert=$1 key=$2 cert_public key_public cert_subject cert_issuer san_text
  [ -f "$cert" ] && [ -r "$cert" ] && [ ! -L "$cert" ] || return 1
  [ -f "$key" ] && [ -r "$key" ] && [ ! -L "$key" ] || return 1
  openssl x509 -in "$cert" -noout -checkend 0 >/dev/null 2>&1 || return 1
  openssl pkey -in "$key" -check -noout >/dev/null 2>&1 || return 1
  cert_public=$(openssl x509 -in "$cert" -pubkey -noout 2>/dev/null) || return 1
  key_public=$(openssl pkey -in "$key" -pubout 2>/dev/null) || return 1
  [ "$cert_public" = "$key_public" ] || return 1
  cert_subject=$(openssl x509 -in "$cert" -noout -subject -nameopt RFC2253 2>/dev/null) || return 1
  cert_issuer=$(openssl x509 -in "$cert" -noout -issuer -nameopt RFC2253 2>/dev/null) || return 1
  [ "${cert_subject#subject=}" = "${cert_issuer#issuer=}" ] || return 1
  openssl verify -CAfile "$cert" "$cert" >/dev/null 2>&1 || return 1
  san_text=$(openssl x509 -in "$cert" -noout -ext subjectAltName 2>/dev/null) || return 1
  case "$DASHBOARD_TLS_HOST_KIND" in
    ip)
      openssl x509 -in "$cert" -noout -checkip "$SMO_DASHBOARD_PUBLIC_HOST" >/dev/null 2>&1 || return 1
      grep -Fq "IP Address:$SMO_DASHBOARD_PUBLIC_HOST" <<< "$san_text" || return 1
      ;;
    dns)
      openssl x509 -in "$cert" -noout -checkhost "$SMO_DASHBOARD_PUBLIC_HOST" >/dev/null 2>&1 || return 1
      grep -Fq "DNS:$SMO_DASHBOARD_PUBLIC_HOST" <<< "$san_text" || return 1
      ;;
    *) return 1 ;;
  esac
}

generate_dashboard_certificate() {
  TLS_CANDIDATE_KEY=$(mktemp "$RUN/dashboard-tls-key.XXXXXX") ||
    die "cannot allocate dashboard TLS key candidate"
  TLS_CANDIDATE_CERT=$(mktemp "$RUN/dashboard-tls-cert.XXXXXX") ||
    die "cannot allocate dashboard TLS certificate candidate"
  openssl req -x509 -newkey rsa:3072 -sha256 -nodes \
    -days "$SMO_DASHBOARD_TLS_VALID_DAYS" \
    -keyout "$TLS_CANDIDATE_KEY" -out "$TLS_CANDIDATE_CERT" \
    -subj "/CN=$SMO_DASHBOARD_PUBLIC_HOST" \
    -addext "subjectAltName=$DASHBOARD_TLS_SAN" \
    -addext "basicConstraints=critical,CA:FALSE" \
    -addext "keyUsage=critical,digitalSignature,keyEncipherment" \
    -addext "extendedKeyUsage=serverAuth" >/dev/null 2>&1 ||
    die "cannot generate dashboard TLS certificate"
  validate_dashboard_certificate "$TLS_CANDIDATE_CERT" "$TLS_CANDIDATE_KEY" ||
    die "generated dashboard TLS certificate failed validation"
  install -m 0600 "$TLS_CANDIDATE_KEY" "$SMO_DASHBOARD_TLS_KEY_FILE" ||
    die "cannot install dashboard TLS key"
  install -m 0644 "$TLS_CANDIDATE_CERT" "$SMO_DASHBOARD_TLS_CERT_FILE" ||
    die "cannot install dashboard TLS certificate"
  rm -f -- "$TLS_CANDIDATE_KEY" "$TLS_CANDIDATE_CERT"
  TLS_CANDIDATE_KEY=
  TLS_CANDIDATE_CERT=
}

log "provisioning explicit AWS dashboard TLS certificate..."
for tls_path in "$SMO_DASHBOARD_TLS_CERT_FILE" "$SMO_DASHBOARD_TLS_KEY_FILE"; do
  tls_parent=$(dirname -- "$tls_path")
  [ -d "$tls_parent" ] && [ ! -L "$tls_parent" ] ||
    die "dashboard TLS parent must be an existing non-symlink directory: $tls_parent"
  [ ! -L "$tls_path" ] || die "dashboard TLS files must not be symbolic links: $tls_path"
done
case "$SMO_DASHBOARD_TLS_CERTIFICATE_POLICY" in
  replace)
    generate_dashboard_certificate
    ;;
  initialize-missing)
    if [ -e "$SMO_DASHBOARD_TLS_CERT_FILE" ] || [ -e "$SMO_DASHBOARD_TLS_KEY_FILE" ]; then
      [ -e "$SMO_DASHBOARD_TLS_CERT_FILE" ] && [ -e "$SMO_DASHBOARD_TLS_KEY_FILE" ] ||
        die "dashboard TLS state is incomplete; select replace to recover deliberately"
      validate_dashboard_certificate "$SMO_DASHBOARD_TLS_CERT_FILE" "$SMO_DASHBOARD_TLS_KEY_FILE" ||
        die "existing dashboard certificate is invalid, expired, or does not match SMO_DASHBOARD_PUBLIC_HOST; select replace to renew deliberately"
    else
      generate_dashboard_certificate
    fi
    ;;
esac
chmod 0600 "$SMO_DASHBOARD_TLS_KEY_FILE" || die "cannot protect dashboard TLS key"
chmod 0644 "$SMO_DASHBOARD_TLS_CERT_FILE" || die "cannot set dashboard TLS certificate mode"
[ "$(stat -c '%a' "$SMO_DASHBOARD_TLS_KEY_FILE")" = "600" ] || die "dashboard TLS key mode is not 0600"
[ "$(stat -c '%a' "$SMO_DASHBOARD_TLS_CERT_FILE")" = "644" ] || die "dashboard TLS certificate mode is not 0644"
validate_dashboard_certificate "$SMO_DASHBOARD_TLS_CERT_FILE" "$SMO_DASHBOARD_TLS_KEY_FILE" ||
  die "installed dashboard TLS certificate failed validation"
log "  dashboard TLS certificate ready for $SMO_DASHBOARD_PUBLIC_HOST"

log "provisioning dedicated A1 status callback bearer..."
A1_CALLBACK_TOKEN=$(openssl rand -hex 32) || die "cannot generate A1 callback bearer"
for callback_bearer_file in "$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" "$RIC_A1_CALLBACK_BEARER_TOKEN_FILE"; do
  install_secret_value "$A1_CALLBACK_TOKEN" "$callback_bearer_file"
done
unset A1_CALLBACK_TOKEN
log "  A1 callback bearer ready"

log "provisioning explicit AWS dashboard Basic authentication..."
DASHBOARD_PASSWORD_HASH=$(printf '%s' "$SMO_DASHBOARD_AUTH_PASSWORD" | "$BIN/smo" hash-password) ||
  die "cannot hash dashboard password"
DASHBOARD_AUTHORIZATION_VALUE="Basic $(printf '%s:%s' "$SMO_DASHBOARD_AUTH_USERNAME" "$SMO_DASHBOARD_AUTH_PASSWORD" | openssl base64 -A)"
install_secret_value "$SMO_DASHBOARD_AUTH_USERNAME:$DASHBOARD_PASSWORD_HASH" \
  "$SMO_DASHBOARD_AUTH_USERS_FILE"
unset SMO_DASHBOARD_AUTH_USERNAME SMO_DASHBOARD_AUTH_PASSWORD DASHBOARD_PASSWORD_HASH
export -n SMO_DASHBOARD_AUTH_USERNAME SMO_DASHBOARD_AUTH_PASSWORD 2>/dev/null || true
log "  dashboard credential store ready"

install_secret_value "$RIC_HTTP_BEARER_TOKEN" "$RIC_HTTP_BEARER_TOKEN_FILE"
unset RIC_HTTP_BEARER_TOKEN
export -n RIC_HTTP_BEARER_TOKEN 2>/dev/null || true

install_config() {
  local source=$1 destination=$2 policy=$3 directory temporary
  [ -f "$source" ] && [ -r "$source" ] && [ ! -L "$source" ] ||
    die "configuration source must be a readable regular non-symlink file: $source"
  directory=$(dirname -- "$destination")
  [ -d "$directory" ] && [ ! -L "$directory" ] ||
    die "configuration destination parent must be an existing non-symlink directory: $directory"
  if [ -e "$destination" ] || [ -L "$destination" ]; then
    [ -f "$destination" ] && [ ! -L "$destination" ] ||
      die "configuration destination must be a regular non-symlink file: $destination"
  fi
  case "$policy" in
    replace)
      ;;
    initialize-missing)
      [ -e "$destination" ] && return 0
      ;;
    *) die "unsupported configuration installation policy: $policy" ;;
  esac
  temporary=$(mktemp "$directory/.config.XXXXXX") ||
    die "cannot allocate configuration candidate for $destination"
  install -m 0600 "$source" "$temporary" || {
    rm -f -- "$temporary"
    die "cannot populate configuration candidate for $destination"
  }
  mv -f -- "$temporary" "$destination" ||
    die "cannot atomically install configuration: $destination"
  [ -f "$destination" ] && [ ! -L "$destination" ] &&
    [ "$(stat -c '%u:%a' "$destination")" = "$runtime_uid:600" ] ||
    die "configuration owner/mode postcondition failed: $destination"
}

log "provisioning explicit O1 identities, credentials, and configuration..."
netconf_roles=(ric ocu-cp ocu-up odu)
netconf_host_keys=(
  "$RIC_NETCONF_HOST_KEY_FILE" "$CU_CP_NETCONF_HOST_KEY_FILE"
  "$CU_UP_NETCONF_HOST_KEY_FILE" "$ODU_NETCONF_HOST_KEY_FILE"
)
netconf_users_files=(
  "$RIC_NETCONF_USERS_FILE" "$CU_CP_NETCONF_USERS_FILE"
  "$CU_UP_NETCONF_USERS_FILE" "$ODU_NETCONF_USERS_FILE"
)
for index in "${!netconf_roles[@]}"; do
  role=${netconf_roles[$index]}
  key=${netconf_host_keys[$index]}
  if [ -e "$key" ] || [ -L "$key" ] || [ -e "$key.pub" ] || [ -L "$key.pub" ]; then
    [ -f "$key" ] && [ ! -L "$key" ] && [ -f "$key.pub" ] && [ ! -L "$key.pub" ] ||
      die "NETCONF host key state is incomplete or non-regular for $role"
  else
    key_candidate=$(mktemp "$(dirname -- "$key")/.netconf-key.XXXXXX") ||
      die "cannot allocate NETCONF host-key candidate for $role"
    rm -f -- "$key_candidate"
    ssh-keygen -q -t ed25519 -N '' -C "$role NETCONF host" -f "$key_candidate" ||
      die "cannot generate NETCONF host key for $role"
    chmod 0600 "$key_candidate"
    chmod 0644 "$key_candidate.pub"
    mv -f -- "$key_candidate" "$key" ||
      die "cannot install NETCONF private host key for $role"
    mv -f -- "$key_candidate.pub" "$key.pub" ||
      die "cannot install NETCONF public host key for $role"
  fi
  [ -r "$key" ] && [ -r "$key.pub" ] || die "NETCONF host key is incomplete for $role"
  chmod 0600 "$key"
  chmod 0644 "$key.pub"
done

NETCONF_PASSWORD_HASH=$(printf '%s' "$NETCONF_PASSWORD" | "$BIN/smo" hash-password) ||
  die "cannot hash NETCONF password"
for users in "${netconf_users_files[@]}"; do
  install_secret_value "$NETCONF_USERNAME:$NETCONF_PASSWORD_HASH" "$users"
done

# Independent deployment secrets authorize bounded single-writer maintenance
# leases. They are never placed in YAML, logs, command arguments, or SMO HTML.
install_secret_value "$ODU_LOCAL_CONFIG_TOKEN" "$ODU_LOCAL_CONFIG_TOKEN_FILE"
install_secret_value "$CU_CP_LOCAL_CONFIG_TOKEN" "$CU_CP_LOCAL_CONFIG_TOKEN_FILE"
install_secret_value "$CU_UP_LOCAL_CONFIG_TOKEN" "$CU_UP_LOCAL_CONFIG_TOKEN_FILE"
unset ODU_LOCAL_CONFIG_TOKEN CU_CP_LOCAL_CONFIG_TOKEN CU_UP_LOCAL_CONFIG_TOKEN
export -n ODU_LOCAL_CONFIG_TOKEN CU_CP_LOCAL_CONFIG_TOKEN CU_UP_LOCAL_CONFIG_TOKEN 2>/dev/null || true

# The topology contains only a reference to this mode-0600 file. Credential
# material is never serialized into topology.json or a command argument.
install_secret_value "$NETCONF_PASSWORD" "$SMO_NETCONF_PASSWORD_FILE"

ODU_HOST_KEY=$(cut -d' ' -f1,2 "$ODU_NETCONF_HOST_KEY_FILE.pub")
CU_CP_HOST_KEY=$(cut -d' ' -f1,2 "$CU_CP_NETCONF_HOST_KEY_FILE.pub")
CU_UP_HOST_KEY=$(cut -d' ' -f1,2 "$CU_UP_NETCONF_HOST_KEY_FILE.pub")
RIC_HOST_KEY=$(cut -d' ' -f1,2 "$RIC_NETCONF_HOST_KEY_FILE.pub")
TOPOLOGY_CANDIDATE=$(mktemp "$RUN/.topology.XXXXXX") ||
  die "cannot allocate topology candidate"
jq -e \
  --arg user "$NETCONF_USERNAME" \
  --arg credential_ref "$SMO_NETCONF_PASSWORD_FILE" \
  --arg odu_host_key "$ODU_HOST_KEY" \
  --arg cu_cp_host_key "$CU_CP_HOST_KEY" \
  --arg cu_up_host_key "$CU_UP_HOST_KEY" \
  --arg ric_host_key "$RIC_HOST_KEY" '
    .components |= map(
      . as $component |
      .o1 = (($component.o1 // {}) + {
        username: $user,
        auth_mode: "password-file",
        password_file: $credential_ref,
        private_key_file: "",
        host_key: (
          if $component.role == "o-du" then $odu_host_key
          elif $component.role == "o-cu-cp" then $cu_cp_host_key
          elif $component.role == "o-cu-up" then $cu_up_host_key
          elif $component.role == "near-rt-ric" then $ric_host_key
          else error("unsupported topology component role: " + $component.role)
          end
        )
      })
    )
  ' "$SMO_TOPOLOGY_TEMPLATE" > "$TOPOLOGY_CANDIDATE" ||
  die "cannot render versioned SMO topology"
# This launcher starts the NF units itself; the SMO must not also reconcile
# the gNB through the O2 deployment manager (both would own the same unit
# names). The pinned topology therefore records the gNB as desired stopped;
# the dashboard still observes the running components.
TOPOLOGY_STOPPED=$(mktemp "$RUN/.topology.XXXXXX") || die "cannot allocate topology candidate"
jq -e '.gnbs |= map(.desired_run_state = "stopped")' "$TOPOLOGY_CANDIDATE" > "$TOPOLOGY_STOPPED" ||
  die "cannot record the gNB desired run state in the SMO topology"
mv -f -- "$TOPOLOGY_STOPPED" "$TOPOLOGY_CANDIDATE"
jq -e --arg credential_ref "$SMO_NETCONF_PASSWORD_FILE" '
    .schema_version == "mmt.smo.topology/v3" and
    .revision == 0 and
    ([.components[].role] | sort == ["near-rt-ric", "o-cu-cp", "o-cu-up", "o-du"]) and
    all(.components[];
      .o1.auth_mode == "password-file" and
      .o1.password_file == $credential_ref and
      .o1.private_key_file == "" and
      (.o1.host_key | startswith("ssh-")) and
      (if .role == "near-rt-ric" then
         .observability.effective_config_url == "" and
         .observability.effective_config_instance == "" and
         .observability.auth_mode == "bearer-file" and
         (.observability.bearer_token_file | startswith("/"))
       elif .role == "o-cu-cp" then
         .observability.effective_config_instance == "dev-cu-cp" and
         .observability.auth_mode == "none" and
         .observability.bearer_token_file == ""
       elif .role == "o-cu-up" then
         .observability.effective_config_instance == "dev-cu-up" and
         .observability.auth_mode == "none" and
         .observability.bearer_token_file == ""
       elif .role == "o-du" then
         .observability.effective_config_instance == "oai-du-1" and
         .observability.auth_mode == "none" and
         .observability.bearer_token_file == ""
       else false end)) and
    ([.. | objects | keys[] | select(. == "password")] | length == 0)
  ' "$TOPOLOGY_CANDIDATE" >/dev/null ||
  die "rendered SMO topology failed credential, role, or observability validation"
install_config "$TOPOLOGY_CANDIDATE" "$SMO_TOPOLOGY_FILE" "$SMO_TOPOLOGY_POLICY"
install_config "$OAI_ODU_O1_CONFIG" "$ODU_O1_CONFIG_DESTINATION" "$O1_CM_BOOTSTRAP_POLICY"
install_config "$CU_CP_O1_CONFIG" "$CU_CP_O1_CONFIG_DESTINATION" "$O1_CM_BOOTSTRAP_POLICY"
install_config "$CU_UP_O1_CONFIG" "$CU_UP_O1_CONFIG_DESTINATION" "$O1_CM_BOOTSTRAP_POLICY"
install_config "$RIC_O1_CONFIG" "$RIC_O1_CONFIG_DESTINATION" "$O1_CM_BOOTSTRAP_POLICY"
rm -f -- "$TOPOLOGY_CANDIDATE"
unset NETCONF_PASSWORD NETCONF_PASSWORD_HASH
export -n NETCONF_PASSWORD 2>/dev/null || true
log "  O1 configuration and versioned pinned topology ready"

# 4. Install persistent component-owned startup documents. The selected policy
# owns whether deployment YAML initializes a missing file or deliberately
# replaces it. The GUI and process use this exact file; there is no shadow copy.
install_config "$DEPLOY/smo.yaml" "$SMO_RUNTIME_CONFIG" "$LOCAL_STARTUP_CONFIG_POLICY"
install_config "$DEPLOY/ric.yaml" "$RIC_RUNTIME_CONFIG" "$LOCAL_STARTUP_CONFIG_POLICY"
install_config "$DEPLOY/ocu-cp.yaml" "$CU_CP_STARTUP_CONFIG" "$LOCAL_STARTUP_CONFIG_POLICY"
install_config "$DEPLOY/ocu-up.yaml" "$CU_UP_STARTUP_CONFIG" "$LOCAL_STARTUP_CONFIG_POLICY"
install_config "$OAI_ODU_CONFIG" "$ODU_STARTUP_CONFIG" "$LOCAL_STARTUP_CONFIG_POLICY"

# The SMO's O2 client (dev-loopback smo.yaml `o2:`) needs the host's
# O-Cloud deployment manager: its bearer token file, its configuration
# (deployments/oai-pnf/o2-deployment-manager.json, repository and release
# policy repointed under the DM state directory, as the WSL lab provisions
# it) and the estate package in its artifact repository. The same package
# digest the registration pins must come out of the packager, or the O2
# inventory and the SMO's catalog disagree.
LAUNCHER_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
O2DM_STATE_DIR=/var/lib/gnb/o2-deployment-manager
O2DM_LOG_DIR=/var/log/gnb/o2-deployment-manager
O2DM_CONFIG=/etc/mmt-gnb/o2-deployment-manager.json
O2DM_PACKAGE=aws-oai-rfsim-2x2
[ -x "$BIN/o2-deployment-manager" ] && [ -x "$BIN/nf-deployment-packager" ] ||
  die "missing $BIN/o2-deployment-manager or $BIN/nf-deployment-packager (go build ./smo/cmd/<tool>)"
sudo install -d -m 0755 /etc/mmt-gnb
sudo install -d -m 0710 -o root -g "$runtime_gid" "$O2DM_STATE_DIR"
sudo install -d -m 0750 -o root -g "$runtime_gid" "$O2DM_STATE_DIR/repo"
sudo install -d -m 0700 -o root -g root "$O2DM_STATE_DIR/state" "$O2DM_STATE_DIR/work" "$O2DM_LOG_DIR"
if ! sudo test -s "$O2DM_STATE_DIR/agent.token"; then
  head -c 48 /dev/urandom | base64 | tr -d '/+=\n' | sudo tee "$O2DM_STATE_DIR/agent.token" >/dev/null
fi
sudo chown "root:$runtime_gid" "$O2DM_STATE_DIR/agent.token"
sudo chmod 0640 "$O2DM_STATE_DIR/agent.token"
# Release-agent policy for this rig, the same posture the WSL lab runs: the
# signed-release path (cosign / aws / trust roots of a delivered release) is
# not exercised here, so the verification executables are /usr/bin/true
# unless the real tools are installed, the trust files are one lab key
# generated on this host, and the specification root is the checkout. A
# fresh-host delivery renders the checked-in policy with real values
# (docs/host-installation.md).
O2DM_LAB_TRUST="$O2DM_STATE_DIR/lab-trust.pem"
if ! sudo test -s "$O2DM_LAB_TRUST"; then
  openssl ecparam -name prime256v1 -genkey -noout 2>/dev/null | openssl ec -pubout 2>/dev/null |
    sudo tee "$O2DM_LAB_TRUST" >/dev/null || die "cannot generate the lab trust key"
  sudo chmod 0600 "$O2DM_LAB_TRUST"
fi
O2DM_COSIGN=$(command -v cosign || echo /usr/bin/true)
O2DM_AWS=$(command -v aws || echo /usr/bin/true)
[ "$O2DM_COSIGN" = /usr/bin/true ] && log "  release agent: cosign not installed, signature verification disabled for the rig (lab posture)"
jq -e --arg cosign "$O2DM_COSIGN" --arg aws "$O2DM_AWS" --arg trust "$O2DM_LAB_TRUST" --arg specs "$(cd -- "$LAUNCHER_DIR/../.." && pwd)" \
  '.cosignPath = $cosign | .awsCLIPath = $aws | .cosignPublicKeyFile = $trust | .cmsCAFile = $trust | .specificationRoot = $specs' \
  "$LAUNCHER_DIR/software-release-agent.json" | sudo tee "$O2DM_STATE_DIR/software-release-agent.json" >/dev/null ||
  die "cannot render the release agent policy"
sudo chmod 0600 "$O2DM_STATE_DIR/software-release-agent.json"
# The packager refuses an existing output path, so it writes into a fresh
# private directory.
O2DM_PACKAGE_DIR=$(mktemp -d "$RUN/.package.XXXXXX") || die "cannot allocate package candidate"
O2DM_PACKAGE_CANDIDATE="$O2DM_PACKAGE_DIR/$O2DM_PACKAGE.tar.gz"
"$BIN/nf-deployment-packager" -source "$LAUNCHER_DIR/nf-deployment-packages/$O2DM_PACKAGE" -output "$O2DM_PACKAGE_CANDIDATE" >/dev/null ||
  die "cannot build the $O2DM_PACKAGE deployment package"
O2DM_PACKAGE_DIGEST=$(sha256sum "$O2DM_PACKAGE_CANDIDATE" | cut -c1-64)
grep -Fq "\"artifactSha256\": \"$O2DM_PACKAGE_DIGEST\"" "$LAUNCHER_DIR/o2-deployment-manager.json" ||
  die "package $O2DM_PACKAGE digest $O2DM_PACKAGE_DIGEST is not the one registered in o2-deployment-manager.json; re-register before launching"
sudo install -m 0640 -o root -g "$runtime_gid" "$O2DM_PACKAGE_CANDIDATE" "$O2DM_STATE_DIR/repo/$O2DM_PACKAGE.tar.gz"
rm -rf -- "$O2DM_PACKAGE_DIR"
jq -e --arg repo "file://$O2DM_STATE_DIR/repo/" --arg policy "$O2DM_STATE_DIR/software-release-agent.json" \
  '.vendor.artifactRepositoryUrl = $repo | .vendor.softwareReleasePolicyFile = $policy' \
  "$LAUNCHER_DIR/o2-deployment-manager.json" | sudo tee "$O2DM_CONFIG" >/dev/null ||
  die "cannot render the O2 deployment manager configuration"
sudo chmod 0600 "$O2DM_CONFIG"
# The DU's capture policy names the pinned nFAPI dissector (its startup
# document carries the sha256); the DU refuses to start without it.
DISSECTOR_SRC="$LAUNCHER_DIR/../dissectors/oai_l1_nfapi.lua"
DISSECTOR_PIN=$(grep -m1 -o 'sha256: [0-9a-f]\{64\}' "$ODU_STARTUP_CONFIG" | cut -d' ' -f2)
DISSECTOR_ACTUAL=$(sha256sum "$DISSECTOR_SRC" | cut -c1-64)
[ -n "$DISSECTOR_PIN" ] && [ "$DISSECTOR_PIN" = "$DISSECTOR_ACTUAL" ] ||
  die "deployments/dissectors/oai_l1_nfapi.lua ($DISSECTOR_ACTUAL) does not match the DU startup pin ($DISSECTOR_PIN)"
sudo install -d -m 0755 /opt/frmcs/dissectors
sudo install -m 0644 "$DISSECTOR_SRC" /opt/frmcs/dissectors/oai_l1_nfapi.lua
grep -Fq 'artifact_repository_url: "file:///opt/mmt/artifacts/"' "$SMO_RUNTIME_CONFIG" ||
  die "the SMO configuration no longer carries the artifact_repository_url this launcher renders"
sed -i "s|artifact_repository_url: \"file:///opt/mmt/artifacts/\"|artifact_repository_url: \"file://$O2DM_STATE_DIR/repo/\"|" "$SMO_RUNTIME_CONFIG"

# N3 is local deployment infrastructure, not a source-tree constant. Render
# the mandatory rig value into the one persistent CU-UP startup document that
# both the process and SMO configuration view use.
CU_UP_CONFIG_CANDIDATE=$(mktemp "$CU_UP_STATE_DIR/.startup.XXXXXX") ||
  die "cannot allocate CU-UP startup candidate"
awk -v n3_bind_addr="$CU_UP_N3_BIND_ADDR" '
  /^[[:space:]]*n3_bind_addr:/ {
    sub(/:.*/, ": " n3_bind_addr)
    matches++
  }
  { print }
  END { if (matches != 1) exit 42 }
' "$CU_UP_STARTUP_CONFIG" > "$CU_UP_CONFIG_CANDIDATE" || {
  rm -f -- "$CU_UP_CONFIG_CANDIDATE"
  die "CU-UP base configuration must contain exactly one n3_bind_addr"
}
grep -Fq "n3_bind_addr: $CU_UP_N3_BIND_ADDR" "$CU_UP_CONFIG_CANDIDATE" || {
  rm -f -- "$CU_UP_CONFIG_CANDIDATE"
  die "rendered CU-UP startup config does not contain the configured N3 endpoint"
}
install_config "$CU_UP_CONFIG_CANDIDATE" "$CU_UP_STARTUP_CONFIG" replace
rm -f -- "$CU_UP_CONFIG_CANDIDATE"

# AMF service state changes with the cluster and therefore cannot be shipped.
CU_CONFIG=$CU_CP_STARTUP_CONFIG
grep -q '^ *amfs:' "$CU_CONFIG" || die "no amfs key in $CU_CONFIG"
[ "$(grep -c '^ *amfs:' "$CU_CONFIG")" -eq 1 ] ||
  die "CU startup config must contain exactly one amfs key"
CU_CONFIG_CANDIDATE=$(mktemp "$CU_CP_STATE_DIR/.startup.XXXXXX") ||
  die "cannot allocate CU startup candidate"
sed -E "s#amfs:.*#amfs: [\"$AMF_ENDPOINT\"]#" "$CU_CONFIG" > "$CU_CONFIG_CANDIDATE" ||
  die "cannot render CU AMF endpoint"
grep -Fq "amfs: [\"$AMF_ENDPOINT\"]" "$CU_CONFIG_CANDIDATE" ||
  die "rendered CU startup config does not contain the live AMF endpoint"
# The CU-CP single-homes its NGAP SCTP source (a wildcard bind advertises
# every host IP and k3d NAT then aborts the multihomed association). The
# correct source is host-specific — the Docker bridge address when the core
# is local, this host's address toward the core gateway when it is remote —
# so it is rewritten from the rig here, exactly like amfs. The ngap block is
# the one that carries `amfs:`, so its local_addr is the first after it.
awk -v repl="  local_addr: \"$CU_CP_N2_LOCAL_ADDR\"" '
  /^ *amfs:/ { seen=1 }
  seen && /^ *local_addr:/ && !done { print repl; done=1; next }
  { print }
' "$CU_CONFIG_CANDIDATE" > "$CU_CONFIG_CANDIDATE.2" &&
  mv -f "$CU_CONFIG_CANDIDATE.2" "$CU_CONFIG_CANDIDATE" ||
  die "cannot render CU NGAP local address"
grep -Fq "local_addr: \"$CU_CP_N2_LOCAL_ADDR\"" "$CU_CONFIG_CANDIDATE" ||
  die "rendered CU startup config does not carry the configured NGAP local address"
install_config "$CU_CONFIG_CANDIDATE" "$CU_CONFIG" replace
rm -f -- "$CU_CONFIG_CANDIDATE"

# The PNF and UE configurations are mandatory local inputs; never fall back to
# OAI compiled defaults when one is absent.
install_config "$OAI_PNF_CONFIG" "$OAI_PNF_RUNTIME_CONFIG" replace
[ -f "$OAI_UE_RUNTIME_CONFIG" ] && [ ! -L "$OAI_UE_RUNTIME_CONFIG" ] &&
  [ "$(stat -c '%u:%a' "$OAI_UE_RUNTIME_CONFIG")" = "$runtime_uid:600" ] ||
  die "rendered UE runtime config is missing or unprotected"

# 5. launch estate: RIC -> SMO -> CU-CP -> CU-UP -> O-DU ---------------
CURRENT_STAGE=estate-startup
for binary in "$BIN/ric" "$BIN/smo" "$BIN/ocu-cp" "$BIN/ocu-up" "$BIN/odu" \
              "$OAI/nr-softmodem" "$OAI/nr-uesoftmodem"; do
  [ -x "$binary" ] || die "required executable is missing: $binary"
done
launch_managed() {
  local name=$1 binary=$2 config=$3 state_dir=$4 log_dir=$5 unit
  shift 5
  local -a environment_options=()
  unit="$ESTATE_SYSTEMD_UNIT_PREFIX-$name.service"
  while [ "$#" -gt 0 ]; do
    environment_options+=(--setenv="$1")
    shift
  done
  log "launch $name as $unit"
  sudo systemd-run \
    --unit="$unit" --collect --quiet --service-type=exec \
    --uid="$runtime_uid" --gid="$runtime_gid" --working-directory="$RUN" \
    --property=Restart=on-failure --property=RestartSec=2s \
    --property=UMask=0077 --property=NoNewPrivileges=yes \
    --property=PrivateTmp=yes --property=ProtectSystem=strict \
    --property=ProtectHome=read-only \
    --property="ReadWritePaths=$state_dir $log_dir" \
    --property=StandardOutput=journal --property=StandardError=journal \
    "${environment_options[@]}" -- "$binary" -config "$config" ||
    die "cannot launch managed component $name"
}

# The O-Cloud deployment manager runs as root like its shipped unit
# (deployments/oai-pnf/systemd/mmt-o2-deployment-manager.service): it
# realizes packages as system units. Here it only serves the SMO's O2
# inventory; the gNB is desired stopped in the pinned topology.
O2DM_UNIT="$ESTATE_SYSTEMD_UNIT_PREFIX-o2-deployment-manager.service"
log "launch o2-deployment-manager as $O2DM_UNIT"
sudo systemd-run \
  --unit="$O2DM_UNIT" --collect --quiet --service-type=exec \
  --working-directory="$RUN" \
  --property=Restart=on-failure --property=RestartSec=2s \
  --property=UMask=0077 --property=NoNewPrivileges=yes \
  --property=PrivateTmp=yes --property=ProtectSystem=strict \
  --property=ProtectHome=read-only \
  --property="ReadWritePaths=$O2DM_STATE_DIR $O2DM_LOG_DIR" \
  --property=StandardOutput=journal --property=StandardError=journal \
  -- "$BIN/o2-deployment-manager" -config "$O2DM_CONFIG" ||
  die "cannot launch the O2 deployment manager"

launch_managed ric "$BIN/ric" "$RIC_RUNTIME_CONFIG" "$RIC_STATE_DIR" "$RIC_LOG_DIR" \
  "RIC_LOG_FILE=$RIC_LOG_FILE" \
  "RIC_XAPP_HTTP_BEARER_TOKEN_FILE=$RIC_HTTP_BEARER_TOKEN_FILE" \
  "RIC_A1_BEARER_TOKEN_FILE=$RIC_HTTP_BEARER_TOKEN_FILE" \
  "RIC_A1_CALLBACK_BEARER_TOKEN_FILE=$RIC_A1_CALLBACK_BEARER_TOKEN_FILE" \
  "RIC_NETCONF_HOST_KEY_PATH=$RIC_NETCONF_HOST_KEY_FILE" \
  "RIC_NETCONF_USERS_FILE=$RIC_NETCONF_USERS_FILE" \
  "RIC_NETCONF_STORE_PATH=$RIC_O1_CONFIG_DESTINATION"
sleep "$RIC_STARTUP_DELAY_SECONDS"

launch_managed smo "$BIN/smo" "$SMO_RUNTIME_CONFIG" "$SMO_STATE_DIR" "$SMO_LOG_DIR" \
  "SMO_LOG_FILE=$SMO_LOG_FILE" \
  "SMO_A1_BEARER_TOKEN_FILE=$RIC_HTTP_BEARER_TOKEN_FILE" \
  "SMO_A1_STATUS_CALLBACK_URL=$SMO_A1_STATUS_CALLBACK_URL" \
  "SMO_A1_STATUS_CALLBACK_LISTENER_MODE=$SMO_A1_STATUS_CALLBACK_LISTENER_MODE" \
  "SMO_A1_STATUS_CALLBACK_LISTEN_ADDR=$SMO_A1_STATUS_CALLBACK_LISTEN_ADDR" \
  "SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE=$SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE" \
  "SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES=$SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES" \
  "SMO_A1_STATUS_CALLBACK_READ_HEADER_TIMEOUT=$SMO_A1_STATUS_CALLBACK_READ_HEADER_TIMEOUT" \
  "SMO_A1_STATUS_CALLBACK_READ_TIMEOUT=$SMO_A1_STATUS_CALLBACK_READ_TIMEOUT" \
  "SMO_A1_STATUS_CALLBACK_WRITE_TIMEOUT=$SMO_A1_STATUS_CALLBACK_WRITE_TIMEOUT" \
  "SMO_A1_STATUS_CALLBACK_SHUTDOWN_TIMEOUT=$SMO_A1_STATUS_CALLBACK_SHUTDOWN_TIMEOUT" \
  "SMO_DASHBOARD_LISTEN_ADDR=$SMO_DASHBOARD_LISTEN_ADDR" \
  "SMO_DASHBOARD_TOPOLOGY_FILE=$SMO_TOPOLOGY_FILE" \
  "SMO_DASHBOARD_AUTH_MODE=$SMO_DASHBOARD_AUTH_MODE" \
  "SMO_DASHBOARD_AUTH_USERS_FILE=$SMO_DASHBOARD_AUTH_USERS_FILE" \
  "SMO_DASHBOARD_AUTH_REALM=$SMO_DASHBOARD_AUTH_REALM" \
  "SMO_DASHBOARD_TLS_CERT_FILE=$SMO_DASHBOARD_TLS_CERT_FILE" \
  "SMO_DASHBOARD_TLS_KEY_FILE=$SMO_DASHBOARD_TLS_KEY_FILE" \
  "SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES=$SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES" \
  "SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT=$SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT"
sleep "$SMO_STARTUP_DELAY_SECONDS"

smo_https_ready() {
  curl --config - >/dev/null 2>&1 <<CURL
noproxy = "*"
fail
silent
show-error
cacert = "$SMO_DASHBOARD_TLS_CERT_FILE"
connect-to = "$SMO_DASHBOARD_PUBLIC_HOST:$DASHBOARD_BIND_PORT:$DASHBOARD_BIND_HOST:$DASHBOARD_BIND_PORT"
header = "Authorization: $DASHBOARD_AUTHORIZATION_VALUE"
url = "https://$SMO_DASHBOARD_PUBLIC_HOST:$DASHBOARD_BIND_PORT/healthz"
CURL
}
for i in $(seq 1 "$SMO_HTTPS_READY_ATTEMPTS"); do
  smo_https_ready && break
  sleep "$SMO_HTTPS_READY_POLL_SECONDS"
done
smo_https_ready || die "SMO HTTPS listener did not become ready with the configured SAN certificate"
unset DASHBOARD_AUTHORIZATION_VALUE
if curl --noproxy '*' --fail --silent --max-time "$SMO_HTTPS_READY_POLL_SECONDS" \
  "http://$SMO_DASHBOARD_LISTEN_ADDR/healthz" >/dev/null 2>&1; then
  die "SMO public dashboard unexpectedly accepted plaintext HTTP"
fi
log "  SMO HTTPS: ready; plaintext HTTP: rejected"
launch_managed ocu-cp "$BIN/ocu-cp" "$CU_CP_STARTUP_CONFIG" "$CU_CP_STATE_DIR" "$CU_CP_LOG_DIR" \
  "OCU_LOG_FILE=$CU_CP_LOG_FILE" \
  "OCU_NETCONF_HOST_KEY_PATH=$CU_CP_NETCONF_HOST_KEY_FILE" \
  "OCU_NETCONF_USERS_FILE=$CU_CP_NETCONF_USERS_FILE" \
  "OCU_NETCONF_STORE_PATH=$CU_CP_O1_CONFIG_DESTINATION" \
  "OCU_LOCAL_CONFIG_MAINTENANCE_CREDENTIAL_FILE=$CU_CP_LOCAL_CONFIG_TOKEN_FILE"
sleep "$CU_CP_STARTUP_DELAY_SECONDS"
launch_managed ocu-up "$BIN/ocu-up" "$CU_UP_STARTUP_CONFIG" "$CU_UP_STATE_DIR" "$CU_UP_LOG_DIR" \
  "OCU_LOG_FILE=$CU_UP_LOG_FILE" \
  "OCU_NETCONF_HOST_KEY_PATH=$CU_UP_NETCONF_HOST_KEY_FILE" \
  "OCU_NETCONF_USERS_FILE=$CU_UP_NETCONF_USERS_FILE" \
  "OCU_NETCONF_STORE_PATH=$CU_UP_O1_CONFIG_DESTINATION" \
  "OCU_LOCAL_CONFIG_MAINTENANCE_CREDENTIAL_FILE=$CU_UP_LOCAL_CONFIG_TOKEN_FILE"
sleep "$CU_UP_STARTUP_DELAY_SECONDS"
launch_managed odu "$BIN/odu" "$ODU_STARTUP_CONFIG" "$ODU_STATE_DIR" "$ODU_LOG_DIR" \
  "GNB_LOG_FILE=$ODU_LOG_FILE" \
  "GNB_NETCONF_HOST_KEY_PATH=$ODU_NETCONF_HOST_KEY_FILE" \
  "GNB_NETCONF_USERS_FILE=$ODU_NETCONF_USERS_FILE" \
  "GNB_NETCONF_STORE_PATH=$ODU_O1_CONFIG_DESTINATION" \
  "GNB_LOCAL_CONFIG_MAINTENANCE_CREDENTIAL_FILE=$ODU_LOCAL_CONFIG_TOKEN_FILE"
sleep "$ODU_STARTUP_DELAY_SECONDS"

for unit in "${ESTATE_UNITS[@]}"; do
  sudo systemctl is-active --quiet "$unit" ||
    die "managed component unit is not active: $unit"
done

# 6. OAI L1 (PNF) and rfsim UE -----------------------------------------
CURRENT_STAGE=oai-l1-startup
#
# The PNF sends START.response only after its RU has an rfsim peer. Launching
# the UE after waiting for that response is a circular readiness dependency.
# Start both configured peers, then gate the estate on the completed P5/P7
# ladder. The UE retries its configured rfsim connection while L1 initializes.
log "launch OAI PNF (real L1) - P5 ladder + PNF slot clock..."
install_secret_value "" "$OAI_PNF_LOG_FILE"
(
  cd "$RUN" || exit 1
  exec systemd-run --user --scope --unit="$OAI_PNF_SCOPE" --quiet \
    --property="CPUQuota=$OAI_PNF_CPU_PERCENT%" \
    --property="CPUQuotaPeriodSec=$OAI_CPU_QUOTA_PERIOD" \
    -- env "NFAPI_TRACE_LEVEL=$OAI_PNF_TRACE_LEVEL" \
    stdbuf -oL "$OAI/nr-softmodem" -O "$OAI_PNF_RUNTIME_CONFIG" --nfapi PNF --rfsim
) >>"$OAI_PNF_LOG_FILE" 2>&1 &
OAI_RUNNER_PIDS+=("$!")
# stdbuf -oL above: the ladder markers ("Sending first P7 slot indication")
# are plain printf lines on the PNF's stdout, block-buffered once redirected
# to the log file, while the nFAPI library's "Sent ..." traces reach stderr
# unbuffered; a quiet PNF would hold the P7 marker in its buffer past the wait.

# The UE is launched after the P5 ladder: its tuning is derived from the
# cell the DU configured into the PHY (see below), not from stored numbers.
pnf_ready() {
  systemctl --user is-active --quiet "$OAI_PNF_SCOPE" &&
    grep -qaF "Sent NFAPI_PNF_START_RESP" "$OAI_PNF_LOG_FILE" 2>/dev/null &&
    grep -qaF "Sending first P7 slot indication" "$OAI_PNF_LOG_FILE" 2>/dev/null
}
for i in $(seq 1 "$PNF_READY_ATTEMPTS"); do
  pnf_ready && break
  sleep "$PNF_READY_POLL_SECONDS"
done
if ! pnf_ready; then
  pnf_unit_state="$(systemctl --user is-active "$OAI_PNF_SCOPE" 2>&1 || true)"
  ue_unit_state="$(sudo systemctl is-active "$OAI_UE_SERVICE" 2>&1 || true)"
  p5_marker=false
  p7_marker=false
  grep -qaF "Sent NFAPI_PNF_START_RESP" "$OAI_PNF_LOG_FILE" 2>/dev/null && p5_marker=true
  grep -qaF "Sending first P7 slot indication" "$OAI_PNF_LOG_FILE" 2>/dev/null && p7_marker=true
  log "  P5/P7 diagnostic: pnf-unit=$pnf_unit_state ue-unit=$ue_unit_state p5=$p5_marker p7=$p7_marker"
  die "OAI P5/P7 ladder was not confirmed"
fi
log "  P5/P7 ladder: up"

# The UE is tuned from the cell the DU actually configured into the PHY: the
# DU logs its CONFIG.request cell parameters once per P5 ladder
# ("[p5] CONFIG.request cell ... dl_frequency_khz=<Point A> dl_grid_size=<N_RB>
# scs_common=<mu> ssb_offset_point_a=<RB> ssb_subcarrier_offset=<k>").
#   carrier centre = Point A + 12*N_RB*(15<<mu)/2 kHz, what the OAI L1 tunes
#     (openair1/PHY/INIT/nr_init.c) and what nr-uesoftmodem -C expects;
#   --ssb = 12*(ssbOffsetPointA >> mu) + (ssbSubcarrierOffset >> mu), the
#     L1's own SSB start subcarrier (nr_get_ssb_start_sc, FR1).
# The rig file's OAI_UE_RESOURCE_BLOCKS / OAI_UE_CENTER_FREQUENCY_HZ /
# OAI_UE_NUMEROLOGY stay the explicit contract and must agree, so a stale
# rig file fails here with the derived values instead of a silent sync miss.
# The managed DU unit logs to the journal (launch_managed); its file sink
# lives in the unit's private /tmp. Read the journal, the file second.
# Newest first, first hit only: at nfapi DEBUG a forward journal scan takes
# a minute.
ue_cell_line=$(sudo journalctl -u "$DU_UNIT" -o cat --no-pager -r 2>/dev/null | grep -a -m1 -o '\[p5\] CONFIG.request cell [^"]*')
[ -n "$ue_cell_line" ] || ue_cell_line=$(tac "$ODU_LOG_FILE" 2>/dev/null | grep -a -m1 -o '\[p5\] CONFIG.request cell [^"]*')
[ -n "$ue_cell_line" ] || die "the DU ($DU_UNIT) logged no '[p5] CONFIG.request cell' line after the P5 ladder"
ue_cell_field() { printf '%s\n' "$ue_cell_line" | grep -o " $1=[0-9]*" | head -1 | cut -d= -f2; }
ue_point_a_khz=$(ue_cell_field dl_frequency_khz)
ue_grid=$(ue_cell_field dl_grid_size)
ue_mu=$(ue_cell_field scs_common)
ue_ssb_offset=$(ue_cell_field ssb_offset_point_a)
ue_ssb_sco=$(ue_cell_field ssb_subcarrier_offset)
[ -n "$ue_point_a_khz" ] && [ -n "$ue_grid" ] && [ -n "$ue_mu" ] && [ -n "$ue_ssb_offset" ] && [ -n "$ue_ssb_sco" ] ||
  die "incomplete DU cell line: $ue_cell_line"
ue_centre_hz=$(( (ue_point_a_khz + (12 * ue_grid * (15 << ue_mu)) / 2) * 1000 ))
ue_ssb_start=$(( 12 * (ue_ssb_offset >> ue_mu) + (ue_ssb_sco >> ue_mu) ))
[ "$OAI_UE_CENTER_FREQUENCY_HZ" = "$ue_centre_hz" ] ||
  die "OAI_UE_CENTER_FREQUENCY_HZ=$OAI_UE_CENTER_FREQUENCY_HZ but the DU's cell (Point A $ue_point_a_khz kHz, $ue_grid RB, mu=$ue_mu) puts the carrier centre at $ue_centre_hz Hz"
[ "$OAI_UE_RESOURCE_BLOCKS" = "$ue_grid" ] ||
  die "OAI_UE_RESOURCE_BLOCKS=$OAI_UE_RESOURCE_BLOCKS but the DU's cell has $ue_grid resource blocks"
[ "$OAI_UE_NUMEROLOGY" = "$ue_mu" ] ||
  die "OAI_UE_NUMEROLOGY=$OAI_UE_NUMEROLOGY but the DU's cell uses scs_common=$ue_mu"
log "launch one configured rfsim UE (carrier centre $ue_centre_hz Hz, $ue_grid RB, mu=$ue_mu, SSB start subcarrier $ue_ssb_start, from the DU's CONFIG.request)..."
install_secret_value "" "$OAI_UE_LOG_FILE"
sudo systemd-run --unit="$OAI_UE_SERVICE" --collect --quiet --service-type=exec \
  --uid="$runtime_uid" --gid="$runtime_gid" --working-directory="$RUN" \
  --property="CPUQuota=$OAI_UE_CPU_PERCENT%" \
  --property="CPUQuotaPeriodSec=$OAI_CPU_QUOTA_PERIOD" \
  --property="AmbientCapabilities=$OAI_UE_AMBIENT_CAPABILITIES" \
  --property="CapabilityBoundingSet=$OAI_UE_AMBIENT_CAPABILITIES" \
  --property=NoNewPrivileges=yes --property=UMask=0077 \
  --property="StandardOutput=append:$OAI_UE_LOG_FILE" \
  --property="StandardError=append:$OAI_UE_LOG_FILE" \
  -- "$OAI/nr-uesoftmodem" \
  -r "$OAI_UE_RESOURCE_BLOCKS" --numerology "$OAI_UE_NUMEROLOGY" \
  --band "$OAI_UE_BAND" -C "$OAI_UE_CENTER_FREQUENCY_HZ" --ssb "$ue_ssb_start" \
  --ue-nb-ant-rx "$OAI_UE_RX_ANTENNAS" -O "$OAI_UE_RUNTIME_CONFIG" --rfsim
for i in $(seq 1 10); do
  sudo systemctl is-active --quiet "$OAI_UE_SERVICE" && break
  sleep 1
done
sudo systemctl is-active --quiet "$OAI_UE_SERVICE" || die "the rfsim UE unit did not start: $OAI_UE_SERVICE"
# 7. verify ------------------------------------------------------------
#
# Registration is asserted from the two ends that cannot both be wrong,
# not from a phrase in one NF's log.
#
#   ue_registered  - the UE received a Registration Accept. Only the AMF
#                    sends one, and only after 5G-AKA succeeds.
#   aka_confirmed  - the AUSF answered 200 to the 5g-aka-confirmation
#                    PUT for this IMSI, i.e. it accepted the UE's RES*.
#
# This used to grep the AMF log for "Registration complete|accept" or
# "InitialUEMessage". This core logs neither -- it writes "ngap: uplink
# dispatched + downlink sent" with a kind field -- so the check printed 0
# for a run that had registered perfectly well, and would have printed
# the same 0 for a run that failed. A check that cannot tell those apart
# is worse than no check: it reads as evidence.
ue_registered() { grep -acE "FGS_REGISTRATION_ACCEPT|Registration Accept" "$OAI_UE_LOG_FILE" 2>/dev/null; }
aka_confirmed() {
  kubectl logs -n "$CORE_NAMESPACE" "deploy/$AUSF_DEPLOYMENT" --since="$CORE_LOG_LOOKBACK" 2>/dev/null \
    | grep -c "5g-aka-confirmation.*\"status\":200"
}
registration_timeout=$((REGISTRATION_ATTEMPTS * REGISTRATION_POLL_SECONDS))
log "verifying registration (up to ${registration_timeout}s)..."
CURRENT_STAGE=ue-registration
for i in $(seq 1 "$REGISTRATION_ATTEMPTS"); do
  [ "$(ue_registered)" -ge 1 ] && [ "$(aka_confirmed)" -ge 1 ] && break
  sleep "$REGISTRATION_POLL_SECONDS"
done
UE_REGISTRATION_ACCEPT_COUNT=$(ue_registered)
AKA_CONFIRMATION_COUNT=$(aka_confirmed)
[ "$UE_REGISTRATION_ACCEPT_COUNT" -ge 1 ] ||
  die "one-UE registration gate failed: UE did not receive Registration Accept"
[ "$AKA_CONFIRMATION_COUNT" -ge 1 ] ||
  die "one-UE registration gate failed: AUSF did not confirm 5G-AKA RES*"

ue_tunnel_ipv4() {
  ip -4 -o addr show dev "$UE_TUNNEL_INTERFACE" scope global 2>/dev/null |
    awk 'NR == 1 { split($4, address, "/"); print address[1] }'
}

ue_tunnel_ready() {
  local ue_ipv4 ue_ipv4_int
  sudo systemctl is-active --quiet "$OAI_UE_SERVICE" || return 1
  ue_ipv4=$(ue_tunnel_ipv4)
  [ -n "$ue_ipv4" ] || return 1
  ipv4_to_uint32 "$ue_ipv4" ue_ipv4_int || return 1
  [ "$((ue_ipv4_int & UE_EXPECTED_MASK_INT))" -eq "$UE_EXPECTED_NETWORK_INT" ]
}

pdu_timeout=$((PDU_SESSION_ATTEMPTS * PDU_SESSION_POLL_SECONDS))
log "verifying PDU session and UE tunnel (up to ${pdu_timeout}s)..."
CURRENT_STAGE=pdu-session
for i in $(seq 1 "$PDU_SESSION_ATTEMPTS"); do
  ue_tunnel_ready && break
  sleep "$PDU_SESSION_POLL_SECONDS"
done
ue_tunnel_ready ||
  die "one-UE PDU-session gate failed: $UE_TUNNEL_INTERFACE has no IPv4 address in $UE_TUNNEL_EXPECTED_CIDR"
UE_TUNNEL_IPV4=$(ue_tunnel_ipv4)
UE_RNTI_HEX=$(grep -aoE 'RNTI [[:xdigit:]]{1,4}' "$OAI_UE_LOG_FILE" 2>/dev/null |
  awk 'END { print toupper($2) }')
[ -n "$UE_RNTI_HEX" ] || die "one-UE evidence gate failed: OAI UE log has no assigned RNTI"
UE_RNTI="0x$UE_RNTI_HEX"

PING_EVIDENCE_TMP=$(mktemp "$RUN/.ue-data-ping.XXXXXX")
CURRENT_STAGE=user-plane-ping
if ! ping -I "$UE_TUNNEL_INTERFACE" -c "$UE_DATA_PING_COUNT" \
  -w "$UE_DATA_PING_DEADLINE_SECONDS" "$UE_DATA_TEST_TARGET" >"$PING_EVIDENCE_TMP" 2>&1; then
  rm -f -- "$PING_EVIDENCE_TMP"
  die "one-UE data-plane gate failed: $UE_DATA_TEST_TARGET is unreachable through $UE_TUNNEL_INTERFACE"
fi
PING_TRANSMITTED=$(awk -F', ' '/packets transmitted/ { print $1 + 0; exit }' "$PING_EVIDENCE_TMP")
PING_RECEIVED=$(awk -F', ' '/packets transmitted/ { print $2 + 0; exit }' "$PING_EVIDENCE_TMP")
PING_RTT_AVG_MS=$(awk -F'=' '/^(rtt|round-trip) / { gsub(/ /, "", $2); split($2, part, "/"); print part[2]; exit }' "$PING_EVIDENCE_TMP")
rm -f -- "$PING_EVIDENCE_TMP"
[ "$PING_RECEIVED" -eq "$UE_DATA_PING_COUNT" ] ||
  die "one-UE data-plane gate failed: received $PING_RECEIVED of $UE_DATA_PING_COUNT echo replies"
stop_packet_captures

UE_TEST_EVIDENCE_TMP=$(mktemp "$RUN/.ue-test-evidence.XXXXXX")
jq -n \
  --arg verified_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg imsi "$UE_TEST_IMSI" \
  --arg rnti "$UE_RNTI" \
  --arg interface "$UE_TUNNEL_INTERFACE" \
  --arg ipv4 "$UE_TUNNEL_IPV4" \
  --arg expected_cidr "$UE_TUNNEL_EXPECTED_CIDR" \
  --arg session_type "$UE_PDU_SESSION_TYPE" \
  --arg dnn "$UE_PDU_SESSION_DNN" \
  --arg sd "$UE_PDU_SESSION_SD" \
  --arg target "$UE_DATA_TEST_TARGET" \
  --arg rtt_avg_ms "$PING_RTT_AVG_MS" \
  --argjson pdu_session_id "$UE_PDU_SESSION_ID" \
  --argjson sst "$UE_PDU_SESSION_SST" \
  --argjson registration_accepts "$UE_REGISTRATION_ACCEPT_COUNT" \
  --argjson aka_confirmations "$AKA_CONFIRMATION_COUNT" \
  --argjson ping_transmitted "$PING_TRANSMITTED" \
  --argjson ping_received "$PING_RECEIVED" \
  '{schema_version: 1, verified_at: $verified_at, result: "pass",
    ue: {imsi: $imsi, rnti: $rnti, interface: $interface, ipv4: $ipv4,
      expected_cidr: $expected_cidr},
    session: {id: $pdu_session_id, type: $session_type, dnn: $dnn, sst: $sst, sd: $sd},
    control_plane: {registration_accepts: $registration_accepts,
      aka_confirmations: $aka_confirmations},
    data_plane: {target: $target, transmitted: $ping_transmitted,
      received: $ping_received, rtt_avg_ms: $rtt_avg_ms}}' >"$UE_TEST_EVIDENCE_TMP"
chmod 600 "$UE_TEST_EVIDENCE_TMP"
mv -f -- "$UE_TEST_EVIDENCE_TMP" "$UE_TEST_EVIDENCE_FILE"
NODES=$(curl -s -H "Authorization: Bearer $RIC_HTTP_BEARER_TOKEN" "$RIC_NODES_URL" 2>/dev/null)
echo "----------------------------------------------------------------"
# The RIC reports each E2 node with its own connected flag, so count
# that rather than pattern-matching identifiers.
echo "  RIC E2 nodes (want $EXPECTED_E2_NODES):                 $(echo "$NODES" | grep -o '"connected":true' | wc -l)"
echo "  N2 NG Setup (CU-CP<->AMF):                $(kubectl logs -n "$CORE_NAMESPACE" "deploy/$AMF_DEPLOYMENT" --since="$CORE_LOG_LOOKBACK" 2>/dev/null | grep -ciE 'NG ?Setup')"
# Neither side logs the F1 Setup procedure by name at INFO, so measure
# association state and the UE-associated signalling that rides it.
echo "  F1 assoc up (O-DU->CU-CP):                $(grep -acE '\[f1ap\] association up' "$ODU_LOG_FILE" 2>/dev/null)"
echo "  F1 UE context CONFIGURED:                 $(grep -acE '\[f1ap\] UE [0-9]+ . CONFIGURED' "$ODU_LOG_FILE" 2>/dev/null)"
echo "  UE MIB/SIB1 decode:                       $(grep -ciE 'SIB1|MIB' "$OAI_UE_LOG_FILE" 2>/dev/null)"
echo "  UE RRC connected:                         $(grep -ciE 'RRC.*(Connected|Setup ?Complete)' "$OAI_UE_LOG_FILE" 2>/dev/null)"
echo "  UE Registration Accept (NAS):             $UE_REGISTRATION_ACCEPT_COUNT"
echo "  5G-AKA confirmed @ AUSF (RES* ok):        $AKA_CONFIRMATION_COUNT"
echo "  UE PDU tunnel IPv4:                       $UE_TUNNEL_IPV4"
echo "  UE data-plane echo replies:               $PING_RECEIVED/$PING_TRANSMITTED"
echo "  UE test evidence:                         $UE_TEST_EVIDENCE_FILE"
echo "  logs: $RIC_LOG_FILE $SMO_LOG_FILE $CU_CP_LOG_FILE $CU_UP_LOG_FILE $ODU_LOG_FILE $OAI_PNF_LOG_FILE $OAI_UE_LOG_FILE"
echo "----------------------------------------------------------------"
log "FRMCS_GNB_VERIFIED_SUCCESS"
log "verified control plane, one UE, PDU session, and data plane"
log "estate up - Ctrl-C to tear down."
while true; do sleep "$ESTATE_IDLE_POLL_SECONDS"; done
