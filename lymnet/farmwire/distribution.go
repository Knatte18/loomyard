// distribution.go names a toolchain distribution by the content of the stream it travels as.

package farmwire

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

// digestPattern matches what DistributionDigest returns.
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// VersionOnly returns the toolchain without its digest, as a caller names one it only knows the version of.
func (t Toolchain) VersionOnly() Toolchain {
	return Toolchain{Language: t.Language, Version: t.Version}
}

// ValidDigest reports whether digest is spelled as a distribution's digest is.
func ValidDigest(digest string) bool {
	return digestPattern.MatchString(digest)
}

// digestSeparator stands between the version and the digest in the name of a kept distribution's directory.
// No toolchain version holds it.
const digestSeparator = "@"

// DirName returns the name of the directory that keeps the toolchain's distribution.
// It is the version alone for a toolchain with no digest.
func (t Toolchain) DirName() string {
	if t.Digest == "" {
		return t.Version
	}
	return t.Version + digestSeparator + t.Digest
}

// ToolchainOfDir returns the toolchain of language whose distribution a directory named name keeps.
// It reports false for a name whose digest is not spelled as one.
func ToolchainOfDir(language Language, name string) (Toolchain, bool) {
	version, digest, digested := strings.Cut(name, digestSeparator)
	return Toolchain{Language: language, Version: version, Digest: digest}, !digested || ValidDigest(digest)
}

// DistributionDigest returns the digest of the toolchain distribution that stream, a tar stream, carries.
// It covers each entry's path, its type, whether its owner may execute it, and its content, in the stream's order.
// Times and owners play no part.
// It reads stream to its end.
func DistributionDigest(stream io.Reader) (string, error) {
	sum := sha256.New()
	archive := tar.NewReader(stream)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("farmwire: read a toolchain distribution: %w", err)
		}
		fmt.Fprintf(sum, "%q %q %t %q %d\n", path.Clean(header.Name), header.Typeflag, header.Mode&0o100 != 0, header.Linkname, header.Size)
		if _, err := io.Copy(sum, archive); err != nil {
			return "", fmt.Errorf("farmwire: read a toolchain distribution: %w", err)
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return "", fmt.Errorf("farmwire: read a toolchain distribution to its end: %w", err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
