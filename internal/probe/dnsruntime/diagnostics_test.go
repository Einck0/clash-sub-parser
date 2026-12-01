package dnsruntime

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"
)

const raceFixtureCommand = "__probe-test-race-report"
const exitFixtureCommand = "__probe-test-abnormal-exit"
const diagnosticCaptureLimit = 8 * 1024

// Only tests install this writer. Capture remains bounded; the sentinel is
// scanned throughout the stream, including after capture truncation and across
// Write calls. Tests emit safe verdict codes, never captured worker plaintext.
type workerDiagnostics struct {
	mu           sync.Mutex
	saved        []byte
	tail         []byte
	race         bool
	exited       bool
	exitErr      error
	expectedKill bool
}

func (d *workerDiagnostics) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	signature := []byte("WARNING: DATA RACE")
	n := len(p)
	head := p
	if len(head) > len(signature) {
		head = head[:len(signature)]
	}
	boundary := append(append([]byte(nil), d.tail...), head...)
	if bytes.Contains(p, signature) || bytes.Contains(boundary, signature) {
		d.race = true
	}
	if left := diagnosticCaptureLimit - len(d.saved); left > 0 {
		piece := p
		if len(piece) > left {
			piece = piece[:left]
		}
		d.saved = append(d.saved, piece...)
	}
	if len(p) >= len(signature) {
		d.tail = append(d.tail[:0], p[len(p)-len(signature):]...)
	} else {
		d.tail = append(d.tail, p...)
		if len(d.tail) > len(signature) {
			d.tail = append([]byte(nil), d.tail[len(d.tail)-len(signature):]...)
		}
	}
	return n, nil
}
func (d *workerDiagnostics) exitedWith(err error) {
	d.mu.Lock()
	d.exited = true
	d.exitErr = err
	d.mu.Unlock()
}
func (d *workerDiagnostics) allowKill() { d.mu.Lock(); d.expectedKill = true; d.mu.Unlock() }
func (d *workerDiagnostics) verdict() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.race {
		return "worker_race_detected"
	}
	if !d.exited {
		return "worker_exit_not_observed"
	}
	if d.exitErr == nil {
		return ""
	}
	var exit *exec.ExitError
	if d.expectedKill && errors.As(d.exitErr, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() && status.Signal() == syscall.SIGKILL {
			return ""
		}
	}
	return "worker_exit_unexpected"
}
func (d *workerDiagnostics) exitEvidence() (observed bool, code, signal int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	observed, code = d.exited, -1
	if !observed {
		return
	}
	if d.exitErr == nil {
		code = 0
		return
	}
	var exit *exec.ExitError
	if errors.As(d.exitErr, &exit) {
		code = exit.ExitCode()
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			signal = int(status.Signal())
		}
	}
	return
}
func assertWorkerDiagnostics(t *testing.T, d *workerDiagnostics) {
	t.Helper()
	if code := d.verdict(); code != "" {
		observed, exitCode, signal := d.exitEvidence()
		t.Errorf("%s exit_observed=%t exit_code=%d signal=%d", code, observed, exitCode, signal)
	}
}

func TestWorkerDiagnosticsCaptureBoundAndSplitSentinel(t *testing.T) {
	d := &workerDiagnostics{}
	_, _ = d.Write(bytes.Repeat([]byte("x"), 2*diagnosticCaptureLimit))
	_, _ = d.Write([]byte("WARNING: DATA "))
	_, _ = d.Write([]byte("RACE\n"))
	d.exitedWith(nil)
	if d.verdict() != "worker_race_detected" {
		t.Fatal("split/truncated race report not detected")
	}
	if len(d.saved) > diagnosticCaptureLimit || len(d.tail) > len("WARNING: DATA RACE") {
		t.Fatal("unbounded capture")
	}
	d.allowKill()
	if d.verdict() != "worker_race_detected" {
		t.Fatal("expected crash suppressed race evidence")
	}
}

// This ordinary test must PASS by observing the isolated parent helper FAIL.
// The child emits controlled detector-format output, not a product data race.
// This exercises Start's real writer/Wait path and the same cleanup oracle used
// by every worker integration test, rather than just testing a string matcher.
func TestWorkerDiagnosticsOracle(t *testing.T) {
	for _, tc := range []struct{ mode, code string }{{"race", "worker_race_detected"}, {"exit", "worker_exit_unexpected"}} {
		t.Run(tc.mode, func(t *testing.T) {
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWorkerDiagnosticsParentHelper$", "-test.count=1")
			cmd.Env = []string{"PATH=/usr/bin:/bin", "CSP_DNS_ORACLE_HELPER=" + tc.mode}
			capture := &workerDiagnostics{}
			cmd.Stdout, cmd.Stderr = capture, capture
			err = cmd.Run()
			if ctx.Err() != nil {
				t.Fatal("diagnostic oracle timed out")
			}
			if err == nil {
				t.Fatal("parent incorrectly passed child diagnostic failure")
			}
			if !bytes.Contains(capture.saved, []byte(tc.code)) {
				t.Fatal("parent failed without the expected diagnostic verdict")
			}
			if !bytes.Contains(capture.saved, []byte("exit_observed=true exit_code=66 signal=0")) {
				t.Fatal("parent omitted safe child exit evidence")
			}
		})
	}
}
func TestWorkerDiagnosticsParentHelper(t *testing.T) {
	mode := os.Getenv("CSP_DNS_ORACLE_HELPER")
	if mode == "" {
		t.Skip("isolated oracle helper only")
	}
	command := raceFixtureCommand
	if mode == "exit" {
		command = exitFixtureCommand
	}
	f := startDNS(t, "udp", nil, false)
	g := launchArgs(t, f, 1, []string{command})
	g.Close()
	// launchArgs cleanup must fail this helper from the captured child evidence.
}
