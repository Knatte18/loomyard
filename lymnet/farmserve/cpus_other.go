// cpus_other.go names no CPUs, since a farm serves on Linux alone.

//go:build !linux

package farmserve

import "github.com/Knatte18/lymnet/farmwire"

// currentCPUs returns the zero CPUs.
func currentCPUs() farmwire.CPUs { return farmwire.CPUs{} }
