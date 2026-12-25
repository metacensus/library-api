package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListRuns(ctx context.Context, req *v1.RunListRequest) (*v1.RunList, error) {
	rs, _, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListRuns(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.RunList{Items: items}, nil
}

func (h *Handlers) GetRun(ctx context.Context, req *v1.RunGetRequest) (*v1.Run, error) {
	_, run, rerr := h.heldRun(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	return run, nil
}

func (h *Handlers) CreateRun(ctx context.Context, req *v1.RunCreateRequest) (*v1.Run, error) {
	rs, caller, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	record := &v1.Run{
		Id:       store.NewID(store.RunID),
		Recorded: timestamppb.New(h.now()),
		TopicId:  req.GetTopicId(),
		UserId:   caller,
		Name:     req.GetName(),
		Engine:   req.GetEngine(),
		Roles:    req.GetRoles(),
		Papers:   req.GetPapers(),
		Pins:     req.GetPins(),
		Frames:   req.GetFrames(),
	}
	if err := runShaped(record); err != nil {
		return nil, runInvalid(err)
	}
	if cerr := h.papersAreTheTopics(ctx, record); cerr != nil {
		return nil, cerr
	}
	if err := rs.CreateRun(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListResults(ctx context.Context, req *v1.ResultListRequest) (*v1.ResultList, error) {
	rs, _, rerr := h.heldRun(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListResultSummaries(ctx, req.GetTopicId(), req.GetRunId(), req.GetPaperId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.ResultList{Items: items}, nil
}

func (h *Handlers) GetResult(ctx context.Context, req *v1.ResultGetRequest) (*v1.Result, error) {
	rs, _, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	r, err := rs.GetResult(ctx, req.GetTopicId(), req.GetRunId(), req.GetResultId())
	if err != nil {
		return nil, mapErr(err)
	}
	return r, nil
}

func (h *Handlers) CreateResult(ctx context.Context, req *v1.ResultCreateRequest) (*v1.Result, error) {
	rs, run, rerr := h.recorder(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	record := &v1.Result{
		Id:            store.NewID(store.ResultID),
		Recorded:      timestamppb.New(h.now()),
		TopicId:       req.GetTopicId(),
		RunId:         req.GetRunId(),
		PaperId:       req.GetPaperId(),
		SchemaVersion: req.GetSchemaVersion(),
		Evidence:      req.GetEvidence(),
		Rows:          req.GetRows(),
	}
	if err := resultShaped(record); err != nil {
		return nil, runInvalid(err)
	}
	held, err := rs.ListResults(ctx, req.GetTopicId(), req.GetRunId(), "")
	if err != nil {
		return nil, mapErr(err)
	}
	if slices.ContainsFunc(held, func(r *v1.Result) bool { return r.GetPaperId() == record.GetPaperId() }) {
		return nil, mapErr(store.AlreadyExists)
	}
	if err := resultFits(run, held, record); err != nil {
		var invalid shapeError
		if errors.As(err, &invalid) {
			return nil, runInvalid(err)
		}
		return nil, invalidContent(err.Error())
	}
	if err := rs.CreateResult(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListVocabularies(ctx context.Context, req *v1.VocabularyListRequest) (*v1.VocabularyList, error) {
	rs, _, rerr := h.heldRun(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListVocabularies(ctx, req.GetTopicId(), req.GetRunId(), req.GetName())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.VocabularyList{Items: items}, nil
}

func (h *Handlers) CreateVocabulary(ctx context.Context, req *v1.VocabularyCreateRequest) (*v1.Vocabulary, error) {
	rs, run, rerr := h.recorder(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	record := &v1.Vocabulary{
		Id:        store.NewID(store.VocabularyID),
		Recorded:  timestamppb.New(h.now()),
		TopicId:   req.GetTopicId(),
		RunId:     req.GetRunId(),
		Name:      req.GetName(),
		Version:   req.GetVersion(),
		Sha256:    req.GetSha256(),
		Closed:    req.GetClosed(),
		Authority: req.GetAuthority(),
		Entries:   req.GetEntries(),
		Retired:   req.GetRetired(),
	}
	if err := vocabularyShaped(record); err != nil {
		return nil, runInvalid(err)
	}
	if !slices.Contains(vocabulariesNamed(run.GetFrames()...), record.GetName()) {
		return nil, invalidContent("no frame of the run names the vocabulary")
	}
	if err := rs.CreateVocabulary(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListReviewSets(ctx context.Context, req *v1.ReviewSetListRequest) (*v1.ReviewSetList, error) {
	rs, _, rerr := h.heldRun(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListReviewSets(ctx, req.GetTopicId(), req.GetRunId(), req.GetPaperId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.ReviewSetList{Items: items}, nil
}

func (h *Handlers) CreateReviewSet(ctx context.Context, req *v1.ReviewSetCreateRequest) (*v1.ReviewSet, error) {
	rs, run, rerr := h.recorder(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	record := &v1.ReviewSet{
		Id:          store.NewID(store.ReviewSetID),
		Recorded:    timestamppb.New(h.now()),
		TopicId:     req.GetTopicId(),
		RunId:       req.GetRunId(),
		PaperId:     req.GetPaperId(),
		ReviewItems: req.GetReviewItems(),
	}
	seen := map[string]bool{}
	for _, item := range record.GetReviewItems() {
		switch {
		case seen[item.GetKey()]:
			return nil, runInvalid(fmt.Errorf("review item %s is given twice", item.GetKey()))
		case item.GetKind() == "":
			return nil, runInvalid(fmt.Errorf("review item %s has no kind", item.GetKey()))
		case record.GetPaperId() == "" && len(item.GetEvidenceKeys()) > 0:
			return nil, runInvalid(fmt.Errorf("review item %s of the run-wide set shows evidence", item.GetKey()))
		}
		seen[item.GetKey()] = true
	}
	results, err := rs.ListResults(ctx, req.GetTopicId(), req.GetRunId(), "")
	if err != nil {
		return nil, mapErr(err)
	}
	sets, err := rs.ListReviewSets(ctx, req.GetTopicId(), req.GetRunId(), "")
	if err != nil {
		return nil, mapErr(err)
	}
	if slices.ContainsFunc(sets, func(s *v1.ReviewSet) bool { return s.GetPaperId() == record.GetPaperId() }) {
		return nil, mapErr(store.AlreadyExists)
	}
	var vocabularies []*v1.Vocabulary
	if record.GetPaperId() == "" {
		vocabularies, err = rs.ListVocabularies(ctx, req.GetTopicId(), req.GetRunId(), "")
		if err != nil {
			return nil, mapErr(err)
		}
		if err := runIsWhole(run, results, sets, vocabularies); err != nil {
			return nil, incomplete(err.Error())
		}
	}
	if err := setLiesInTheResults(results, sets, record); err != nil {
		return nil, invalidContent(err.Error())
	}
	if record.GetPaperId() == "" {
		// The run-wide set completes the run, and the seal commits to it.
		if h.institution == nil {
			return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "the service holds no institution key to seal the run with"}
		}
		content, err := store.RunSealSet(run, results, vocabularies, append(sets, record))
		if err != nil {
			return nil, mapErr(err)
		}
		seal, err := signing.Seal(h.institution, h.rpID, content, record.GetRecorded().AsTime())
		if err != nil {
			return nil, mapErr(err)
		}
		if err := rs.CompleteRun(ctx, record, seal); err != nil {
			return nil, mapErr(err)
		}
		return record, nil
	}
	if err := rs.CreateReviewSet(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) ListJudgments(ctx context.Context, req *v1.JudgmentListRequest) (*v1.JudgmentList, error) {
	rs, _, rerr := h.heldRun(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListJudgments(ctx, req.GetTopicId(), req.GetRunId(), req.GetUserId(), req.GetItemKey())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.JudgmentList{Items: items}, nil
}

func (h *Handlers) CreateJudgment(ctx context.Context, req *v1.JudgmentCreateRequest) (*v1.Judgment, error) {
	rs, _, rerr := h.heldRun(ctx, req.GetTopicId(), req.GetRunId())
	if rerr != nil {
		return nil, rerr
	}
	caller, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if err := judgmentShaped(req, caller); err != nil {
		return nil, runInvalid(err)
	}
	sets, err := rs.ListReviewSets(ctx, req.GetTopicId(), req.GetRunId(), "")
	if err != nil {
		return nil, mapErr(err)
	}
	var item *v1.ReviewItem
	for _, set := range sets {
		if i := slices.IndexFunc(set.GetReviewItems(), func(it *v1.ReviewItem) bool { return it.GetKey() == req.GetItemKey() }); i >= 0 {
			item = set.GetReviewItems()[i]
			break
		}
	}
	switch {
	case item == nil:
		return nil, invalidContent("no review set of the run holds the item")
	case req.GetActs()[0].GetAct() == v1.Provenance_Corrected && item.GetKind() != "value":
		return nil, invalidContent("only a value item is corrected")
	}
	record := &v1.Judgment{
		Id:            store.NewID(store.JudgmentID),
		Recorded:      timestamppb.New(h.now()),
		TopicId:       req.GetTopicId(),
		RunId:         req.GetRunId(),
		UserId:        caller,
		ItemKey:       req.GetItemKey(),
		ContentSha256: item.GetContentSha256(),
		Acts:          req.GetActs(),
		Corrected:     req.GetCorrected(),
	}
	if err := rs.CreateJudgment(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// runStore is the backend holding runs, or a 501 if none does.
func (h *Handlers) runStore() (store.Runs, *server.Error) {
	if h.runs == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "no store for runs is configured"}
	}
	return h.runs, nil
}

// runner is the runs backend and the caller, once the caller is a member of
// the topic; a 501 when no backend holds runs.
func (h *Handlers) runner(ctx context.Context, topicID string) (store.Runs, string, *server.Error) {
	if _, rerr := h.runStore(); rerr != nil {
		return nil, "", rerr
	}
	caller, merr := h.member(ctx, topicID)
	if merr != nil {
		return nil, "", merr
	}
	return h.runs, caller, nil
}

// heldRun is runner's backend with the topic's run, or a 404 for an unknown
// one.
func (h *Handlers) heldRun(ctx context.Context, topicID, runID string) (store.Runs, *v1.Run, *server.Error) {
	rs, _, rerr := h.runner(ctx, topicID)
	if rerr != nil {
		return nil, nil, rerr
	}
	run, err := rs.GetRun(ctx, topicID, runID)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	return rs, run, nil
}

// recorder is heldRun's, once the caller is the run's recorder and the run is
// not complete; the store checks completeness again as it writes.
func (h *Handlers) recorder(ctx context.Context, topicID, runID string) (store.Runs, *v1.Run, *server.Error) {
	rs, run, rerr := h.heldRun(ctx, topicID, runID)
	if rerr != nil {
		return nil, nil, rerr
	}
	if caller, _ := h.caller(ctx); caller != run.GetUserId() {
		return nil, nil, &server.Error{Status: http.StatusForbidden, Code: routes.CodeNotRecorder, Message: "only the run's recorder writes what it holds"}
	}
	sets, err := rs.ListReviewSets(ctx, topicID, runID, "")
	if err != nil {
		return nil, nil, mapErr(err)
	}
	if slices.ContainsFunc(sets, func(s *v1.ReviewSet) bool { return s.GetPaperId() == "" }) {
		return nil, nil, mapErr(store.Finished)
	}
	return rs, run, nil
}

func runInvalid(err error) *server.Error { return badRequest(routes.CodeRunInvalid, err.Error()) }

// incomplete is the 422 for a run that is not complete yet; mapErr answers
// store.Incomplete 400, as a review's.
func incomplete(msg string) *server.Error {
	return &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeIncomplete, Message: msg}
}

// shapeError is a fault of the posted content alone, found where the check
// needs stored state to read it: a 400, not a 422.
type shapeError struct{ error }

// sha256Form is a digest as every run record writes one.
var sha256Form = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// runShaped is an error for a run whose content no run can hold.
func runShaped(r *v1.Run) error {
	if r.GetEngine().GetName() == "" {
		return errors.New("the run names no engine")
	}
	digests := []string{r.GetEngine().GetSourceSha256()}
	roles := map[string]bool{}
	for _, role := range r.GetRoles() {
		if roles[role.GetName()] {
			return fmt.Errorf("role %q is given twice", role.GetName())
		}
		roles[role.GetName()] = true
		digests = append(digests, role.GetPromptSha256())
	}
	pins := r.GetPins()
	papers := map[string]bool{}
	for _, p := range r.GetPapers() {
		switch {
		case papers[p.GetPaperId()]:
			return fmt.Errorf("paper %s is listed twice", p.GetPaperId())
		case p.GetOutcome() == v1.RunPaper_Unspecified:
			return fmt.Errorf("paper %s has no outcome", p.GetPaperId())
		case p.GetOutcome() == v1.RunPaper_Failed && p.GetReason() == "":
			return fmt.Errorf("paper %s failed without a reason", p.GetPaperId())
		case p.GetOutcome() == v1.RunPaper_Failed && len(p.GetPins()) > 0:
			return fmt.Errorf("paper %s failed, and pins what the run wrote for it", p.GetPaperId())
		}
		papers[p.GetPaperId()] = true
		digests = append(digests, p.GetInputSha256())
		pins = append(pins, p.GetPins()...)
	}
	for _, pin := range pins {
		if pin.GetSha256() == "" {
			return fmt.Errorf("pin %q has no digest", pin.GetName())
		}
		digests = append(digests, pin.GetSha256())
	}
	frames := map[string]bool{}
	for _, f := range r.GetFrames() {
		if frames[f.GetVersion()] {
			return fmt.Errorf("frame %q is given twice", f.GetVersion())
		}
		frames[f.GetVersion()] = true
		digests = append(digests, f.GetSha256())
	}
	for _, d := range digests {
		if d != "" && !sha256Form.MatchString(d) {
			return fmt.Errorf("digest %q is not \"sha256:\" and 64 lowercase hex characters", d)
		}
	}
	return nil
}

// papersAreTheTopics is a 422 unless each of the run's papers is the topic's,
// and each file it names is one of that paper's publication.
func (h *Handlers) papersAreTheTopics(ctx context.Context, r *v1.Run) *server.Error {
	us, uerr := h.unsignedStore()
	if uerr != nil {
		return uerr
	}
	for _, p := range r.GetPapers() {
		paper, err := us.GetPaper(ctx, r.GetTopicId(), p.GetPaperId())
		if store.KindOf(err) == store.NotFound {
			return invalidContent("a paper of the run is not the topic's")
		}
		if err != nil {
			return mapErr(err)
		}
		if p.GetPublicationFileId() == "" {
			continue
		}
		fs, ferr := h.fileStore()
		if ferr != nil {
			return ferr
		}
		_, err = fs.GetPublicationFile(ctx, paper.GetPublicationId(), p.GetPublicationFileId())
		if store.KindOf(err) == store.NotFound {
			return invalidContent("a file of the run is not its paper's")
		}
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// resultShaped is an error for a result whose content no result can hold,
// read without its run: evidence, rows and cells given twice or out of order,
// a cell or derivation citing evidence the result lacks, a derivation without
// a rule, a cell holding a migration and evidence keys, and a value that does
// not fit its kind.
func resultShaped(r *v1.Result) error {
	evidence := map[string]bool{}
	for _, e := range r.GetEvidence() {
		if evidence[e.GetKey()] {
			return fmt.Errorf("evidence %q is given twice", e.GetKey())
		}
		evidence[e.GetKey()] = true
	}
	rows := map[string]bool{}
	for _, row := range r.GetRows() {
		switch {
		case rows[row.GetKey()]:
			return fmt.Errorf("row %q is given twice", row.GetKey())
		case row.GetParentKey() != "" && !rows[row.GetParentKey()]:
			return fmt.Errorf("row %q comes before its parent", row.GetKey())
		}
		rows[row.GetKey()] = true
		fields := map[string]bool{}
		for _, cell := range row.GetCells() {
			if fields[cell.GetField()] {
				return fmt.Errorf("row %q holds field %q twice", row.GetKey(), cell.GetField())
			}
			fields[cell.GetField()] = true
			for _, key := range cell.GetEvidenceKeys() {
				if !evidence[key] {
					return fmt.Errorf("row %q cites evidence %q the result does not hold", row.GetKey(), key)
				}
			}
			if cell.GetMigration() != nil && len(cell.GetEvidenceKeys()) > 0 {
				return fmt.Errorf("row %q holds a migration and evidence keys", row.GetKey())
			}
			for _, d := range cell.GetDerivations() {
				if d.GetRule() == "" {
					return fmt.Errorf("row %q holds a derivation without a rule", row.GetKey())
				}
				for _, key := range d.GetEvidenceKeys() {
					if !evidence[key] {
						return fmt.Errorf("row %q cites evidence %q in a derivation the result does not hold", row.GetKey(), key)
					}
				}
			}
			for _, v := range cell.GetValues() {
				if !valueShaped(v) {
					return fmt.Errorf("row %q holds a %v value without its field, or with another kind's", row.GetKey(), v.GetKind())
				}
			}
		}
	}
	return nil
}

// valueShaped reports whether v sets its kind's field, and no other.
func valueShaped(v *v1.Value) bool {
	set := map[v1.Value_Kind]bool{
		v1.Value_Text:     v.GetText() != "",
		v1.Value_Number:   v.GetNumber() != "",
		v1.Value_Flag:     v.GetFlag(),
		v1.Value_Term:     v.GetTerm() != nil,
		v1.Value_Quantity: v.GetQuantity() != nil,
		v1.Value_Missing:  v.GetMissing() != "",
	}
	if v.GetKind() == v1.Value_Unspecified {
		return false
	}
	for kind, isSet := range set {
		if kind != v.GetKind() && isSet {
			return false
		}
	}
	// A false flag is a flag's value.
	return v.GetKind() == v1.Value_Flag || set[v.GetKind()]
}

// resultFits is an error unless the run extracted the result's paper and has
// a frame of its schema version holding each of its rows' entities, fields
// and vocabularies, each row's parent is of its entity's parent, no other
// result of the run holds one of its row keys, and each Missing value gives
// one of its field's reasons, each derivation names only fields of its row's
// entity, and each migration's version is one of the run's frames. A shapeError is the posted content's own fault.
func resultFits(run *v1.Run, held []*v1.Result, r *v1.Result) error {
	if !extracted(run, r.GetPaperId()) {
		return errors.New("the run did not extract the result's paper")
	}
	i := slices.IndexFunc(run.GetFrames(), func(f *v1.RunFrame) bool { return f.GetVersion() == r.GetSchemaVersion() })
	if i < 0 {
		return fmt.Errorf("the run has no frame of schema version %q", r.GetSchemaVersion())
	}
	frame := run.GetFrames()[i]
	taken := map[string]bool{}
	for _, other := range held {
		for _, row := range other.GetRows() {
			taken[row.GetKey()] = true
		}
	}
	entities := map[string]*v1.RunFrame_Entity{}
	for _, e := range frame.GetEntities() {
		entities[e.GetName()] = e
	}
	entityOf := map[string]string{}
	for _, row := range r.GetRows() {
		entityOf[row.GetKey()] = row.GetEntity()
		if entity, ok := entities[row.GetEntity()]; ok && entity.GetParent() != entityOf[row.GetParentKey()] {
			return shapeError{fmt.Errorf("row %q's parent is not a row of entity %q", row.GetKey(), entity.GetParent())}
		}
	}
	for _, row := range r.GetRows() {
		if taken[row.GetKey()] {
			return fmt.Errorf("another result of the run holds row %q", row.GetKey())
		}
		entity, ok := entities[row.GetEntity()]
		if !ok {
			return fmt.Errorf("the frame holds no entity %q", row.GetEntity())
		}
		for _, cell := range row.GetCells() {
			k := slices.IndexFunc(entity.GetFields(), func(f *v1.RunFrame_Field) bool { return f.GetName() == cell.GetField() })
			if k < 0 {
				return fmt.Errorf("entity %q holds no field %q", row.GetEntity(), cell.GetField())
			}
			field := entity.GetFields()[k]
			if m := cell.GetMigration(); m != nil && !slices.ContainsFunc(run.GetFrames(), func(f *v1.RunFrame) bool { return f.GetVersion() == m.GetVersion() }) {
				return fmt.Errorf("the run has no frame of migration version %q", m.GetVersion())
			}
			for _, d := range cell.GetDerivations() {
				for _, name := range d.GetFields() {
					if !slices.ContainsFunc(entity.GetFields(), func(f *v1.RunFrame_Field) bool { return f.GetName() == name }) {
						return fmt.Errorf("entity %q holds no field %q, which a derivation names", row.GetEntity(), name)
					}
				}
			}
			for _, v := range cell.GetValues() {
				if term := v.GetTerm(); term != nil && !slices.Contains(vocabulariesNamed(frame), term.GetVocabulary()) {
					return fmt.Errorf("the frame holds no vocabulary %q", term.GetVocabulary())
				}
				if v.GetKind() == v1.Value_Missing && !slices.Contains(field.GetMissingReasons(), v.GetMissing()) {
					return fmt.Errorf("field %q gives no reason %q for a missing value", field.GetName(), v.GetMissing())
				}
			}
		}
	}
	return nil
}

func extracted(run *v1.Run, paperID string) bool {
	return slices.ContainsFunc(run.GetPapers(), func(p *v1.RunPaper) bool {
		return p.GetPaperId() == paperID && p.GetOutcome() == v1.RunPaper_Extracted
	})
}

// vocabulariesNamed is every vocabulary a field of one of frames draws on,
// each once.
func vocabulariesNamed(frames ...*v1.RunFrame) []string {
	var out []string
	for _, frame := range frames {
		for _, e := range frame.GetEntities() {
			for _, f := range e.GetFields() {
				if name := f.GetVocabulary(); name != "" && !slices.Contains(out, name) {
					out = append(out, name)
				}
			}
		}
	}
	return out
}

// vocabularyShaped is an error for a vocabulary whose content no vocabulary
// can hold.
func vocabularyShaped(v *v1.Vocabulary) error {
	ids := map[string]bool{}
	for _, e := range v.GetEntries() {
		if ids[e.GetId()] {
			return fmt.Errorf("entry %q is given twice", e.GetId())
		}
		if e.GetStatus() == v1.VocabularyEntry_Unspecified {
			return fmt.Errorf("entry %q has no status", e.GetId())
		}
		ids[e.GetId()] = true
	}
	for _, r := range v.GetRetired() {
		if ids[r.GetOldId()] {
			return fmt.Errorf("retired id %q is given twice, or is also an entry's", r.GetOldId())
		}
		ids[r.GetOldId()] = true
	}
	for _, r := range v.GetRetired() {
		for _, id := range append([]string{r.GetReplacedBy()}, r.GetConsider()...) {
			if id != "" && !ids[id] {
				return fmt.Errorf("retired id %q points to %q, which the vocabulary does not hold", r.GetOldId(), id)
			}
		}
	}
	return nil
}

// runIsWhole is an error unless each paper the run extracted has its result
// and its review set, and the run holds each vocabulary its frames name.
func runIsWhole(run *v1.Run, results []*v1.Result, sets []*v1.ReviewSet, vocabularies []*v1.Vocabulary) error {
	for _, p := range run.GetPapers() {
		if p.GetOutcome() != v1.RunPaper_Extracted {
			continue
		}
		if !slices.ContainsFunc(results, func(r *v1.Result) bool { return r.GetPaperId() == p.GetPaperId() }) {
			return fmt.Errorf("paper %s lacks its result", p.GetPaperId())
		}
		if !slices.ContainsFunc(sets, func(s *v1.ReviewSet) bool { return s.GetPaperId() == p.GetPaperId() }) {
			return fmt.Errorf("paper %s lacks its review set", p.GetPaperId())
		}
	}
	for _, name := range vocabulariesNamed(run.GetFrames()...) {
		if !slices.ContainsFunc(vocabularies, func(v *v1.Vocabulary) bool { return v.GetName() == name }) {
			return fmt.Errorf("the run lacks vocabulary %q", name)
		}
	}
	return nil
}

// setLiesInTheResults is an error unless the run holds the set's paper's
// result, no other set of the run holds one of its item keys, each row an
// item covers is a row of a result of the run, and each evidence key it shows
// is one of its paper's result.
func setLiesInTheResults(results []*v1.Result, sets []*v1.ReviewSet, set *v1.ReviewSet) error {
	rows, evidence := map[string]bool{}, map[string]bool{}
	held := set.GetPaperId() == ""
	for _, r := range results {
		for _, row := range r.GetRows() {
			rows[row.GetKey()] = true
		}
		if r.GetPaperId() == set.GetPaperId() {
			held = true
			for _, e := range r.GetEvidence() {
				evidence[e.GetKey()] = true
			}
		}
	}
	if !held {
		return errors.New("the run holds no result of the set's paper")
	}
	taken := map[string]bool{}
	for _, other := range sets {
		for _, item := range other.GetReviewItems() {
			taken[item.GetKey()] = true
		}
	}
	for _, item := range set.GetReviewItems() {
		if taken[item.GetKey()] {
			return fmt.Errorf("another review set of the run holds item %s", item.GetKey())
		}
		for _, c := range item.GetCovers() {
			if !rows[c.GetRowKey()] {
				return fmt.Errorf("review item %s covers row %q, which no result of the run holds", item.GetKey(), c.GetRowKey())
			}
		}
		for _, key := range item.GetEvidenceKeys() {
			if !evidence[key] {
				return fmt.Errorf("review item %s shows evidence %q, which its paper's result does not hold", item.GetKey(), key)
			}
		}
	}
	return nil
}

// judgmentShaped is an error for a judgment no member can make: exactly one
// act, a Confirmed, Corrected or Rejected by the caller, read or recomputed,
// and one corrected value exactly when it is Corrected.
func judgmentShaped(req *v1.JudgmentCreateRequest, caller string) error {
	if len(req.GetActs()) != 1 {
		return fmt.Errorf("a judgment holds %d acts, not one", len(req.GetActs()))
	}
	act := req.GetActs()[0]
	switch {
	case !slices.Contains([]v1.Provenance_Act{v1.Provenance_Confirmed, v1.Provenance_Corrected, v1.Provenance_Rejected}, act.GetAct()):
		return fmt.Errorf("a judgment's act is %v", act.GetAct())
	case act.GetMethod() != "read" && act.GetMethod() != "recomputed":
		return fmt.Errorf("a judgment's method is %q, not \"read\" or \"recomputed\"", act.GetMethod())
	case act.GetProducer().GetUserId() != caller || act.GetProducer().GetRunId() != "":
		return errors.New("a judgment's producer is the caller, and names no run")
	}
	want := 0
	if act.GetAct() == v1.Provenance_Corrected {
		want = 1
	}
	if len(req.GetCorrected()) != want {
		return fmt.Errorf("a %v judgment gives %d corrected values, not %d", act.GetAct(), len(req.GetCorrected()), want)
	}
	return nil
}
