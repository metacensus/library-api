package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) GetApprovedRun(ctx context.Context, req *v1.ApprovedRunGetRequest) (*v1.ApprovedRun, error) {
	rs, _, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	approved, err := rs.GetApprovedRun(ctx, req.GetTopicId(), req.GetRunId(), req.GetRevision())
	if err != nil {
		return nil, mapErr(err)
	}
	return approved, nil
}

func (h *Handlers) UpdateApprovedRun(ctx context.Context, req *v1.ApprovedRunUpdateRequest) (*v1.ApprovedRun, error) {
	rs, caller, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	if err := removalsShaped(req.GetRemoved()); err != nil {
		return nil, runInvalid(err)
	}
	run, err := rs.GetRun(ctx, req.GetTopicId(), req.GetRunId())
	if err != nil {
		return nil, mapErr(err)
	}
	if run.GetSeal() == nil {
		return nil, incomplete("the run is not complete")
	}
	// A stale writer is told so before any removal is read against a version
	// it has not seen.
	latest, err := rs.GetApprovedRun(ctx, req.GetTopicId(), req.GetRunId(), 0)
	if err != nil {
		return nil, mapErr(err)
	}
	if req.GetExpectedRevision() != latest.GetRevision() {
		return nil, mapErr(store.StaleRevision)
	}
	for _, r := range req.GetRemoved() {
		if slices.ContainsFunc(latest.GetRemoved(), func(held *v1.ApprovedRun_Removal) bool { return proto.Equal(held, r) }) {
			continue
		}
		if confirmedBy(r) != caller {
			return nil, runInvalid(fmt.Errorf("the removal of paper %s is not confirmed by the caller", r.GetPaperId()))
		}
	}
	for _, r := range req.GetRemoved() {
		if !extracted(run, r.GetPaperId()) {
			return nil, invalidContent(fmt.Sprintf("the run did not extract paper %s", r.GetPaperId()))
		}
	}
	// Last before the save, so the read nearest the write is the seal's, and
	// a fault in the request is answered before one no request can mend.
	if rerr := h.sealVerifies(ctx, rs, run); rerr != nil {
		return nil, rerr
	}
	record := &v1.ApprovedRun{
		Recorded: timestamppb.New(h.now()),
		TopicId:  req.GetTopicId(),
		RunId:    req.GetRunId(),
		UserId:   caller,
		Removed:  req.GetRemoved(),
	}
	if err := rs.UpdateApprovedRun(ctx, record, req.GetExpectedRevision()); err != nil {
		if store.KindOf(err) == store.Incomplete {
			return nil, incomplete("the run is not complete")
		}
		return nil, mapErr(err)
	}
	return record, nil
}

// sealVerifies is the 422 `invalid_content` for a run whose seal does not
// verify: the comparison CompleteRun makes, over the records the run holds
// now, and the seal's signature under the key ListInstitutionKeys serves that
// it names.
func (h *Handlers) sealVerifies(ctx context.Context, rs store.Runs, run *v1.Run) *server.Error {
	const refused = "the run's seal does not verify: "
	results, err := rs.ListResults(ctx, run.GetTopicId(), run.GetId(), "")
	if err != nil {
		return mapErr(err)
	}
	vocabularies, err := rs.ListVocabularies(ctx, run.GetTopicId(), run.GetId(), "")
	if err != nil {
		return mapErr(err)
	}
	sets, err := rs.ListReviewSets(ctx, run.GetTopicId(), run.GetId(), "")
	if err != nil {
		return mapErr(err)
	}
	seal := run.GetSeal()
	if err := store.CheckSeal(seal, run, results, vocabularies, sets); err != nil {
		if store.KindOf(err) != store.InvalidContent {
			return mapErr(err)
		}
		return invalidContent(refused + strings.TrimPrefix(err.Error(), store.InvalidContent.Error()+": "))
	}
	keyID := seal.GetInstitutionalSignature().GetKeyId()
	if keyID == "" {
		return invalidContent(refused + "its signature names no key")
	}
	i := slices.IndexFunc(h.institutionKeys.GetItems(), func(k *v1.InstitutionKey) bool { return k.GetKeyId() == keyID })
	if i < 0 {
		return invalidContent(refused + fmt.Sprintf("its key %s is not one the service serves", keyID))
	}
	pub, err := signing.EnrolledKey(h.institutionKeys.GetItems()[i].GetPublicKey(), keyID)
	if err != nil {
		return mapErr(err)
	}
	if err := signing.VerifyUser(pub, seal.GetContent(), seal.GetInterpretation(), seal.GetInstitutionalSignature(), signing.SealPolicy()); err != nil {
		return invalidContent(refused + fmt.Sprintf("its signature does not verify under key %s: %v", keyID, err))
	}
	return nil
}

// removalsShaped is an error for removals no approved version can hold: a
// paper twice, a removal without its reason, or acts other than a Confirmed
// act, or a Produced act and then a Confirmed one, the Confirmed act's
// producer a user and no run, and the Produced act's the same user and no
// run.
func removalsShaped(removed []*v1.ApprovedRun_Removal) error {
	papers := map[string]bool{}
	for _, r := range removed {
		switch {
		case papers[r.GetPaperId()]:
			return fmt.Errorf("paper %s is listed twice", r.GetPaperId())
		case strings.TrimSpace(r.GetWhy()) == "":
			return fmt.Errorf("the removal of paper %s gives no reason", r.GetPaperId())
		}
		papers[r.GetPaperId()] = true
		if err := removalActsShaped(r.GetPaperId(), r.GetActs()); err != nil {
			return err
		}
	}
	return nil
}

func removalActsShaped(paperID string, acts []*v1.Provenance) error {
	var kinds []v1.Provenance_Act
	for _, a := range acts {
		kinds = append(kinds, a.GetAct())
	}
	if !slices.Equal(kinds, []v1.Provenance_Act{v1.Provenance_Confirmed}) &&
		!slices.Equal(kinds, []v1.Provenance_Act{v1.Provenance_Produced, v1.Provenance_Confirmed}) {
		return fmt.Errorf("the acts of paper %s's removal are not Confirmed, or Produced and then Confirmed", paperID)
	}
	confirmed := acts[len(acts)-1].GetProducer()
	if confirmed.GetUserId() == "" || confirmed.GetRunId() != "" {
		return errors.New("a removal's Confirmed act is by a user, and names no run")
	}
	if len(acts) == 2 {
		if p := acts[0].GetProducer(); p.GetUserId() != confirmed.GetUserId() || p.GetRunId() != "" {
			return errors.New("a removal's Produced act is for the user who confirms it, and names no run")
		}
	}
	return nil
}

// confirmedBy is the user whose Confirmed act, the last, closes the removal's
// acts.
func confirmedBy(r *v1.ApprovedRun_Removal) string {
	return r.GetActs()[len(r.GetActs())-1].GetProducer().GetUserId()
}
