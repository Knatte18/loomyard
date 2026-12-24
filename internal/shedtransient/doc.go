// Package shedtransient translates a lower-level package's own failure classification into shedengine's transient mark.
// It is the one place that does so.
//
// A spawn the host refused for EAGAIN is a host-resources failure.
// So is an agent death that follows such a refusal in the same process within two minutes.
// A death with no refusal in that window stays a hard failure.
//
// Some failures are recognised by their named error, never by the error's text.
// They are a never-ready agent start, a lost strand and a refused board claim push.
// A board write whose push a held board lock deferred past its retries is recognised the same way.
// An agent's death or run end in an API-error stall is recognised the same way.
//
// Import allowlist: stdlib, shedengine, shuttleengine, boardengine, gitexec, githubclient and proc.
// Nothing else is imported; seam_enforcement_test.go enforces the list.
package shedtransient
