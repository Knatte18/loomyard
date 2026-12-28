// prrework.go holds the seam that archives the run record beside a retired plan.

package loomshed

// reworkPriorRunRecord names the subdirectory of a plan archive that holds the archived run record.
const reworkPriorRunRecord = "weaver"

// PRReworkDeps carries the seam that archives the run record.
type PRReworkDeps struct {
	// ArchiveRunRecord moves the durable run record into dest, so the next run starts fresh.
	ArchiveRunRecord func(dest string) error
}
