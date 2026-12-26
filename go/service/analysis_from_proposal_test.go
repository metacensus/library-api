package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// TestUpdateAnalysisSpecFromProposal: a revision records the agent proposal it
// applies, and refuses a from_proposal that is not one the update applies.
func TestUpdateAnalysisSpecFromProposal(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{}) // seq 1, a member's
	var proposed v1.AnalysisChatMessage                              // seq 2: the question changes
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{
		Text: "Try this.", Proposal: cv.proposal(1, v1.AnalysisSandbox_StatsPython),
	}), &proposed)
	decode(t, cv.send(spec, "And?", nil), &v1.AnalysisChatMessage{}) // seq 3
	var stale v1.AnalysisChatMessage                                 // seq 4: made at revision 1, so stale once revision 2 exists
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{
		Text: "Or this.", Proposal: cv.proposal(1, v1.AnalysisSandbox_StatsPython), InReplyTo: 3,
	}), &stale)

	post := func(expected, from uint32, mutate func(*v1.AnalysisSpecUpdateRequest)) int {
		content := cv.content()
		content.Sandbox = v1.AnalysisSandbox_StatsPython
		content.Question = proposed.GetProposal().GetQuestion()
		req := &v1.AnalysisSpecUpdateRequest{
			TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), ExpectedRevision: expected, FromProposal: from,
			Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(),
			Plan: content.GetPlan(), Sandbox: content.GetSandbox(),
		}
		if mutate != nil {
			mutate(req)
		}
		rec := cv.member.do("POST", "/topic/"+cv.topicID+"/analysis-spec/"+spec.GetId(), req)
		if rec.Code == http.StatusOK {
			return 0
		}
		if rec.Code == http.StatusUnprocessableEntity && errorCode(t, rec) != "invalid_content" {
			t.Errorf("422 code = %q, want invalid_content", errorCode(t, rec))
		}
		return rec.Code
	}

	for _, tt := range []struct {
		name        string
		from        uint32
		mutate      func(*v1.AnalysisSpecUpdateRequest)
		wantRefusal int
	}{
		{"error - a message that is a member's", 1, nil, http.StatusUnprocessableEntity},
		{"error - a message the spec does not hold", 99, nil, http.StatusUnprocessableEntity},
		{"error - an update of a part the proposal leaves alone", 2, func(r *v1.AnalysisSpecUpdateRequest) {
			r.Plan = append(r.Plan, &v1.AnalysisStep{Step: "s2", Call: "heterogeneity"})
		}, http.StatusUnprocessableEntity},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := post(1, tt.from, tt.mutate); got != tt.wantRefusal {
				t.Errorf("update = %d, want %d", got, tt.wantRefusal)
			}
		})
	}

	if got := post(1, proposed.GetSeq(), nil); got != 0 {
		t.Fatalf("an update applying the proposal = %d, want 200", got)
	}
	var got v1.AnalysisSpec
	decode(t, cv.member.do("GET", "/topic/"+cv.topicID+"/analysis-spec/"+spec.GetId(), nil), &got)
	if got.GetRevision() != 2 || got.GetFromProposal() != 2 {
		t.Errorf("latest = revision %d from_proposal %d, want 2 and 2", got.GetRevision(), got.GetFromProposal())
	}

	// Revision 2 now exists: the proposal at seq 3 was made at revision 1.
	if got := post(2, stale.GetSeq(), nil); got != http.StatusUnprocessableEntity {
		t.Errorf("an update at revision 2 applying a proposal made at revision 1 = %d, want 422", got)
	}
	// A member's own update names none.
	if got := post(2, 0, func(r *v1.AnalysisSpecUpdateRequest) { r.Question = "Another question?" }); got != 0 {
		t.Fatalf("a member's own update = %d, want 200", got)
	}
	decode(t, cv.member.do("GET", "/topic/"+cv.topicID+"/analysis-spec/"+spec.GetId(), nil), &got)
	if got.GetRevision() != 3 || got.GetFromProposal() != 0 {
		t.Errorf("latest = revision %d from_proposal %d, want 3 and 0", got.GetRevision(), got.GetFromProposal())
	}
}

// TestUpdateAnalysisSpecAppliesAProposalInPart: an update may apply a subset
// of a proposal's parts, never another key of a part the proposal changed, and
// a message with no proposal names none.
func TestUpdateAnalysisSpecAppliesAProposalInPart(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
	var plain v1.AnalysisChatMessage // seq 2: an agent message with no proposal
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{Text: "Because."}), &plain)
	proposal := cv.proposal(1, v1.AnalysisSandbox_StatsPython) // changes the question
	proposal.Plan = append(proposal.Plan, &v1.AnalysisStep{Step: "s2", Call: "heterogeneity"})
	decode(t, cv.send(spec, "And?", nil), &v1.AnalysisChatMessage{}) // seq 3
	var proposed v1.AnalysisChatMessage                              // seq 4: changes the question and adds step s2
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: proposal, InReplyTo: 3}), &proposed)

	post := func(from uint32, step string) int {
		content := cv.content()
		content.Sandbox = v1.AnalysisSandbox_StatsPython
		content.Plan = append(content.Plan, &v1.AnalysisStep{Step: step, Call: "heterogeneity"})
		req := &v1.AnalysisSpecUpdateRequest{
			TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), ExpectedRevision: 1, FromProposal: from,
			Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(),
			Plan: content.GetPlan(), Sandbox: content.GetSandbox(),
		}
		return cv.member.do("POST", "/topic/"+cv.topicID+"/analysis-spec/"+spec.GetId(), req).Code
	}
	if got := post(plain.GetSeq(), "s2"); got != http.StatusUnprocessableEntity {
		t.Errorf("an agent message with no proposal = %d, want 422", got)
	}
	if got := post(proposed.GetSeq(), "s3"); got != http.StatusUnprocessableEntity {
		t.Errorf("another key of a part the proposal changed = %d, want 422", got)
	}
	// Only the plan changes: the question, which the proposal also changes, is left.
	if got := post(proposed.GetSeq(), "s2"); got != http.StatusOK {
		t.Errorf("a subset of the proposal's parts = %d, want 200", got)
	}
}

// TestUpdateAnalysisSpecHoldsTheProposalsValues: an update naming a proposal
// holds the proposal's value, change kind included, for every part it changes;
// a member edits what they applied in an update of their own.
func TestUpdateAnalysisSpecHoldsTheProposalsValues(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
	proposal := cv.proposal(1, v1.AnalysisSandbox_StatsPython)              // changes the question
	proposal.Plan = []*v1.AnalysisStep{{Step: "s2", Call: "heterogeneity"}} // removes s1, adds s2
	var proposed v1.AnalysisChatMessage
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: proposal}), &proposed)

	post := func(from uint32, expected uint32, mutate func(*v1.AnalysisSpecUpdateRequest)) *httptest.ResponseRecorder {
		content := cv.content()
		content.Sandbox = v1.AnalysisSandbox_StatsPython
		req := &v1.AnalysisSpecUpdateRequest{
			TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), ExpectedRevision: expected, FromProposal: from,
			Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(),
			Plan: content.GetPlan(), Sandbox: content.GetSandbox(),
		}
		mutate(req)
		return cv.member.do("POST", "/topic/"+cv.topicID+"/analysis-spec/"+spec.GetId(), req)
	}
	refused := func(name string, mutate func(*v1.AnalysisSpecUpdateRequest)) {
		t.Helper()
		rec := post(proposed.GetSeq(), 1, mutate)
		if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
			t.Errorf("%s = %d %q, want 422 invalid_content", name, rec.Code, errorCode(t, rec))
		}
	}
	refused("a proposed part set to another value", func(r *v1.AnalysisSpecUpdateRequest) { r.Question = "Another question?" })
	refused("a step the proposal removes, edited", func(r *v1.AnalysisSpecUpdateRequest) {
		r.Question = proposal.GetQuestion()
		r.Plan = []*v1.AnalysisStep{{Step: "s1", Call: "heterogeneity"}}
	})

	// A subset of the proposal, at its values.
	if rec := post(proposed.GetSeq(), 1, func(r *v1.AnalysisSpecUpdateRequest) { r.Question = proposal.GetQuestion() }); rec.Code != http.StatusOK {
		t.Fatalf("a subset at the proposal's values = %d, want 200", rec.Code)
	}
	// The member's edit of what they applied names no proposal.
	if rec := post(0, 2, func(r *v1.AnalysisSpecUpdateRequest) { r.Question = "My own wording?" }); rec.Code != http.StatusOK {
		t.Fatalf("a member's follow-up edit = %d, want 200", rec.Code)
	}
}
