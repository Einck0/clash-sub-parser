// Package dnsruntime runs each immutable management-DNS generation in a child
// copy of the CSP binary, shared by the production runner through a run lease.
package dnsruntime

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
)

const WorkerCommand = "__probe-dns-worker"
const maxFrame = 512 * 1024

const maxDial = 30 * time.Second

// EgressPolicy is supplied by the trusted deployment owner, NEVER by DNS YAML
// or an API request. Exceptions are exact destination IP:port pairs, not CIDRs.
// SystemDNS grants only port 53 for a compiled system endpoint. Certificates
// extend the worker trust store without changing any node's skip-verify setting.
type EgressPolicy struct {
	AllowedDNS   []netip.AddrPort `json:"allowed_dns,omitempty"`
	SystemDNS    []netip.Addr     `json:"system_dns,omitempty"`
	Certificates []string         `json:"certificates,omitempty"`
}
type message struct {
	Op           string                        `json:"op"`
	NodeCapacity int                           `json:"node_capacity,omitempty"`
	Plan         *dnsplan.Plan                 `json:"plan,omitempty"`
	Policy       EgressPolicy                  `json:"policy,omitempty"`
	Socket       string                        `json:"socket,omitempty"`
	Session      string                        `json:"session,omitempty"`
	Stream       string                        `json:"stream,omitempty"`
	Node         *domain.Node                  `json:"node,omitempty"`
	Host         string                        `json:"host,omitempty"`
	Port         uint16                        `json:"port,omitempty"`
	Timeout      int64                         `json:"timeout_ns,omitempty"`
	Code         string                        `json:"code,omitempty"`
	Evidence     *domain.ProbeDNSQueryEvidence `json:"evidence,omitempty"`
}

func encodeFrame(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) > maxFrame {
		return nil, errors.New("ipc_frame_too_large")
	}
	frame := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(b)))
	copy(frame[4:], b)
	return frame, nil
}
func writeFrame(w io.Writer, v any) error {
	frame, err := encodeFrame(v)
	if err != nil {
		return err
	}
	return writeEncodedFrame(w, frame)
}
func writeEncodedFrame(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func readFrame(r io.Reader, v any) error {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > maxFrame {
		return errors.New("ipc_frame_too_large")
	}
	b := make([]byte, int(n))
	if _, err := io.ReadFull(r, b); err != nil {
		// EOF is a clean parent-lifetime signal only BEFORE a new frame starts.
		// A complete length header with no body is still a truncated frame.
		if errors.Is(err, io.EOF) {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("ipc_invalid_frame")
	}
	return nil
}
