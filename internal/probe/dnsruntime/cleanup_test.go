package dnsruntime

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestWorkerSessionCleanupOutlivesControlAdmissionBudget(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
	a, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	nodeA, _ := httpNode(t)
	nodeB := nodeA
	nodeB.Credentials.Username = "other-lease-fixture"
	nodeB.LogicalID = domain.ComputeConnectionLogicalID(nodeB.Protocol, nodeB.Server, nodeB.Port, nodeB.Credentials.Transport, nodeB.Credentials)
	makeBarrier := func(id string) *replyBarrier {
		return &replyBarrier{nodeID: id, entered: make(chan struct{}), release: make(chan struct{}), lateClose: make(chan string, 1)}
	}
	aReply := makeBarrier(nodeA.LogicalID)
	aReply.Conn = g.control
	bReply := makeBarrier(nodeB.LogicalID)
	bReply.Conn = aReply
	g.control = bReply
	defer aReply.unblock()
	defer bReply.unblock()
	// Only the first B Open is held; later replenishment uses a distinct identity.
	refill := nodeB
	refill.Credentials.Username = "refill-fixture"
	refill.LogicalID = domain.ComputeConnectionLogicalID(refill.Protocol, refill.Server, refill.Port, refill.Credentials.Transport, refill.Credentials)
	aResult := make(chan error, 1)
	go func() {
		s, err := a.OpenSession(context.Background(), nodeA)
		if s != nil {
			s.Close()
		}
		aResult <- err
	}()
	select {
	case <-aReply.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("A Open not sent")
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	// Hold only the parent registration decision, so A receives success after
	// its lease closed while B can acquire the shared control lock first.
	a.mu.Lock()
	registrationHeld := true
	defer func() {
		if registrationHeld {
			a.mu.Unlock()
		}
	}()
	aReply.unblock()
	type opened struct {
		s   *Session
		err error
	}
	bResult := make(chan opened, 1)
	go func() { s, err := b.OpenSession(context.Background(), nodeB); bResult <- opened{s, err} }()
	select {
	case <-bReply.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("B did not hold the control exchange")
	}
	a.mu.Unlock()
	registrationHeld = false
	// No cleanup handle is returned on this late-admission error, so Open
	// itself must retain its caller until the compensating Close completes.
	// Exceed the old 3s Close admission budget inside the 20s exchange bound.
	select {
	case err := <-aResult:
		t.Fatalf("late Open returned before cleanup could run: %v", err)
	case <-time.After(3200 * time.Millisecond):
	}
	if len(g.sessionSlots) != 2 {
		t.Fatalf("cleanup ownership released before reply: slots=%d", len(g.sessionSlots))
	}
	select {
	case <-aReply.lateClose:
		t.Fatal("close bypassed the held control exchange")
	default:
	}
	bReply.unblock()
	var existing *Session
	select {
	case r := <-bResult:
		if r.err != nil {
			t.Fatal(r.err)
		}
		existing = r.s
	case <-time.After(3 * time.Second):
		t.Fatal("B Open did not finish")
	}
	select {
	case <-aReply.lateClose:
	case <-time.After(3 * time.Second):
		t.Fatal("late A Close was abandoned")
	}
	select {
	case err := <-aResult:
		if err == nil || err.Error() != "lease_closed" {
			t.Fatalf("late Open result %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late Open did not join its acknowledged cleanup")
	}
	if len(g.sessionSlots) != 1 {
		t.Fatalf("late Open returned before releasing owned slot: %d", len(g.sessionSlots))
	}
	// Fill all remaining child admission slots. This proves A was actually
	// deleted in the child, not merely dequeued locally or recorded as sent.
	for i := 1; i < maxSessions; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := b.OpenSession(ctx, refill)
		cancel()
		if err != nil {
			t.Fatalf("child slot %d not returned after late close: %v", i, err)
		}
	}
	if len(g.sessionSlots) != maxSessions {
		t.Fatal("ownership slots do not match live sessions")
	}
	// Normal Session.Close must use the same durable cleanup mechanism. Keep the
	// lock unavailable for >3s again, require prompt Close, then verify its ACK
	// releases capacity and a real replacement session is admitted by the child.
	select {
	case g.controlLock <- struct{}{}:
	case <-time.After(3 * time.Second):
		t.Fatal("control lock did not become idle")
	}
	lockHeld := true
	defer func() {
		if lockHeld {
			<-g.controlLock
		}
	}()
	closed := make(chan struct{})
	go func() { existing.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Session.Close blocked behind another lease")
	}
	<-time.After(3200 * time.Millisecond)
	select {
	case <-existing.closeDone:
		t.Fatal("session cleanup finished without consuming Close reply")
	default:
	}
	if len(g.sessionSlots) != maxSessions {
		t.Fatal("normal Close lost its owned slot while queued")
	}
	<-g.controlLock
	lockHeld = false
	select {
	case <-existing.closeDone:
	case <-time.After(5 * time.Second):
		t.Fatal("normal Close was abandoned after admission delay")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	replacement, err := b.OpenSession(ctx, refill)
	if err != nil {
		t.Fatalf("normal Close did not return child slot: %v", err)
	}
	getThrough(t, replacement)
	if _, state := g.Status(); state != "ready" {
		t.Fatalf("cleanup killed shared generation: %s", state)
	}
}
