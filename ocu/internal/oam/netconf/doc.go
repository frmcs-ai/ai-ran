// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package netconf provides the O1 NETCONF/SSH server for the O-DU.
//
// Wire stack (RFC 6241 + RFC 6242):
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
