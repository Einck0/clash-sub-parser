package platform

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/profiles"
	"golang.org/x/net/html"
)

// ScamalyticsPage contains only explicit public-page findings, never page text or IPs.
// NetworkClass and anonymizer traits are independent of the numeric score.
type ScamalyticsPage struct {
	Score            *int
	NetworkClass     domain.NetworkClass
	AnonymizerTraits []domain.AnonymizerTrait
}

// PublicPageError is a fixed, safe reason suitable for attempt evidence.
type PublicPageError struct {
	Verdict domain.ProbeVerdict
	Reason  string
}

func (e *PublicPageError) Error() string { return e.Reason }

// ParseScamalyticsPage reads the visible IP-specific score example and table.
// The source page contains an abbreviated JSON example (including "..."); it is
// not a JSON API. Parse named members, not offsets from an arbitrary line.
func ParseScamalyticsPage(body []byte, exitIP string) (*ScamalyticsPage, error) {
	fail := func(verdict domain.ProbeVerdict, reason string) (*ScamalyticsPage, error) {
		return nil, &PublicPageError{Verdict: verdict, Reason: reason}
	}
	// A scored-looking fragment in a challenge/login page never authorizes scoring.
	eval := profiles.IPRisk().Evaluate(profiles.Result{StatusCode: http.StatusOK, Body: body})
	if eval.Verdict == domain.VerdictRestricted {
		return fail(eval.Verdict, eval.Reason)
	}
	lower := strings.ToLower(string(body))
	for _, marker := range []string{"payment required", "paid subscription required", "purchase required", "access denied", "login required", "sign in to continue", "log in to continue"} {
		if strings.Contains(lower, marker) {
			return fail(domain.VerdictRestricted, "access_restricted")
		}
	}
	for _, marker := range []string{"too many requests", "rate limit exceeded"} {
		if strings.Contains(lower, marker) {
			return fail(domain.VerdictRestricted, "rate_limited")
		}
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return fail(domain.VerdictError, "contract_drift")
	}
	ip := net.ParseIP(strings.TrimSpace(exitIP))
	if ip == nil {
		return fail(domain.VerdictError, "invalid_exit_identity")
	}
	result := &ScamalyticsPage{NetworkClass: domain.NetworkClassUnknown}
	headingMatches, identityConflict := false, false
	fields := make(map[string][]string)
	var scoreBlocks []*html.Node
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "h1":
				title := pageText(n)
				const suffix = " Fraud Risk"
				if len(title) > len(suffix) && strings.EqualFold(title[len(title)-len(suffix):], suffix) {
					if headingIP := net.ParseIP(strings.TrimSpace(title[:len(title)-len(suffix)])); headingIP != nil && headingIP.Equal(ip) {
						headingMatches = true
					}
				}
			case "pre":
				scoreBlocks = append(scoreBlocks, n)
			case "form", "input":
				for _, a := range n.Attr {
					v := strings.ToLower(a.Val)
					if n.Data == "input" && a.Key == "type" && v == "password" {
						identityConflict = true
					}
					if n.Data == "form" && a.Key == "action" {
						for _, gate := range []string{"login", "signin", "sign-in", "checkout", "payment", "subscribe"} {
							if strings.Contains(v, gate) {
								identityConflict = true
							}
						}
					}
				}
			case "tr":
				var cells []*html.Node
				for child := n.FirstChild; child != nil; child = child.NextSibling {
					if child.Type == html.ElementNode && (child.Data == "th" || child.Data == "td") {
						cells = append(cells, child)
					}
				}
				// Section headers and descriptive rows carry no findings.
				if len(cells) == 2 && cells[0].Data == "th" && cells[1].Data == "td" {
					key := strings.ToLower(pageText(cells[0]))
					fields[key] = append(fields[key], strings.ToLower(pageText(cells[1])))
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(doc)
	if identityConflict {
		return fail(domain.VerdictRestricted, "access_restricted")
	}
	if !headingMatches {
		return fail(domain.VerdictError, "contract_drift")
	}
	var scores []*int
	for _, block := range scoreBlocks {
		// The visible API example must refer to this exact page's address. Other
		// examples and snippets cannot certify the score of the requested egress.
		members, ok := scamalyticsMembers(block)
		if !ok {
			if len(members) > 0 {
				// A conflicting/malformed score example cannot be hidden beside
				// another valid example to manufacture one unambiguous score.
				scores = append(scores, nil)
			}
			continue
		}
		rawIP, ok := members["ip"]
		if !ok {
			continue
		}
		var foundIP string
		if json.Unmarshal([]byte(rawIP), &foundIP) != nil || net.ParseIP(foundIP) == nil || !net.ParseIP(foundIP).Equal(ip) {
			return fail(domain.VerdictError, "risk_identity_mismatch")
		}
		if raw, ok := members["score"]; ok {
			value := raw
			if strings.HasPrefix(value, "\"") && json.Unmarshal([]byte(raw), &value) != nil {
				scores = append(scores, nil)
				continue
			}
			if score, valid := ParseScoreInt(value); valid {
				v := score
				scores = append(scores, &v)
			} else {
				scores = append(scores, nil)
			}
		}
	}
	if len(scores) == 1 {
		result.Score = scores[0]
	}
	// Ambiguous repeated fields cannot establish a type. A "No" never implies
	// residential, and absent/unknown flags never become known negative traits.
	unique := func(key string) string {
		values := fields[key]
		if len(values) == 1 {
			return values[0]
		}
		return ""
	}
	switch unique("connection type") {
	case "residential":
		result.NetworkClass = domain.NetworkClassResidential
	case "mobile":
		result.NetworkClass = domain.NetworkClassMobile
	case "business", "corporate":
		result.NetworkClass = domain.NetworkClassBusiness
	case "datacenter":
		result.NetworkClass = domain.NetworkClassDatacenter
	}
	if unique("datacenter") == "yes" {
		// Conflicting explicit network classes stay unknown. The separate Server
		// field is a hosting trait; it does not erase a residential connection.
		if result.NetworkClass == domain.NetworkClassUnknown || result.NetworkClass == domain.NetworkClassDatacenter {
			result.NetworkClass = domain.NetworkClassDatacenter
		} else {
			result.NetworkClass = domain.NetworkClassUnknown
		}
	}
	add := func(trait domain.AnonymizerTrait) { result.AnonymizerTraits = append(result.AnonymizerTraits, trait) }
	if unique("anonymizing vpn") == "yes" {
		add(domain.TraitVPN)
	}
	if unique("tor exit node") == "yes" {
		add(domain.TraitTor)
	}
	if unique("public proxy") == "yes" || unique("web proxy") == "yes" {
		add(domain.TraitProxy)
	}
	if unique("residential proxy") == "yes" {
		add(domain.TraitResidentialProxy)
	}
	if unique("datacenter") == "yes" || unique("server") == "yes" {
		add(domain.TraitHosting)
	}
	if result.Score == nil && result.NetworkClass == domain.NetworkClassUnknown && len(result.AnonymizerTraits) == 0 {
		return fail(domain.VerdictError, "contract_drift")
	}
	return result, nil
}

func pageText(n *html.Node) string {
	var text strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
		}
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return strings.Join(strings.Fields(text.String()), " ")
}

func scamalyticsMembers(n *html.Node) (map[string]string, bool) {
	var text strings.Builder
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	members := make(map[string]string)
	for _, line := range strings.Split(text.String(), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		var name string
		if json.Unmarshal([]byte(key), &name) != nil || (name != "ip" && name != "score") {
			continue
		}
		if _, exists := members[name]; exists {
			return members, false
		}
		value = strings.TrimSpace(value)
		value = strings.TrimSuffix(value, ",")
		if !json.Valid([]byte(value)) {
			return members, false
		}
		members[name] = strings.TrimSpace(value)
	}
	return members, true
}

// PublicPageFailure exposes only typed, fixed parser/provider failures.
func PublicPageFailure(err error) (domain.ProbeVerdict, string, bool) {
	var pageErr *PublicPageError
	if !errors.As(err, &pageErr) {
		return "", "", false
	}
	// Never persist arbitrary adapter text, even if an adapter used this error type.
	switch pageErr.Reason {
	case "access_restricted", "rate_limited":
		return domain.VerdictRestricted, pageErr.Reason, true
	case "contract_drift", "invalid_exit_identity", "risk_identity_mismatch", "request_build_failed", "transport_error", "unexpected_status":
		return domain.VerdictError, pageErr.Reason, true
	default:
		return "", "", false
	}
}
