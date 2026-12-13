package dnsruntime

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	C "github.com/metacubex/mihomo/constant"
)

func TestWorkerStreamLifetimeDeadlinesAndHalfClose(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
	l, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peer := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(c)
		if _, err = http.ReadRequest(r); err != nil {
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
		body, err := io.ReadAll(r)
		if err != nil {
			return
		}
		peer <- string(body)
		_, _ = io.WriteString(c, "pong")
	}()
	node := domain.Node{Protocol: domain.ProtocolHTTP, Server: "proxy.node.test", Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port())}
	node.LogicalID = domain.ComputeConnectionLogicalID(node.Protocol, node.Server, node.Port, nil, node.Credentials)
	s, err := l.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := s.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Cancelling a completed Dial must not affect stream reads/writes (R2).
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	var b [1]byte
	_, err = conn.Read(b[:])
	if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
		t.Fatalf("expected read deadline, got %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err = io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	cw, ok := conn.(interface{ CloseWrite() error })
	if !ok {
		t.Fatal("missing half-close")
	}
	if err = cw.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	response, err := io.ReadAll(conn)
	if err != nil || string(response) != "pong" {
		t.Fatalf("half-close reply %q %v", response, err)
	}
	select {
	case got := <-peer:
		if got != "ping" {
			t.Fatal(got)
		}
	default:
		t.Fatal("peer missing request")
	}
	// Observations only: these are not hard memory-budget guarantees.
	if status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(g.PID()), "status")); err == nil {
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "VmRSS:") || strings.HasPrefix(line, "Threads:") {
				t.Log(line)
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join("/proc", strconv.Itoa(g.PID()), "fd")); err == nil {
		t.Logf("worker_fds=%d", len(entries))
	}
}
func TestWorkerStreamCloseAndParentEOF(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
	l, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peerClosed := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(c)
		if _, err = http.ReadRequest(r); err != nil {
			return
		}
		_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
		_, _ = io.Copy(io.Discard, r)
		close(peerClosed)
	}()
	node := domain.Node{Protocol: domain.ProtocolHTTP, Server: "proxy.node.test", Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port())}
	node.LogicalID = domain.ComputeConnectionLogicalID(node.Protocol, node.Server, node.Port, nil, node.Credentials)
	s, err := l.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.DialContext(context.Background(), &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	select {
	case <-peerClosed:
	case <-time.After(time.Second):
		t.Fatal("stream Close did not close the real socket")
	}
	// Closing the inherited control descriptor, without killing the process,
	// models parent EOF and must reap the complete generation.
	g.control.Close()
	select {
	case <-g.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("parent EOF did not terminate child")
	}
}
