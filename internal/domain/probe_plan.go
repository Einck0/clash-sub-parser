package domain

// ProbeExecutionKinds expands a validated request into the work performed for
// each admitted node. The fresh baseline is shared by all requested kinds in
// this run; saved health never replaces it. Request fingerprints use the
// original kinds, not this derived plan.
func ProbeExecutionKinds(requested []ProbeKind) []ProbeKind {
	kinds := []ProbeKind{ProbeKindBaseline}
	seen := map[ProbeKind]bool{ProbeKindBaseline: true}
	for _, kind := range requested {
		if kind.IsValid() && !seen[kind] {
			kinds = append(kinds, kind)
			seen[kind] = true
		}
	}
	return kinds
}
