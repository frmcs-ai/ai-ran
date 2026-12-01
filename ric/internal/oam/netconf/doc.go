// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package netconf provides the RIC management NETCONF/SSH server. The local
// O-RAN authority is O-RAN.WG3.O1-Interface-for-Near-RT-RIC-R003-v01.00;
// protocol behavior also depends on the separately governed IETF NETCONF/SSH
// specifications, so support is claimed only for the implemented subset.
//
// Wire stack:
//
//	┌─────────────────────────────────────────┐
//	│ rpc / notification XML  (handlers)      │  dispatch.go
//	├─────────────────────────────────────────┤
//	│ XML ↔ IETF-JSON converter               │  xmltojson.go
//	├─────────────────────────────────────────┤
//	│ NETCONF session state   (hello, caps)   │  session.go
//	├─────────────────────────────────────────┤
//	│ NETCONF 1.0 EOM framing (]]>]]>)        │  framing.go
//	├─────────────────────────────────────────┤
//	│ SSH transport (golang.org/x/crypto/ssh) │  server.go
//	└─────────────────────────────────────────┘
//
// The datastore (running / candidate / startup) is backed by ygot-
// generated structures from codecs/gen/o1; see datastore.go.
//
// What's complete:
//   - SSH listener + per-channel session goroutine
//   - <hello> exchange with NETCONF 1.0 capability advertise
//   - 1.0 EOM framing
//   - <rpc> dispatch: <get>, <get-config> (with <source>/<filter>),
//     <edit-config> (IETF-JSON native, XML via xmltojson conversion,
//     commits to candidate then promote on <commit>),
//     <lock> / <unlock> with holder tracking,
//     <close-session>, <kill-session>, <create-subscription>
//
// What's still deliberately deferred:
//   - notification streaming over <create-subscription> (we accept the
//     subscription but the alarm/PM event drains land elsewhere).
//   - NACM rule evaluation.
package netconf
