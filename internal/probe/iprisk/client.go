package iprisk

import (
	"errors"
	"io"
	"net/http"
)

var ErrResponseTooLarge = errors.New("risk response exceeds application limit")

// BoundedClient preserves the node transport and its existing byte recorder.
// The additional limit is per response, not supplier request/account allowance.
func BoundedClient(client *http.Client, maxBytes int64) *http.Client {
	copy := *client
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	copy.Transport = &limitedTransport{base: base, maxBytes: maxBytes}
	return &copy
}

type limitedTransport struct {
	base     http.RoundTripper
	maxBytes int64
}

func (t *limitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, err
	}
	if resp == nil || resp.Body == nil {
		return nil, errors.New("risk transport returned no response body")
	}
	resp.Body = &limitedBody{ReadCloser: resp.Body, remaining: t.maxBytes}
	return resp, nil
}

type limitedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.remaining < 0 {
		return 0, ErrResponseTooLarge
	}
	if b.remaining < int64(len(p)) {
		p = p[:b.remaining+1]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	if b.remaining < 0 {
		// The single lookahead byte detects overflow; it is not adapter input.
		return n - 1, ErrResponseTooLarge
	}
	return n, err
}
