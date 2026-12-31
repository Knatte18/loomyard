// farmsent.go keeps what the farm runs of a gate call were sent of the worktree.
// From that it tells whether a file of the worktree was edited since.

package gatecli

import "github.com/Knatte18/loomyard/internal/gitrepo"

// sentFiles holds the blob name of each file a farm run was sent of the worktree, by slash path.
type sentFiles map[string]string

// heldFile is what the worktree holds at a path; the zero heldFile is no file.
type heldFile struct {
	// content is a regular file's bytes or a symlink's target, and nil for anything else.
	content []byte
	present bool
	// irregular says the path holds something other than a regular file.
	irregular bool
}

// hold reports whether held is what the farm run was sent at the slash path name.
// A path the run was sent no file for holds none.
func (f sentFiles) hold(name string, held heldFile) bool {
	blob, sent := f[name]
	if !sent || !held.present {
		return sent == held.present
	}
	return gitrepo.IsBlob(held.content, blob)
}

// farmSending is what one farm run was sent, with the key of the build it ran first, empty for none.
type farmSending struct {
	buildKey string
	files    sentFiles
}

// farmSendings holds what each farm run of a gate call was sent, in order.
// A file copied back from a farm run since counts as the one sent, so it never reads as an edit.
// The zero value is ready to use.
// It is not safe for concurrent use.
type farmSendings struct {
	all []farmSending
}

// add keeps files as sent to a run with the build of buildKey.
func (s *farmSendings) add(buildKey string, files sentFiles) {
	s.all = append(s.all, farmSending{buildKey: buildKey, files: files})
}

// ofBuild returns what each run with the build of buildKey was sent.
func (s *farmSendings) ofBuild(buildKey string) []sentFiles {
	var files []sentFiles
	for _, sending := range s.all {
		if sending.buildKey == buildKey {
			files = append(files, sending.files)
		}
	}
	return files
}

// replace makes content the file sent at the slash path name in each sending that holds held there.
func (s *farmSendings) replace(name string, held heldFile, content []byte) {
	blob := gitrepo.BlobName(content)
	for _, sending := range s.all {
		if sending.files != nil && sending.files.hold(name, held) {
			sending.files[name] = blob
		}
	}
}

// farmBase is what the tree of a farm run may have started from.
type farmBase struct {
	// files are the sendings the tree may come from: the run's own, or every one with the build it reused.
	files []sentFiles
	// sendings are those of the whole call.
	sendings *farmSendings
}

// displaced reports whether held, which is no regular file, took the place of an entry at the slash path name.
// The entry is a file or a symlink to another target that a sending the tree may come from had.
func (b farmBase) displaced(name string, held heldFile) bool {
	for _, files := range b.files {
		if blob, sent := files[name]; sent && (held.content == nil || !gitrepo.IsBlob(held.content, blob)) {
			return true
		}
	}
	return false
}

// hold reports whether held is what every sending the tree may come from had at the slash path name.
func (b farmBase) hold(name string, held heldFile) bool {
	for _, files := range b.files {
		if !files.hold(name, held) {
			return false
		}
	}
	return true
}
