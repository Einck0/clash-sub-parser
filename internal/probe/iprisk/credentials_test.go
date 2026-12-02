package iprisk

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestFileCredentialsExactPrivateMapping(t *testing.T) {
	const secret = "opaque-controlled-secret-5ab"
	for _, scenario := range []string{"private", "wrong_reference", "vault_reference", "missing", "public", "symlink", "parent_symlink", "fifo", "empty", "oversize", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credential")
			contents := secret
			if scenario == "empty" {
				contents = ""
			}
			if scenario == "oversize" {
				contents = strings.Repeat("x", 16*1024+1)
			}
			if scenario == "fifo" {
				if err := unix.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			} else if scenario != "missing" {
				if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "public" {
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "symlink" {
				target := path
				path += "-link"
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "parent_symlink" {
				dir := filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(filepath.Dir(path), dir); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(dir, "credential")
			}
			resolver := FileCredentials{Reference: "secret://controlled/risk", Path: path}
			reference := resolver.Reference
			if scenario == "wrong_reference" {
				reference = "secret://controlled/other"
			}
			if scenario == "vault_reference" {
				resolver.Reference = "vault://controlled/risk"
				reference = resolver.Reference
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "cancelled" {
				cancel()
			}
			data, err := resolver.Resolve(ctx, reference)
			if scenario == "private" {
				if err != nil || string(data) != secret {
					t.Fatalf("private mapping failed: %v", err)
				}
			} else if err == nil || len(data) != 0 {
				t.Fatal("unsafe mapping resolved")
			}
			if err != nil && (strings.Contains(err.Error(), path) || strings.Contains(err.Error(), secret)) {
				t.Fatal("resolver error leaked deployment input")
			}
		})
	}
}

func TestCredentialRotationDuringResolution(t *testing.T) {
	for _, replacement := range []string{"regular", "fifo", "symlink", "cancelled"} {
		t.Run(replacement, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "current")
			if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
				t.Fatal(err)
			}
			pin, err := os.OpenFile(path, unix.O_PATH|unix.O_NOFOLLOW, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer pin.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if replacement == "cancelled" {
				cancel()
			} else {
				next := filepath.Join(dir, "next")
				switch replacement {
				case "regular":
					err = os.WriteFile(next, []byte("second"), 0600)
				case "fifo":
					err = unix.Mkfifo(next, 0600)
				case "symlink":
					err = os.Symlink(path+"-pinned", next)
					if err == nil {
						err = os.Link(path, path+"-pinned")
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(next, path); err != nil {
					t.Fatal(err)
				}
			}
			if data, err := readPinnedCredential(ctx, pin); err == nil || len(data) != 0 {
				t.Fatal("rotated or cancelled credential returned from in-flight resolution")
			}
		})
	}
}

func TestProbeInputDoesNotSerializeTransientInputs(t *testing.T) {
	input := ProbeInput{IP: "198.51.100.9", Credential: []byte("controlled-credential")}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), input.IP) || strings.Contains(string(encoded), "controlled-credential") || strings.Contains(string(encoded), "Credential") {
		t.Fatalf("transient input serialized: %s", encoded)
	}
}
