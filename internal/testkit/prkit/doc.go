// Package prkit is a scripted fake of pullrequest.API, for tests that drive GitHub through one stub.
// Each method has one scripted answer list and one recorded call list, safe for concurrent use.
// It asserts nothing.
//
// It also seeds a run's pull-request record through the record's own writer,
// so a test barred from importing that writer still reads real records.
package prkit
