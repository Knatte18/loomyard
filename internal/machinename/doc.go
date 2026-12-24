// Package machinename provides this machine's name.
// The name is read from the machine file, `machine.json` in the per-user lym config directory, on every call;
// with no such file, or no directory to hold one, it is the hostname cut at its first dot and lowercased.
// The file also holds the machine's random id under `id`, which an empty value reads as unregistered.
// This package writes no file.
// A machine file that cannot be used never falls back to the hostname, so an owner is never judged under a wrong name.
package machinename
