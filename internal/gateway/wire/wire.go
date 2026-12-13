// Package wire is the protocol between envark-server and a gateway
// (envarkd --gateway). Both sides import it.
//
// The gateway dials the gateway port of the server over TLS with its client
// certificate and runs a yamux session on the connection. Each stream starts
// with one request and one reply, each a 4-byte big-endian length and a JSON
// body; a dial stream then carries the bytes of the database connection.
//
// The server opens dial streams. The gateway opens a hello stream once
// connected, and renew streams when its certificate nears expiry.
package wire

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// ALPN names the protocol in the TLS handshake.
const ALPN = "envark-gateway/1"

// ServerName is the name in the certificate of the gateway port. Gateways
// trust only the gateway CA, so the name does not depend on the host the
// server is reached at.
const ServerName = "envark-gateway"

// Ops of a stream.
const (
	OpDial  = "dial"
	OpHello = "hello"
	OpRenew = "renew"
)

// Timing shared by both sides.
const (
	// DialTimeout bounds the gateway's connection to a database.
	DialTimeout = 10 * time.Second
	// HeaderTimeout bounds reading the request and reply of a stream.
	HeaderTimeout = 15 * time.Second
	// CertTTL is the validity of a gateway certificate.
	CertTTL = 30 * 24 * time.Hour
	// RenewBefore is how long before expiry the gateway renews.
	RenewBefore = 10 * 24 * time.Hour
)

// maxMessage bounds a request or reply.
const maxMessage = 64 << 10

// Request starts a stream.
type Request struct {
	Op string `json:"op"`
	// Addr is host:port to dial (OpDial).
	Addr string `json:"addr,omitempty"`
	// Version and Hostname describe the gateway (OpHello).
	Version  string `json:"version,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	// CSR is a DER certificate request for the next certificate (OpRenew).
	CSR []byte `json:"csr,omitempty"`
}

// Reply answers a request.
type Reply struct {
	OK bool `json:"ok"`
	// Error says why not; for OpDial it is the gateway's dial error.
	Error string `json:"error,omitempty"`
	// Cert is the new DER certificate (OpRenew).
	Cert []byte `json:"cert,omitempty"`
}

// Write sends one message.
func Write(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxMessage {
		return errors.New("wire: message too large")
	}
	buf := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(buf, uint32(len(b)))
	copy(buf[4:], b)
	_, err = w.Write(buf)
	return err
}

// Read receives one message into v.
func Read(r io.Reader, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > maxMessage {
		return fmt.Errorf("wire: message of %d bytes", size)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
