// release_test.go tests the serial rule and the release directory's writer and readers.

package lymrelease_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNextSerial(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		now   time.Time
		floor uint64
		want  uint64
	}{
		{"ClockBehindFloor", time.Unix(0, 100), 500, 501},
		{"ClockPastFloor", time.Unix(0, 900), 500, 900},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := lymrelease.NextSerial(tt.now, tt.floor); got != tt.want {
				t.Errorf("NextSerial(%d, %d) = %d; want %d", tt.now.UnixNano(), tt.floor, got, tt.want)
			}
		})
	}
}

func TestWriteRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	if _, found, err := lymrelease.ReleaseSerial(dir); found || err != nil {
		t.Errorf("ReleaseSerial(empty) = found %v, %v; want false, nil", found, err)
	}

	first := lymrelease.Signed{Manifest: []byte(`{"serial":1}`), Signature: []byte("one")}
	if err := lymrelease.WriteRelease(dir, first, strings.NewReader("tar")); err != nil {
		t.Fatal(err)
	}
	got, found, err := lymrelease.ReadRelease(dir)
	if err != nil || !found || !reflect.DeepEqual(got, first) {
		t.Errorf("ReadRelease() = %+v, %v, %v; want %+v", got, found, err, first)
	}

	broken := errors.New("tar read failed")
	second := lymrelease.Signed{Manifest: []byte(`{"serial":2}`), Signature: bytes.Repeat([]byte("2"), 3)}
	if err := lymrelease.WriteRelease(dir, second, iotest.ErrReader(broken)); !errors.Is(err, broken) {
		t.Fatalf("WriteRelease(failing tar) = %v; want %v", err, broken)
	}
	if _, found, err := lymrelease.ReadRelease(dir); found || err != nil {
		t.Errorf("ReadRelease() after failed write = found %v, %v; want false, nil", found, err)
	}
	if serial, found, err := lymrelease.ReleaseSerial(dir); serial != 2 || !found || err != nil {
		t.Errorf("ReleaseSerial() after failed write = %d, %v, %v; want 2, true, nil", serial, found, err)
	}
}
