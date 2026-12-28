package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMaintainInventoryRejectsRemovedFlagsBeforeDatabaseEffects(t *testing.T) {
	for _, args := range [][]string{
		{"--operation", "publish", "--delete-rule-id", "legacy-rule"},
		{"--delete-rule-id", "legacy-rule"},
		{"--delete-rule-id", "first", "--delete-rule-id", "second"},
	} {
		t.Run(filepath.Base(args[0])+"_"+args[len(args)-1], func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "must-not-be-created.sqlite")
			argv := append([]string{"maintain-inventory", "--db", dbPath}, args...)
			var stdout, stderr bytes.Buffer
			if code := run(argv, &stdout, &stderr); code != 2 {
				t.Fatalf("removed flag should be rejected as usage error (code 2), got %d; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rejected argument had database side effects: stat err=%v", err)
			}
		})
	}
}
