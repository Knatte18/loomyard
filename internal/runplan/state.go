// state.go holds the run-plan state the run's state file embeds:
// the plan fingerprint, the plan file hashes, the overview frame hash, the recorded partition and the batch records.
// It also holds the state-mutation lease, and the card ids and hashes a batch record keeps.

package runplan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// stateMutateLockName names the exclusive lease that serializes the state file's read-modify-write sequences.
// The lease covers one scratch directory.
// The state file's own .lock guards only the individual read or write.
// Without this lease, two concurrent verb invocations each load, mutate and save their own copy,
// and the last save erases the other's mutation.
// The lease lives in the never-tracked scratch directory.
const stateMutateLockName = "mutate.lock"

// AcquireStateMutation acquires scratchDir's exclusive state-mutation lease, blocking until it is free.
// Every holder's critical section is bounded, so the wait is short and never a deadlock risk.
// Callers hold the lease across their whole load-mutate-save sequence.
// A caller that spawns a strand under the lease holds it through that strand's startup window.
// Shuttle returns a *Run handle only past the provider's startup gates, which shuttle.startup_timeout_s bounds.
// A concurrent verb blocks on the lease for that time rather than failing.
// An unbounded or poll-length wait never runs under the lease.
// Release the lease as soon as the save lands.
func AcquireStateMutation(scratchDir string) (*lock.FileLock, error) {
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		return nil, fmt.Errorf("runplan: create scratch dir %s: %w", scratchDir, err)
	}
	l, err := lock.AcquireWriteLock(filepath.Join(scratchDir, stateMutateLockName))
	if err != nil {
		return nil, fmt.Errorf("runplan: acquire state-mutation lease in %s: %w", scratchDir, err)
	}
	return l, nil
}

// State is the run-plan part of the durable run state.
// The run's state type embeds it, so its keys sit beside the run's own in one JSON object.
type State struct {
	// PlanFingerprint is the plan-identity hash recorded at first init.
	// Run entry recomputes it and compares it against this value.
	// A mismatch means the on-disk plan went stale across a crash or resume boundary.
	PlanFingerprint string `json:"planFingerprint"`
	// PlanFileHashes is the hex SHA-256 of every plan file the fingerprint covers, keyed by file name.
	// These hashes tell which plan files an edit touched, the overview included.
	// A state written before this field existed leaves it empty.
	PlanFileHashes map[string]string `json:"planFileHashes,omitempty"`
	// PlanOverviewFrameHash is the hex SHA-256 of the overview without its Card Index section.
	// planparser.OverviewWithoutCardIndex produces that frame, and the hash is recorded wherever PlanFileHashes is.
	// An overview whose frame still equals this hash changed in its Card Index only.
	PlanOverviewFrameHash string `json:"planOverviewFrameHash,omitempty"`
	// Partition is the run's batches in execution order, recorded at first init.
	// Every entry into the run reads it, and only a first init or a re-partition replaces it.
	// A state written before this field existed loads with it nil.
	Partition []PartitionBatch `json:"partition,omitempty"`
	// Batches holds every batch's persisted record, keyed by batch number.
	Batches map[int]*BatchState `json:"batches"`
}

// PartitionBatch is one recorded batch of a run's partition:
// the NN-<slug> ids of its cards in card order, the profile that formed it, and its estimate.
// Breakdown keeps the estimate's components.
// A finished run can then be fitted against the peak context its batches measured.
type PartitionBatch struct {
	Cards     []string           `json:"cards"`
	Profile   string             `json:"profile,omitempty"`
	Estimate  float64            `json:"estimate,omitempty"`
	Breakdown *batcher.Breakdown `json:"breakdown,omitempty"`
}

// AuditWarning is one recorded warning: the finding's identity, its class, and the detail line.
type AuditWarning struct {
	// Identity is the finding's ledger identity.
	Identity string `json:"identity"`
	// Class is the finding's class name.
	Class string `json:"class"`
	// Detail is the human-readable detail.
	Detail string `json:"detail"`
}

// BatchState is one batch's own persisted run record.
type BatchState struct {
	// Slug is the batch's <batch-slug> segment.
	Slug string `json:"slug"`
	// Cards is the batch's card set as begun: one NN-<slug> entry per card, in the batch's card order.
	// A record written before the field existed has none.
	// Such a record reads as the single card NN-<Slug> that the identity batcher produced.
	Cards []string `json:"cards,omitempty"`
	// CardHashes is the hex SHA-256 of each card file's bytes at begin, keyed by the same NN-<slug> id Cards holds.
	// A begun card whose body changed while its file name stayed is told apart by it.
	// A record written before the field existed has none, and only its ids compare.
	CardHashes map[string]string `json:"cardHashes,omitempty"`
	// StartSHA is the repo HEAD immediately before this batch's first attempt started.
	// It is the durable base-commit record that a resume, an operator diagnosis and the post-batch delta read.
	// A later attempt keeps it, so the SHA always names the whole batch's base commit.
	// It never names a point partway through the batch's own committed work.
	StartSHA string `json:"startSha"`
	// Kind is how this batch's attempt ran; "strand" is a cold strand of the batch's own.
	Kind string `json:"kind"`
	// SpawnedAt is the RFC3339 UTC timestamp at which this batch's attempt was spawned.
	SpawnedAt string `json:"spawnedAt"`
	// BegunAt is the RFC3339 UTC timestamp at which the batch's first attempt started.
	// Every record that replaces the batch's carries it, so it times the whole batch, its retries included.
	// A record written before the field existed has none, and its SpawnedAt stands in.
	BegunAt string `json:"begunAt,omitempty"`
	// EndedAt is the RFC3339 UTC timestamp at which the batch last reached a terminal classification.
	// It is empty while the batch is not terminal, and in a record written before the field existed.
	EndedAt string `json:"endedAt,omitempty"`
	// Terminal reports whether this batch has reached a terminal classification.
	Terminal bool `json:"terminal"`
	// Status is the batch's terminal status once Terminal is true.
	// It is empty while the batch is in flight.
	// It is "waiting" while the batch waits on a step or an answer only the run's parent can give.
	Status string `json:"status"`
	// Digest is the distilled digest persisted at terminal classification.
	// It is the carry-forward home: the next batch's prompt renders it,
	// and a crash-resumed run rebuilds its progress context from it.
	// The report is never re-distilled against a HEAD that has since moved.
	Digest *Digest `json:"digest,omitempty"`
	// EarlierSignatureChanges is every signature change the batch's earlier attempts reported, one per target.
	// Those attempts' commits stand, so a fresh attempt carries them.
	// The batch's digest lists them beside its own.
	EarlierSignatureChanges []ReportSignatureChange `json:"earlierSignatureChanges,omitempty"`
	// CardSHAs is the ordered per-card commit SHA trail for this batch.
	// The resume trail and the verify gate's card-hint trail both use it.
	CardSHAs []string `json:"cardShas,omitempty"`
	// AuditWarnings is every warning recorded against this batch, each added once per finding identity.
	AuditWarnings []AuditWarning `json:"auditWarnings,omitempty"`
	// LaterTargetsReturned is set once the post-batch checks have handed the batch back to its attempt.
	// The batch was handed back because a later card names a symbol the batch removed.
	// A later record of the same batch then records it without handing it back again.
	LaterTargetsReturned bool `json:"laterTargetsReturned,omitempty"`
}

// MarkTerminal records the batch terminal with status, ended at now.
func (b *BatchState) MarkTerminal(status string, now time.Time) {
	b.Terminal = true
	b.Status = status
	b.EndedAt = now.UTC().Format(time.RFC3339)
}

// WaitsOnParent reports whether b is an in-flight batch waiting on a step or an answer only the run's parent can give.
// A nil b waits on nothing.
func (b *BatchState) WaitsOnParent() bool {
	return b != nil && !b.Terminal && b.Status == DigestStatusWaiting
}

// CardID returns the NN-<slug> id of c.
func CardID(c planparser.Card) string {
	return fmt.Sprintf("%02d-%s", c.Number, c.Slug)
}

// BatchIdentity returns the number and slug that identify b: a batch takes both from its first card.
// So a batch is named by its first card's number.
func BatchIdentity(b batcher.Batch) (number int, slug string) {
	if len(b.Cards) == 0 {
		return 0, ""
	}
	return b.Cards[0].Number, b.Cards[0].Slug
}

// BatchCardIDs returns one NN-<slug> entry per card of b, in the batch's card order.
func BatchCardIDs(b batcher.Batch) []string {
	ids := make([]string, 0, len(b.Cards))
	for _, c := range b.Cards {
		ids = append(ids, CardID(c))
	}
	return ids
}

// BatchCardHashes returns the hex SHA-256 of each card file of b, keyed by the card's NN-<slug> id.
// A card's file is read from planDir under the file name its SourcePath carries, else NN-<slug>.md.
func BatchCardHashes(b batcher.Batch, planDir string) (map[string]string, error) {
	return CardHashesFrom(b, func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(planDir, name)) })
}

// CardHashesFrom hashes the card files of b, reading each through read, which returns the plan file called name.
func CardHashesFrom(b batcher.Batch, read func(name string) ([]byte, error)) (map[string]string, error) {
	hashes := make(map[string]string, len(b.Cards))
	for _, c := range b.Cards {
		id := CardID(c)
		name := id + ".md"
		if c.SourcePath != "" {
			name = filepath.Base(c.SourcePath)
		}
		data, err := read(name)
		if err != nil {
			return nil, fmt.Errorf("runplan: read card file %s: %w", name, err)
		}
		sum := sha256.Sum256(data)
		hashes[id] = hex.EncodeToString(sum[:])
	}
	return hashes, nil
}

// RecordPartition writes the batches' card ids, profiles, estimates and estimate breakdowns into st.Partition.
// It replaces any partition st held.
func RecordPartition(st *State, batches []batcher.Batch) {
	partition := make([]PartitionBatch, len(batches))
	for i, b := range batches {
		partition[i] = PartitionBatch{Cards: BatchCardIDs(b), Profile: b.Profile, Estimate: b.Estimate, Breakdown: b.Breakdown}
	}
	st.Partition = partition
}
