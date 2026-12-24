// Package platform provides foundational infrastructure, configuration, and runtime metadata for CSP.
package platform

// Build-time metadata; formal builds inject all three values with the linker.
var (
	// Version identifies the source commit, independent of branch or build run.
	Version = "dev"

	// Commit is the complete git commit SHA injected at build time.
	Commit = "unknown"

	// BuildDate is the source commit's UTC committer timestamp, not build wall time.
	BuildDate = "unknown"
)
