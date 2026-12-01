// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"fmt"
	"syscall"
)

// DSCPTrafficClass validates a six-bit DiffServ Code Point and returns the
// complete IP traffic-class octet supplied to IP_TOS or IPV6_TCLASS.
//
// Local TS 38.472 v19.0.0 clause 6 states exactly: "The gNB-CU and gNB-DU
// shall support the Diffserv Code Point marking as described in IETF RFC
// 2474 [4]." Checked-in third_party/dpdk-25.11/lib/net/rte_ip4.h defines the
// DSCP mask as 0xfc and the ECN mask as 0x03; checked-in
// third_party/dpdk-25.11/drivers/net/mlx5/mlx5_flow.h defines the DSCP shift
// as two. The two low ECN bits are therefore left clear here.
func DSCPTrafficClass(dscp uint8) (int, error) {
	if dscp > 63 {
		return 0, fmt.Errorf("sctp: DSCP %d is outside 0..63", dscp)
	}
	return int(dscp) << 2, nil
}

func dscpSocketControl(dscp *uint8) func(string, string, syscall.RawConn) error {
	if dscp == nil {
		return nil
	}
	return func(_, _ string, raw syscall.RawConn) error {
		trafficClass, err := DSCPTrafficClass(*dscp)
		if err != nil {
			return err
		}
		return setSocketTrafficClass(raw, trafficClass)
	}
}
