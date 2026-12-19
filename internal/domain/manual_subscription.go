package domain

import (
	"fmt"
	"net/netip"
	"strings"
	"unicode"
)

// ManualHTTPNode is a write-only input. It must never appear in a response or audit.
type ManualHTTPNode struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type ManualSubscriptionCommand struct {
	Name         string           `json:"name"`
	Enabled      bool             `json:"enabled"`
	Nodes        []ManualHTTPNode `json:"nodes"`
	RequestKey   string           `json:"-"`
	RequestID    string           `json:"-"`
	ActorKind    ActorKind        `json:"-"`
	ActorSubject string           `json:"-"`
}

type ManualSubscriptionResult struct {
	ID            string                 `json:"id"`
	SourceKind    SubscriptionSourceKind `json:"source_kind"`
	ImportedCount int                    `json:"imported_count"`
}

// Only fixed messages, field names and a one-based row number cross the error boundary.
func ManualInputError(row int, field, reason string) error {
	e := NewValidationError("invalid_manual_subscription", reason)
	if row > 0 {
		e.Field = fmt.Sprintf("nodes.%d.%s", row, field)
	} else {
		e.Field = field
	}
	return e
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

func validManualHost(host string) bool {
	if host == "" || strings.TrimSpace(host) != host || strings.ContainsAny(host, "/\\@?#[]%") || strings.ContainsFunc(host, unicode.IsSpace) || hasControl(host) {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func (c *ManualSubscriptionCommand) Validate() error {
	if c.ActorKind != ActorKindAdmin || strings.TrimSpace(c.ActorSubject) == "" || hasControl(c.ActorSubject) {
		return NewSecurityError("manual_import_forbidden", "A valid management identity is required for manual import")
	}
	if strings.TrimSpace(c.Name) == "" || hasControl(c.Name) {
		return ManualInputError(0, "name", "A subscription name without control characters is required")
	}
	c.Name = strings.TrimSpace(c.Name)
	if len(c.Nodes) == 0 {
		return ManualInputError(0, "nodes", "At least one HTTP node is required")
	}
	seen := make(map[string]bool, len(c.Nodes))
	for i := range c.Nodes {
		n := &c.Nodes[i]
		row := i + 1
		if strings.TrimSpace(n.Name) == "" || hasControl(n.Name) {
			return ManualInputError(row, "name", "A node name without control characters is required")
		}
		n.Name = strings.TrimSpace(n.Name)
		if !validManualHost(n.Server) {
			return ManualInputError(row, "server", "A single host or IP address without URL or authentication is required")
		}
		n.Server = strings.ToLower(n.Server)
		if ip, err := netip.ParseAddr(n.Server); err == nil {
			n.Server = ip.String()
		}
		if n.Port < 1 || n.Port > 65535 {
			return ManualInputError(row, "port", "Port must be an integer between 1 and 65535")
		}
		if hasControl(n.Username) || strings.TrimSpace(n.Username) != n.Username {
			return ManualInputError(row, "username", "Username must not contain control characters or surrounding whitespace")
		}
		if hasControl(n.Password) || strings.TrimSpace(n.Password) != n.Password {
			return ManualInputError(row, "password", "Password must not contain control characters or surrounding whitespace")
		}
		if (n.Username == "") != (n.Password == "") {
			return ManualInputError(row, "username", "Username and password must be provided together")
		}
		id := ComputeConnectionLogicalID(ProtocolHTTP, n.Server, n.Port, map[string]string{"network": "tcp"}, InboundProtocolCredential{Username: n.Username, Password: n.Password})
		if seen[id] {
			return ManualInputError(row, "server", "Duplicate HTTP connection in this batch")
		}
		seen[id] = true
	}
	if c.RequestKey == "" || len(c.RequestKey) > 256 || hasControl(c.RequestKey) || strings.TrimSpace(c.RequestKey) != c.RequestKey {
		return ManualInputError(0, "idempotency_key", "A valid Idempotency-Key is required")
	}
	return nil
}
