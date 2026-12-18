// Package shedtransient translates a lower-level package's own failure classification into shedengine's transient mark.
// It is the one place that does so.
// shedengine imports none of the packages whose failures it translates, and none of them marks a transient class itself.
// The producer boundary and the bootstrap boundary share this single mapping.
// The producer boundary is the classifier shedbuild.NewShed tells a Shed.
// The bootstrap boundary is the PreStep hooks.
//
// A spawn the host refused for EAGAIN is a host-resources failure.
// So is an agent death that follows such a refusal in the same process within two minutes.
// The refusal is read from proc's spawn-refusal record.
// A death with no refusal in that window stays a hard failure.
//
// Some failures are read from the named error their own package raises, never from the error's text.
// They are a never-ready agent start, a lost strand, a fixer whose spawn failed and a refused board claim push.
// A board write whose push a held board lock deferred past its retries is read the same way.
// An agent's death or run end in an API-error stall is read the same way.
//
// Import allowlist: stdlib, shedengine, shuttleengine, websterengine, boardengine, gitexec, githubclient and proc.
// Nothing else is imported; seam_enforcement_test.go enforces the list.
package shedtransient
