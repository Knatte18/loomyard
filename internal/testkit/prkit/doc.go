// Package prkit is a scripted fake of pullrequest.API, shared by tests that drive GitHub through one stub.
// Each method has one scripted answer list and one recorded call list, guarded by a mutex.
// It asserts nothing.
//
// It also seeds a run's pull-request record through the record's own writer,
// so the tests of a package barred from importing that writer still read real records.
package prkit
