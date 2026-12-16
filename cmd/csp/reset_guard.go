package main

import (
	"context"
	"fmt"
	"os"

	"clash-sub-parser/internal/repository/sqlite"
)

// validateResetApplyPrerequisites is read-only. An offline attestation is
// required in addition to an independently readable, consistent SQLite backup
// of this exact logical snapshot. A header or a confirmation flag alone is not
// a backup. This does not stop a service on the caller's behalf.
func validateResetApplyPrerequisites(ctx context.Context, target, backup string, confirmed, offline bool) error {
	if !confirmed || backup == "" {
		return fmt.Errorf("apply requires backup confirmation AND --backup-file with a consistent SQLite backup")
	}
	if !offline {
		return fmt.Errorf("apply requires --confirm-offline after stopping all database writers and version consumers")
	}
	targetInfo, err := os.Lstat(target)
	if err != nil {
		return fmt.Errorf("cannot inspect reset target: %w", err)
	}
	backupInfo, err := os.Lstat(backup)
	if err != nil {
		return fmt.Errorf("cannot inspect reset backup: %w", err)
	}
	if !targetInfo.Mode().IsRegular() || !backupInfo.Mode().IsRegular() || os.SameFile(targetInfo, backupInfo) {
		return fmt.Errorf("reset target and backup must be distinct regular files, not symlinks or hard links")
	}
	// A backup must stand alone. Outstanding journals also contradict the reset
	// caller's offline declaration; never open the target read/write to repair it.
	for _, path := range []string{target, backup} {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(path + suffix); err == nil {
				return fmt.Errorf("reset requires standalone checkpointed database and backup without sidecars")
			} else if !os.IsNotExist(err) {
				return err
			}
		}
	}
	digests := make([]string, 0, 2)
	for _, path := range []string{target, backup} {
		db, err := sqlite.OpenReadOnly(path)
		if err != nil {
			return fmt.Errorf("cannot inspect SQLite reset backup pair: %w", err)
		}
		var integrity string
		if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&integrity); err != nil || integrity != "ok" {
			db.Close()
			return fmt.Errorf("reset database/backup integrity check failed")
		}
		violations, err := sqlite.NewNodeResetRepository(db).CheckForeignKeyIntegrity(ctx)
		if err != nil || len(violations) > 0 {
			db.Close()
			return fmt.Errorf("reset database/backup foreign key check failed")
		}
		if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
			db.Close()
			return fmt.Errorf("reset database/backup storage contract invalid: %w", err)
		}
		plan, err := sqlite.InspectSubscriptionCompaction(ctx, db)
		closeErr := db.Close()
		if err != nil {
			return fmt.Errorf("cannot fingerprint reset backup snapshot: %w", err)
		}
		if closeErr != nil {
			return closeErr
		}
		digests = append(digests, plan.SnapshotDigest)
	}
	if digests[0] != digests[1] {
		return fmt.Errorf("backup does not match the reset target's logical snapshot")
	}
	return nil
}
