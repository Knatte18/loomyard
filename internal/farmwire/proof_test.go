// proof_test.go covers the proofs and session keys both ends compute.

package farmwire_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fixedToken is the token 00 01 02 ... 1f, and fixedFarm and fixedCaller are challenges of one repeated byte.
// The hex values below were computed from them with openssl.
var (
	fixedToken  = []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31}
	fixedFarm   = bytes.Repeat([]byte{0xaa}, farmwire.ChallengeBytes)
	fixedCaller = bytes.Repeat([]byte{0xbb}, farmwire.ChallengeBytes)
)

func TestProof(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farm, err := farmwire.NewChallenge(bytes.NewReader(fixedFarm))
	if err != nil || !bytes.Equal(farm, fixedFarm) {
		t.Fatalf("NewChallenge() = %x, %v; want the %d bytes of the source", farm, err, farmwire.ChallengeBytes)
	}
	farmProof := farmwire.Proof(fixedToken, farmwire.RoleFarm, fixedFarm, fixedCaller)
	callerProof := farmwire.Proof(fixedToken, farmwire.RoleCaller, fixedFarm, fixedCaller)
	otherToken := bytes.Repeat([]byte{1}, 32)

	if got, want := hex.EncodeToString(farmProof), "86cae6205f3d92c6de293c1067ab73e2aad20d4c0abe6b0de876275aae00d4b7"; got != want {
		t.Errorf("Proof(farm) = %s; want %s", got, want)
	}
	if !bytes.Equal(farmProof, farmwire.Proof(bytes.Clone(fixedToken), farmwire.RoleFarm, fixedFarm, fixedCaller)) {
		t.Error("Proof() differs between two computations over one token and two challenges")
	}
	if bytes.Equal(farmProof, farmwire.Proof(otherToken, farmwire.RoleFarm, fixedFarm, fixedCaller)) {
		t.Error("Proof() under another token equals the proof under the token")
	}
	if bytes.Equal(farmProof, callerProof) {
		t.Error("Proof(farm) = Proof(caller); want a reflected proof to fail")
	}

	toCaller, toFarm := farmwire.SessionKeys(fixedToken, fixedFarm, fixedCaller)
	if got, want := hex.EncodeToString(toCaller), "1e975995087ead8c1c58d376e65e758840a75ca6ecb814dbabc742306de572e9"; got != want {
		t.Errorf("SessionKeys() farm to caller = %s; want %s", got, want)
	}
	if got, want := hex.EncodeToString(toFarm), "47c556068463a57d0a8c117f3d88ba745928e6f550a87ea9f9db9a3702f60d95"; got != want {
		t.Errorf("SessionKeys() caller to farm = %s; want %s", got, want)
	}
	if bytes.Equal(toCaller, toFarm) || bytes.Equal(toCaller, fixedToken) || bytes.Equal(toFarm, fixedToken) {
		t.Error("SessionKeys() = keys equal to each other or to the token")
	}
}
