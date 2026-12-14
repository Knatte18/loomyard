// probe.go declares the "probe" subcommand: the check that this binary parses source on the machine it runs on.

package quarrycli

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/planglyph"
)

// probeSource is the Go file the probe parses.
// Its file name does not end in .go, so the package does not compile it.
//
//go:embed probesource.txt
var probeSource []byte

// probeSignatures is the table of contents probeSource declares, in source order.
var probeSignatures = []string{
	`const Greeting = "hello"`,
	"type Greeter struct",
	"func NewGreeter(name string) Greeter",
	"func (g Greeter) Greet() string",
}

// newProbeCmd returns the "probe" subcommand.
// It declines the stencil seed pass, so a binary probed from inside a hub writes nothing to the board.
func newProbeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   lymrelease.ProbeVerb,
		Short: "check that this binary parses source and print its commit",
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Long: `probe parses a Go source file the binary carries and compares the result with the
table of contents that file declares. It prints the build's commit on a match and
exits non-zero otherwise. It needs no git repository.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runProbe(cmd.OutOrStdout()))
			return nil
		},
	}
}

// runProbe parses the carried source, writes the answer envelope to out and returns the exit code.
func runProbe(out io.Writer) int {
	if err := checkProbeParse(); err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, map[string]any{lymrelease.ProbeCommitKey: buildvcs.Running().Revision})
}

// checkProbeParse writes the carried source to a temporary directory and parses it there.
// It returns an error unless the parse yields the table of contents the source declares.
func checkProbeParse() error {
	dir, err := lymtemp.MkdirTemp("quarry-probe-*")
	if err != nil {
		return fmt.Errorf("probe: create temporary directory: %w", err)
	}
	defer os.RemoveAll(dir)

	// The parse gives a Go file at the root of its tree no symbols, so the source sits one directory down.
	const name = "probe/probe.go"
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("probe: create source directory: %w", err)
	}
	if err := os.WriteFile(path, probeSource, 0o600); err != nil {
		return fmt.Errorf("probe: write source: %w", err)
	}
	answer, err := planglyph.TOC(dir, name)
	if err != nil {
		return fmt.Errorf("probe: parse source: %w", err)
	}

	var signatures []string
	for _, file := range answer.Files {
		if file.Error != "" || file.Lossy {
			return fmt.Errorf("probe: the parse of the source is incomplete: %q", file.Error)
		}
		if file.Symbols != nil {
			for _, symbol := range *file.Symbols {
				signatures = append(signatures, symbol.Signature)
			}
		}
	}
	if !slices.Equal(signatures, probeSignatures) {
		return fmt.Errorf("probe: the parse yields %q, want %q", signatures, probeSignatures)
	}
	return nil
}
