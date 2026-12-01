package probe

// Expose only the persistence boundary to external-package tests. Production
// constructors and admission cannot bypass deployment readiness.
var PersistObservationForTest = (*DefaultRunner).persistObservation
var ExecutionFailureReasonForTest = executionFailureReason
