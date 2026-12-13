package domain

// ProbeDNSStatus is configuration/runtime evidence, never the saved client DNS
// document. A successful save or syntax check does not imply a ready generation.
// Tokens and field paths must come from fixed implementation allowlists.
type ProbeDNSStatus struct {
	State            string               `json:"state"`
	Source           string               `json:"source"`
	SettingsRevision int64                `json:"settings_revision"`
	Generation       *string              `json:"generation"`
	NodeSource       string               `json:"node_source"`
	BootstrapSource  string               `json:"bootstrap_source"`
	Diagnostics      []ProbeDNSDiagnostic `json:"diagnostics"`
	ActiveFields     []string             `json:"active_fields"`
	ExportOnlyFields []string             `json:"export_only_fields"`
	TargetResolution string               `json:"target_resolution"`
}
type ProbeDNSDiagnostic struct {
	Code  string `json:"code"`
	Field string `json:"field"`
}
