// bodyfile.go supplies an upsert's "body" from a file or stdin, so a long markdown body needs no JSON escaping.

package boardcli

import (
	"fmt"
	"io"
	"os"

	"github.com/Knatte18/loomyard/internal/output"
)

// stdinPath is the --body-file and --record-file value that reads stdin.
// It is also the payload argument spelling, and at most one of the three may name stdin.
const stdinPath = "-"

// applyUpsertBodyFile returns fields with "body" read as applyBodyFile reads it, or unchanged when bodyFile is empty.
// A nil fields is replaced by a new map when bodyFile names a file.
// It refuses a call whose recordFile and either bodyFile or payloadArg are "-", before it reads anything.
func applyUpsertBodyFile(fields map[string]any, bodyFile, recordFile, payloadArg string, stdin io.Reader) (map[string]any, error) {
	if recordFile == stdinPath && (bodyFile == stdinPath || payloadArg == stdinPath) {
		return nil, fmt.Errorf("only one of the payload, --body-file and --record-file can read stdin; " +
			"nothing was written; way forward: pass the others as an argument or a file")
	}
	if bodyFile == "" {
		return fields, nil
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return fields, applyBodyFile(fields, bodyFile, payloadArg, stdin)
}

// applyBodyFile sets fields["body"] from the file named by bodyFile, or from stdin when bodyFile is "-".
// payloadArg is the raw payload argument, and stdin cannot supply both it and the body.
// The payload must leave "body" out.
// The file must not hold a CLI error envelope line outside a closed fenced code block,
// since a failed verb's captured output leaves one where the body belongs.
// A fence indented four or more spaces, or by a tab, opens no block.
func applyBodyFile(fields map[string]any, bodyFile, payloadArg string, stdin io.Reader) error {
	if bodyFile == stdinPath && payloadArg == stdinPath {
		return fmt.Errorf(`stdin cannot supply both the payload and the body: pass the payload as an argument, or give --body-file a path`)
	}
	if _, has := fields["body"]; has {
		return fmt.Errorf(`"body" is given both in the payload and by --body-file %s: drop "body" from the payload, or drop the flag`, bodyFile)
	}
	var data []byte
	var err error
	if bodyFile == stdinPath {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(bodyFile)
	}
	if err != nil {
		return fmt.Errorf("read --body-file %s: %w", bodyFile, err)
	}
	if envelope, isEnvelope := output.ErrorEnvelopeLine(string(data)); isEnvelope {
		return fmt.Errorf("--body-file %s holds a CLI error envelope, %s, where the body's text belongs: "+
			"the verb whose output fed the file failed, so fix that verb's call and write the file again", bodyFile, envelope)
	}
	fields["body"] = string(data)
	return nil
}
