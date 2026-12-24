// builder.go holds the chainable builder of made-up snapshots.

package fabrickit

import (
	"maps"

	"github.com/Knatte18/loomyard/internal/fabriccore"
)

// Builder collects the facts of one snapshot;
// every setter records its value and returns the builder.
type Builder struct {
	snapshot fabriccore.Snapshot
}

// NewSnapshot returns an empty builder.
func NewSnapshot() *Builder {
	return &Builder{}
}

// LocalRef sets one local ref of store.
func (b *Builder) LocalRef(store fabriccore.Store, ref, sha string) *Builder {
	refs := b.snapshot.Stores[store]
	if refs.Local == nil {
		refs.Local = fabriccore.Refs{}
	}
	refs.Local[ref] = sha
	if b.snapshot.Stores == nil {
		b.snapshot.Stores = map[fabriccore.Store]fabriccore.StoreRefs{}
	}
	b.snapshot.Stores[store] = refs
	return b
}

// Anchor sets the anchor marker of the worktree at the path worktree.
func (b *Builder) Anchor(worktree, anchor string) *Builder {
	if b.snapshot.Anchors == nil {
		b.snapshot.Anchors = map[string]string{}
	}
	b.snapshot.Anchors[worktree] = anchor
	return b
}

// Seam sets whether one required seam is supplied.
func (b *Builder) Seam(seam fabriccore.RequiredSeam, supplied bool) *Builder {
	if b.snapshot.Seams == nil {
		b.snapshot.Seams = map[fabriccore.RequiredSeam]bool{}
	}
	b.snapshot.Seams[seam] = supplied
	return b
}

// Build returns the snapshot of what is set so far.
// It shares no map with the builder, so a later setter call never changes it.
func (b *Builder) Build() fabriccore.Snapshot {
	built := b.snapshot
	built.Stores = maps.Clone(built.Stores)
	for store, refs := range built.Stores {
		refs.Local = maps.Clone(refs.Local)
		built.Stores[store] = refs
	}
	built.Anchors = maps.Clone(built.Anchors)
	built.Seams = maps.Clone(built.Seams)
	return built
}
