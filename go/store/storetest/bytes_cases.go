package storetest

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"

	"github.com/metacensus/library-api/go/store"
)

var putBytesCases = []storeCase{
	{
		name:    "holds the body under its sha256",
		promise: "PutBytes holds body under sha256.",
		given:   []step{bodyDrafted},
		call:    putBody,
		then:    []step{bodyReadsBack},
	},
	{
		name:    "puts bytes already held",
		promise: "putting bytes already held succeeds and changes nothing.",
		given:   []step{bodyHeld},
		call:    putBody,
		then:    []step{bodyReadsBack},
	},
}

var getBytesCases = []storeCase{
	{
		name:    "returns the body as put",
		promise: "GetBytes returns the bytes held under sha256.",
		given:   []step{bodyHeld},
		call:    getBody,
		then:    []step{gotBody},
	},
	{
		name:    "nothing held under the sha256",
		promise: "NotFound if absent.",
		given:   []step{bodyDrafted},
		call:    getBody,
		want:    store.NotFound,
	},
}

// bodyDrafted is a body unique to this process, with a byte of every value,
// and its address.
func bodyDrafted(sc *scene) {
	sc.body = []byte(rand.Text())
	for i := range 256 {
		sc.body = append(sc.body, byte(i))
	}
	sum := sha256.Sum256(sc.body)
	sc.sha256 = hex.EncodeToString(sum[:])
}

func bodyHeld(sc *scene) {
	bodyDrafted(sc)
	sc.must(putBody(sc), "put the body")
}

func putBody(sc *scene) error { return sc.b.PutBytes(sc.ctx, sc.sha256, bytes.Clone(sc.body)) }

func getBody(sc *scene) (err error) {
	sc.gotBytes, err = sc.b.GetBytes(sc.ctx, sc.sha256)
	return err
}

func gotBody(sc *scene) {
	sc.t.Helper()
	if !bytes.Equal(sc.gotBytes, sc.body) {
		sc.t.Fatalf("read back %d other bytes, want the %d put\n  promise: %s", len(sc.gotBytes), len(sc.body), sc.c.promise)
	}
}

func bodyReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getBody(sc), "read the body back")
	gotBody(sc)
}
