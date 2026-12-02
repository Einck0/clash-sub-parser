package iprisk

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// CredentialResolver resolves opaque credentials only for an installed adapter.
// Credentials are transient input, never provider settings or observation data.
type CredentialResolver interface {
	Resolve(context.Context, string) ([]byte, error)
}

// FileCredentials maps one exact secret reference to one deployment-owned file.
// It does not interpret paths in references or support Vault/network resolution.
type FileCredentials struct {
	Reference string
	Path      string
}

func (f FileCredentials) Resolve(ctx context.Context, reference string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u, parseErr := url.Parse(f.Reference)
	if parseErr != nil || u.Scheme != "secret" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || reference != f.Reference || !filepath.IsAbs(f.Path) {
		return nil, errRiskCredentialsUnavailable
	}
	// Path components must not redirect this exact deployment mapping. Pin
	// without opening for I/O: even a special file cannot trigger a device
	// open or block waiting for a FIFO writer.
	fd, err := unix.Openat2(unix.AT_FDCWD, f.Path, &unix.OpenHow{
		Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, errRiskCredentialsUnavailable
	}
	pin := os.NewFile(uintptr(fd), f.Path)
	defer pin.Close()
	return readPinnedCredential(ctx, pin)
}

var errRiskCredentialsUnavailable = errors.New("risk_credentials_unavailable")

func readPinnedCredential(ctx context.Context, pin *os.File) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before, err := pin.Stat()
	if err != nil || !privateRegular(before) {
		return nil, errRiskCredentialsUnavailable
	}
	// Reopen the pinned private regular inode, never the mutable name.
	file, err := os.OpenFile("/proc/self/fd/"+strconv.FormatUint(uint64(pin.Fd()), 10), os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, errRiskCredentialsUnavailable
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !privateRegular(after) || !os.SameFile(before, after) {
		return nil, errRiskCredentialsUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(file, 16*1024+1))
	if err != nil || len(data) == 0 || len(data) > 16*1024 {
		clear(data)
		return nil, errRiskCredentialsUnavailable
	}
	// Reject rotation, unlink or a permission change during resolution. This
	// name lookup is only a final check: it is never used to open for reading.
	current, err := os.Lstat(pin.Name())
	if err != nil || !privateRegular(current) || !os.SameFile(before, current) {
		clear(data)
		return nil, errRiskCredentialsUnavailable
	}
	if err := ctx.Err(); err != nil {
		clear(data)
		return nil, err
	}
	return data, nil
}

func privateRegular(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0
}
