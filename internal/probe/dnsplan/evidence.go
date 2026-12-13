package dnsplan

import "clash-sub-parser/internal/domain"

// Evidence exposes only a safe plan projection. It cannot claim runtime Ready:
// that state requires a matching actual generation from the application owner.
func (p Plan) Evidence(draft bool) domain.ProbeDNSStatus {
	state := p.Status.State
	if state == "ready" {
		state = "not_started"
	} else if len(p.Status.Diagnostics) > 0 {
		onlyEnvironment := true
		for _, d := range p.Status.Diagnostics {
			if d.Code != "missing_system_dns" && d.Code != "missing_system_hosts_snapshot" {
				onlyEnvironment = false
			}
		}
		if onlyEnvironment {
			state = "unavailable"
		}
	}
	result := domain.ProbeDNSStatus{State: state, Source: p.Status.Source, SettingsRevision: p.Status.Revision, NodeSource: p.Status.NodeSource, BootstrapSource: p.Status.BootstrapSource, Diagnostics: []domain.ProbeDNSDiagnostic{}, ActiveFields: append([]string{}, p.Status.ActiveFields...), ExportOnlyFields: append([]string{}, p.Status.ExportOnlyFields...), TargetResolution: "remote_except_l3"}
	if draft {
		result.Source = "draft"
		result.SettingsRevision = 0
	}
	for _, d := range p.Status.Diagnostics {
		result.Diagnostics = append(result.Diagnostics, domain.ProbeDNSDiagnostic{Code: d.Code, Field: diagnosticField(d.Field)})
	}
	return result
}
