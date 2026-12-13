package dnsruntime

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	M "clash-sub-parser/internal/probe/mihomo"
	"github.com/metacubex/mihomo/component/ech"
	C "github.com/metacubex/mihomo/constant"
	MT "github.com/metacubex/tls"
	D "github.com/miekg/dns"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case WorkerCommand:
			os.Exit(ServeInherited())
		case raceFixtureCommand, exitFixtureCommand:
			if os.Args[1] == raceFixtureCommand {
				fmt.Fprint(os.Stderr, "WARNING: DATA RACE\ncontrolled detector-output fixture\n")
			}
			if code := ServeInherited(); code != 0 {
				os.Exit(code)
			}
			os.Exit(66)
		}
	}
	os.Exit(m.Run())
}
func fixtureCert(t *testing.T) (tls.Certificate, string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "probe-fixture"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"secret.node.test", "public.node.test", "localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	return cert, certPEM, keyPEM
}

type dnsFixture struct {
	url       string
	ap        netip.AddrPort
	cert      string
	mu        sync.Mutex
	questions []D.Question
	hold      <-chan struct{}
	arrived   chan<- struct{}
}

func (f *dnsFixture) record(q D.Question) {
	f.mu.Lock()
	f.questions = append(f.questions, q)
	f.mu.Unlock()
}
func (f *dnsFixture) has(name string, typ uint16) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, q := range f.questions {
		if q.Name == name && q.Qtype == typ {
			return true
		}
	}
	return false
}
func startDNS(t *testing.T, transport string, echConfig []byte, nxdomain bool) *dnsFixture {
	return startDNSHeld(t, transport, echConfig, nxdomain, nil, nil)
}
func startDNSHeld(t *testing.T, transport string, echConfig []byte, nxdomain bool, hold <-chan struct{}, arrived chan<- struct{}) *dnsFixture {
	t.Helper()
	f := &dnsFixture{hold: hold, arrived: arrived}
	answer := func(q *D.Msg) *D.Msg {
		r := new(D.Msg)
		r.SetReply(q)
		for _, question := range q.Question {
			f.record(question)
			if f.arrived != nil {
				f.arrived <- struct{}{}
			}
			if f.hold != nil {
				<-f.hold
			}
			if nxdomain {
				r.Rcode = D.RcodeNameError
				continue
			}
			switch question.Qtype {
			case D.TypeA:
				r.Answer = append(r.Answer, &D.A{Hdr: D.RR_Header{Name: question.Name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 60}, A: net.ParseIP("127.0.0.1")})
			case D.TypeHTTPS:
				if len(echConfig) > 0 {
					r.Answer = append(r.Answer, &D.HTTPS{SVCB: D.SVCB{Hdr: D.RR_Header{Name: question.Name, Rrtype: D.TypeHTTPS, Class: D.ClassINET, Ttl: 60}, Priority: 1, Target: ".", Value: []D.SVCBKeyValue{&D.SVCBECHConfig{ECH: echConfig}}}})
				}
			}
		}
		return r
	}
	handler := D.HandlerFunc(func(w D.ResponseWriter, q *D.Msg) { _ = w.WriteMsg(answer(q)) })
	switch transport {
	case "https":
		cert, certPEM, _ := fixtureCert(t)
		f.cert = certPEM
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			wire, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
			if err != nil {
				http.Error(w, "bad", 400)
				return
			}
			q := new(D.Msg)
			if q.Unpack(wire) != nil {
				http.Error(w, "bad", 400)
				return
			}
			body, _ := answer(q).Pack()
			w.Header().Set("Content-Type", "application/dns-message")
			_, _ = w.Write(body)
		}))
		server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		server.StartTLS()
		t.Cleanup(server.Close)
		f.url = server.URL + "/dns-query"
		f.ap = netip.MustParseAddrPort(server.Listener.Addr().String())
	case "udp":
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := &D.Server{PacketConn: pc, Handler: handler}
		go server.ActivateAndServe()
		t.Cleanup(func() { _ = server.Shutdown() })
		f.ap = netip.MustParseAddrPort(pc.LocalAddr().String())
		f.url = f.ap.String()
	case "tcp", "tls":
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		f.ap = netip.MustParseAddrPort(ln.Addr().String())
		if transport == "tls" {
			cert, certPEM, _ := fixtureCert(t)
			f.cert = certPEM
			ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}})
		}
		server := &D.Server{Listener: ln, Handler: handler}
		go server.ActivateAndServe()
		t.Cleanup(func() { _ = server.Shutdown() })
		f.url = transport + "://" + f.ap.String()
	default:
		t.Fatal("unsupported fixture transport")
	}
	return f
}
func launch(t *testing.T, f *dnsFixture, revision int64) *Generation {
	t.Helper()
	return launchArgs(t, f, revision, nil)
}
func launchArgs(t *testing.T, f *dnsFixture, revision int64, args []string) *Generation {
	t.Helper()
	// All real worker transports and the VLESS/ECH handshake must ignore an
	// unrelated client-only named route, without deleting it from saved DNS.
	p := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: revision, RawYAML: fmt.Sprintf("nameserver: ['https://unselected.invalid/dns-query#NamedClientRoute']\nproxy-server-nameserver: [%q]\ndefault-nameserver: [%q]\n", f.url, f.url)}, dnsplan.Options{})
	policy := EgressPolicy{AllowedDNS: []netip.AddrPort{f.ap}}
	if f.cert != "" {
		policy.Certificates = []string{f.cert}
	}
	return launchPlan(t, p, policy, args)
}
func launchPlan(t *testing.T, p dnsplan.Plan, policy EgressPolicy, args []string) *Generation {
	t.Helper()
	if p.Status.State != "ready" {
		t.Fatalf("plan: %+v", p.Status)
	}
	diagnostics := &workerDiagnostics{}
	o := LaunchOptions{Executable: os.Getenv("CSP_DNS_TEST_BINARY"), Args: args, Egress: policy, output: diagnostics, onExit: diagnostics.exitedWith}
	if len(args) != 0 {
		o.Executable = ""
	} // test-only oracle commands use the native test binary
	t.Cleanup(func() { assertWorkerDiagnostics(t, diagnostics) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	g, err := Start(ctx, p, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
}
func httpNode(t *testing.T) (domain.Node, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	seen := make(chan string, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(8 * time.Second))
				r := bufio.NewReader(c)
				req, err := http.ReadRequest(r)
				if err != nil {
					return
				}
				if req.Method != "CONNECT" {
					return
				}
				seen <- req.Host
				_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				req, err = http.ReadRequest(r)
				if err != nil {
					return
				}
				req.Body.Close()
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\nConnection: close\r\n\r\nworker-ok!")
			}()
		}
	}()
	port := int(netip.MustParseAddrPort(ln.Addr().String()).Port())
	node := domain.Node{Protocol: domain.ProtocolHTTP, DisplayName: "synthetic-node", Server: "proxy.node.test", Port: port, Credentials: domain.InboundProtocolCredential{Username: "fixture-user", Password: "fixture-password"}, ConnectionRevision: 1, Active: true}
	node.LogicalID = domain.ComputeConnectionLogicalID(node.Protocol, node.Server, node.Port, node.Credentials.Transport, node.Credentials)
	return node, seen
}
func getThrough(t *testing.T, s *Session) *domain.ProbeDNSQueryEvidence {
	t.Helper()
	capture := &evidenceOutbound{ProxyOutbound: s, evidence: make(chan *domain.ProbeDNSQueryEvidence, 4)}
	pc, err := M.NewProxyClientFromOutbound(capture, 5*time.Second, "worker-fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	resp, err := pc.Get("http://target.remote.invalid/probe")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "worker-ok!" {
		t.Fatalf("body %q err %v", body, err)
	}
	select {
	case e := <-capture.evidence:
		return e
	default:
		t.Fatal("successful stream omitted safe evidence")
		return nil
	}
}
func TestWorkerTransportsAndRemoteTarget(t *testing.T) {
	if os.Getenv("CSP_DNS_TEST_BINARY") != "" && os.Geteuid() == 0 {
		t.Fatal("real-binary worker acceptance must run as non-root")
	}
	for _, transport := range []string{"udp", "tcp", "tls", "https"} {
		t.Run(transport, func(t *testing.T) {
			f := startDNS(t, transport, nil, false)
			g := launch(t, f, 1)
			l, err := g.Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			node, seen := httpNode(t)
			s, err := l.OpenSession(context.Background(), node)
			if err != nil {
				t.Fatal(err)
			}
			getThrough(t, s)
			select {
			case host := <-seen:
				if host != "target.remote.invalid:80" {
					t.Fatalf("remote target %s", host)
				}
			case <-time.After(time.Second):
				t.Fatal("proxy did not receive domain")
			}
			if !f.has("proxy.node.test.", D.TypeA) || f.has("target.remote.invalid.", D.TypeA) {
				t.Fatalf("wrong DNS responsibilities: %+v", f.questions)
			}
		})
	}
}
func TestWorkerRetiringAndGenerationIsolation(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 11)
	l, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	g.Retire()
	if _, err = g.Acquire(); err == nil {
		t.Fatal("retiring admitted new run")
	}
	bad := startDNS(t, "udp", nil, true)
	next := launch(t, bad, 12)
	l2, err := next.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	node, _ := httpNode(t)
	s2, err := l2.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if conn, err := s2.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80}); err == nil {
		conn.Close()
		t.Fatal("failed explicit DNS escaped to another generation/fallback")
	}
	s, err := l.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	getThrough(t, s)
	if !bad.has("proxy.node.test.", D.TypeA) {
		t.Fatal("new generation not consumed")
	}
	l.Close()
	select {
	case <-g.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("last lease did not drain worker")
	}
}
func TestWorkerDynamicECHAndHTTP(t *testing.T) {
	config, key, err := ech.GenECHConfig("public.node.test")
	if err != nil {
		t.Fatal(err)
	}
	echBytes, err := base64.StdEncoding.DecodeString(config)
	if err != nil {
		t.Fatal(err)
	}
	_, certPEM, keyPEM := fixtureCert(t)
	cert, err := MT.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig := &MT.Config{Certificates: []MT.Certificate{cert}, MinVersion: MT.VersionTLS13}
	if err = ech.LoadECHKey(key, tlsConfig); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	accepted := make(chan bool, 1)
	target := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(8 * time.Second))
		tlsConn := MT.Server(c, tlsConfig)
		if tlsConn.Handshake() != nil {
			return
		}
		accepted <- tlsConn.ConnectionState().ECHAccepted
		// Minimal controlled VLESS TCP peer, with a real UUID credential and TLS/ECH.
		var head [18]byte
		if _, err = io.ReadFull(tlsConn, head[:]); err != nil {
			return
		}
		want, _ := hex.DecodeString("11111111111141118111111111111111")
		if string(head[1:17]) != string(want) {
			return
		}
		if _, err = io.CopyN(io.Discard, tlsConn, int64(head[17])); err != nil {
			return
		}
		var dest [4]byte
		if _, err = io.ReadFull(tlsConn, dest[:]); err != nil || dest[0] != 1 || dest[3] != 2 {
			return
		}
		var size [1]byte
		if _, err = io.ReadFull(tlsConn, size[:]); err != nil {
			return
		}
		name := make([]byte, size[0])
		if _, err = io.ReadFull(tlsConn, name); err != nil {
			return
		}
		target <- net.JoinHostPort(string(name), strconv.Itoa(int(binary.BigEndian.Uint16(dest[1:3]))))
		_, _ = tlsConn.Write([]byte{0, 0})
		req, err := http.ReadRequest(bufio.NewReader(tlsConn))
		if err != nil {
			return
		}
		req.Body.Close()
		_, _ = io.WriteString(tlsConn, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\nConnection: close\r\n\r\nworker-ok!")
	}()
	f := startDNS(t, "https", echBytes, false)
	f.cert += "\n" + certPEM
	g := launch(t, f, 1)
	l, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	node := domain.Node{Protocol: domain.ProtocolVLESS, Server: "proxy.node.test", Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port()), Credentials: domain.InboundProtocolCredential{UUID: "11111111-1111-4111-8111-111111111111", Transport: map[string]string{"tls": "true", "sni": "secret.node.test", "ech-opts": `{"enable":true}`}}, Active: true, ConnectionRevision: 1}
	node.LogicalID = domain.ComputeConnectionLogicalID(node.Protocol, node.Server, node.Port, node.Credentials.Transport, node.Credentials)
	s, err := l.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	evidence := getThrough(t, s)
	if evidence.Code != "" || evidence.Environment || !hasLookup(evidence, "ech", "ech_material_returned") || !hasLookup(evidence, "node_address", "address_returned") {
		t.Fatal("successful ECH/HTTP stream omitted observed method returns")
	}
	select {
	case ok := <-accepted:
		if !ok {
			t.Fatal("TLS did not accept ECH")
		}
	default:
		t.Fatal("no ECH handshake evidence")
	}
	select {
	case host := <-target:
		if host != "target.remote.invalid:80" {
			t.Fatal(host)
		}
	default:
		t.Fatal("no VLESS target evidence")
	}
	if !f.has("secret.node.test.", D.TypeHTTPS) || f.has("target.remote.invalid.", D.TypeA) {
		t.Fatalf("wrong dynamic ECH query: %+v", f.questions)
	}
}
func TestWorkerDialCancelAndCrash(t *testing.T) {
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
	entered := make(chan struct{})
	closed := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err = http.ReadRequest(bufio.NewReader(c)); err != nil {
			return
		}
		close(entered)
		_, _ = io.Copy(io.Discard, c)
		close(closed)
	}()
	node := domain.Node{Protocol: domain.ProtocolHTTP, Server: "proxy.node.test", Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port())}
	node.LogicalID = domain.ComputeConnectionLogicalID(node.Protocol, node.Server, node.Port, nil, node.Credentials)
	s, err := l.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		conn, err := s.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
		if conn != nil {
			conn.Close()
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("pending dial not reached")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled dial succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not unblock parent")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("cancel did not close real pending proxy socket")
	}
	g.cmd.Stderr.(*workerDiagnostics).allowKill()
	if err = g.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-g.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("crash not reaped")
	}
	if _, err = g.Acquire(); err == nil {
		t.Fatal("crashed worker admitted run")
	}
}
func TestDoHBridgeRejectsOversizedMalformedRedirect(t *testing.T) {
	var redirects atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer other.Close()
	for _, mode := range []string{"oversized", "malformed", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				switch mode {
				case "oversized":
					w.Header().Set("Content-Type", "application/dns-message")
					w.(http.Flusher).Flush()
					_, _ = io.WriteString(w, strings.Repeat("x", 131072))
				case "malformed":
					_, _ = io.WriteString(w, "not a DNS packet with synthetic-secret")
				case "redirect":
					http.Redirect(w, r, other.URL, 302)
				}
			}))
			defer server.Close()
			f := &dnsFixture{url: server.URL + "/dns-query", ap: netip.MustParseAddrPort(server.Listener.Addr().String())}
			g := launch(t, f, 1)
			l, err := g.Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			node, _ := httpNode(t)
			s, err := l.OpenSession(context.Background(), node)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			conn, err := s.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
			if conn != nil {
				conn.Close()
			}
			if err == nil || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("unsafe result %v", err)
			}
			if hits.Load() == 0 {
				t.Fatal("negative test did not reach the real DoH response")
			}
			if _, state := g.Status(); state != "ready" {
				t.Fatalf("malformed DNS killed worker: %s", state)
			}
		})
	}
	if redirects.Load() != 0 {
		t.Fatal("DoH redirect escaped endpoint")
	}
}
