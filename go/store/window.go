package store

import (
	"fmt"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// SignatureWindow is how far a user signature's time may lie from its record's
// recorded, earlier or later.
const SignatureWindow = 5 * time.Minute

// Timely holds sig's time within SignatureWindow of recorded: SignatureStale
// when it is farther, and nil at the window itself. A signature with no valid
// time is SignatureInvalid, as signing.VerifyUser refuses it, and a record
// without a valid recorded is InvalidContent.
func Timely(sig *v1.Signature, recorded *timestamppb.Timestamp) error {
	if err := sig.GetTime().CheckValid(); err != nil {
		return Errf(SignatureInvalid, "Timely", err)
	}
	if err := recorded.CheckValid(); err != nil {
		return Errf(InvalidContent, "Timely", fmt.Errorf("recorded: %w", err))
	}
	d := sig.GetTime().AsTime().Sub(recorded.AsTime())
	if d.Abs() > SignatureWindow {
		return Errf(SignatureStale, "Timely", fmt.Errorf("signed %s from recorded", d))
	}
	return nil
}
