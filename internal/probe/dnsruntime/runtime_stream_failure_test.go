package dnsruntime

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

// A stream can fail before connecting to the private socket too. That is still
// local control failure, not evidence that the outbound supplier was contacted.
func TestSessionUnavailableStreamSocketIsLocal(t *testing.T) {
	s := &Session{lease: &Lease{generation: &Generation{socket: filepath.Join(t.TempDir(), "missing.sock")}}}
	_, err := s.DialContext(context.Background(), &C.Metadata{Host: "uncontacted.invalid", DstPort: 80})
	evidence := EvidenceFromError(err)
	if evidence == nil || evidence.Stage != "control" || evidence.Code != "worker_dial_failed" {
		t.Fatalf("private socket failure lost local provenance: err=%v evidence=%+v", err, evidence)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.DialContext(ctx, &C.Metadata{Host: "uncontacted.invalid", DstPort: 80}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled local socket dial=%v", err)
	}
}

// Exercise the parent's real stream handshake with a controlled IPC peer. A
// missing ACK is local control evidence; an explicit outbound reply retains its
// distinct provenance. No supplier or outbound network operation is involved.
func TestSessionStreamFailureKeepsLocalAndOutboundEvidenceDistinct(t *testing.T) {
	for _, scenario := range []string{"missing_ack", "cancel", "deadline", "outbound_reply"} {
		t.Run(scenario, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "stream.sock")
			ln, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			entered, peerDone := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(peerDone)
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				var request message
				if readFrame(c, &request) != nil {
					return
				}
				close(entered)
				switch scenario {
				case "outbound_reply":
					_ = writeFrame(c, message{Code: "outbound_dial_failed"})
				case "cancel", "deadline":
					var b [1]byte
					_, _ = c.Read(b[:]) // parent cancellation/deadline closes IPC
				}
			}()
			control, workerControl := net.Pipe()
			defer control.Close()
			defer workerControl.Close()
			go func() {
				for {
					var request message
					if readFrame(workerControl, &request) != nil {
						return
					}
					if writeFrame(workerControl, message{Op: "ok"}) != nil {
						return
					}
				}
			}()
			g := &Generation{socket: socket, control: control, controlLock: make(chan struct{}, 1), stopping: make(chan struct{}), done: make(chan struct{})}
			s := &Session{lease: &Lease{generation: g}, id: "controlled-session", streams: map[net.Conn]struct{}{}}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if scenario == "deadline" {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), time.Second)
			}
			defer cancel()
			result := make(chan error, 1)
			go func() {
				conn, err := s.DialContext(ctx, &C.Metadata{Host: "uncontacted.invalid", DstPort: 80})
				if conn != nil {
					conn.Close()
				}
				result <- err
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("controlled IPC did not receive dial")
			}
			if scenario == "cancel" {
				cancel()
			}
			select {
			case err := <-result:
				evidence := EvidenceFromError(err)
				switch scenario {
				case "missing_ack":
					if evidence == nil || evidence.Stage != "control" || evidence.Code != "worker_dial_failed" {
						t.Fatalf("missing ACK lost local provenance: err=%v evidence=%+v", err, evidence)
					}
				case "outbound_reply":
					if evidence == nil || evidence.Stage != "outbound_unknown" || evidence.Code != "outbound_dial_failed" {
						t.Fatalf("explicit outbound failure changed: err=%v evidence=%+v", err, evidence)
					}
				case "cancel":
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("cancel=%v", err)
					}
				case "deadline":
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("deadline=%v", err)
					}
				}
			case <-time.After(4 * time.Second):
				t.Fatal("stream cancellation/control cleanup stuck")
			}
			select {
			case <-peerDone:
			case <-time.After(3 * time.Second):
				t.Fatal("controlled peer did not stop")
			}
		})
	}
}
