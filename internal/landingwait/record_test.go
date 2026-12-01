// record_test.go covers the landing wait record's writer and parser over files in a temporary directory.

package landingwait_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/landingwait"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAppend verifies each wait lands after the ones before it, in a record Append creates when it is absent,
// and that a key the record's type does not declare survives the rewrite.
func TestAppend(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	path := filepath.Join(t.TempDir(), "records", landingwait.FileName)
	start := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	batch := landingwait.Wait{Kind: landingwait.KindBatch, From: start, To: start.Add(2 * time.Minute)}
	lockWait := landingwait.Wait{Kind: landingwait.KindParentLock, From: start.Add(2 * time.Minute), To: start.Add(5 * time.Minute)}

	if err := landingwait.Append(path, batch); err != nil {
		t.Fatalf("Append(batch) = %v; want nil", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) = %v; want nil", path, err)
	}
	withUnknown := strings.Replace(string(data), "{", `{"newer":"kept",`, 1)
	if err := os.WriteFile(path, []byte(withUnknown), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
	if err := landingwait.Append(path, lockWait); err != nil {
		t.Fatalf("Append(lockWait) = %v; want nil", err)
	}

	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) = %v; want nil", path, err)
	}
	got, err := landingwait.Parse(data)
	if err != nil {
		t.Fatalf("Parse() = %v; want nil", err)
	}
	if want := []landingwait.Wait{batch, lockWait}; !reflect.DeepEqual(got.Waits, want) {
		t.Errorf("Parse().Waits = %+v; want %+v", got.Waits, want)
	}
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil || keys["newer"] != "kept" {
		t.Errorf("record = %s, decode error %v; want the unknown key newer kept as kept", data, err)
	}
}

// TestParse verifies a record with an unknown key decodes and one that is not JSON is an error.
func TestParse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		data    string
		want    []landingwait.Wait
		wantErr bool
	}{
		{
			name: "UnknownKeyIsDropped",
			data: `{"waits":[{"kind":"lock_queue","from":"2026-12-01T15:00:00Z","to":"2026-12-01T15:00:30Z","host":"x"}],"newer":1}`,
			want: []landingwait.Wait{{
				Kind: landingwait.KindLockQueue,
				From: time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC),
				To:   time.Date(2026, 12, 1, 15, 0, 30, 0, time.UTC),
			}},
		},
		{name: "NotJSONIsAnError", data: "{", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := landingwait.Parse([]byte(tt.data))
			if (err != nil) != tt.wantErr || !reflect.DeepEqual(got.Waits, tt.want) {
				t.Errorf("Parse(%s) = %+v, %v; want %+v, error %t", tt.data, got.Waits, err, tt.want, tt.wantErr)
			}
		})
	}
}
