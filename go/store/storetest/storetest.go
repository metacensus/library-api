// Package storetest is the conformance suite for store.Store, store.Unsigned,
// store.Files, store.Bytes, store.Protocols, store.Reviews, store.Analyses, store.Runs, store.RunChats,
// store.DeviceLinks and store.KeyRequests: every
// implementation runs it to prove it honours go/store's doc comments.
//
//	func TestConformance(t *testing.T) {
//		storetest.Run(t, storetest.Harness{
//			Open:       func(t *testing.T) store.Store { return myStore(t) },
//			Unsigned:   func(t *testing.T) store.Unsigned { return myUnsigned(t) },
//			Signatures: storetest.Hard,
//		})
//		storetest.RunUnsigned(t, storetest.UnsignedHarness{
//			Open: func(t *testing.T) store.Unsigned { return myUnsigned(t) },
//		})
//		storetest.RunFiles(t, storetest.FilesHarness{
//			Open: func(t *testing.T) store.Files { return myFiles(t) },
//		})
//		storetest.RunBytes(t, storetest.BytesHarness{
//			Open: func(t *testing.T) store.Bytes { return myBytes(t) },
//		})
//		storetest.RunProtocols(t, storetest.ProtocolsHarness{
//			Open: func(t *testing.T) store.Protocols { return myProtocols(t) },
//		})
//		storetest.RunReviews(t, storetest.ReviewsHarness{
//			Open: func(t *testing.T) store.Reviews { return myReviews(t) },
//		})
//		storetest.RunAnalyses(t, storetest.AnalysesHarness{
//			Open: func(t *testing.T) store.Analyses { return myAnalyses(t) },
//		})
//		storetest.RunRuns(t, storetest.RunsHarness{
//			Open: func(t *testing.T) store.Runs { return myRuns(t) },
//		})
//		storetest.RunRunChats(t, storetest.RunChatsHarness{
//			Open: func(t *testing.T) storetest.RunChatsStore { return myRunChats(t) },
//		})
//		storetest.RunDeviceLinks(t, storetest.DeviceLinksHarness{
//			Open:       func(t *testing.T) store.DeviceLinks { return myDeviceLinks(t) },
//			Signatures: storetest.Hard,
//		})
//		storetest.RunKeyRequests(t, storetest.KeyRequestsHarness{
//			Open:       func(t *testing.T) store.KeyRequests { return myKeyRequests(t) },
//			Signatures: storetest.Hard,
//		})
//	}
//
// It asserts only what those comments promise: each case quotes its clause,
// and TestEveryPromiseIsQuoted fails on a quote they do not contain. Where they
// are silent or disagree, the case is omitted and marked where it would sit.
//
// Every case mints its own ids (store.NewID) and emails, never deletes, and checks a global
// list only for its own records, so a store may be fresh or shared; a tamper case restores what it altered.
// A harness whose cases cannot disturb one another sets Parallel, and they run
// side by side: a fresh store per case, or a shared one safe for concurrent use.
//
// Not covered, as not provokable through the interface: a failure partway
// through a commit, Unavailable, agreement between replicas, and context
// cancellation.
package storetest

import (
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

// Origin and RPID are what every fixture's participant assertion carries: the
// clientDataJSON origin and the authenticatorData rpId. A Hard store's test
// verifier accepts Origin (signing.ParticipantPolicy(storetest.Origin)).
const (
	Origin = "https://conformance.invalid"
	RPID   = "conformance.invalid"
)

// Verification is how hard a store checks a signature at its write boundary.
// The zero value is deliberately not a choice: a Harness must declare one.
type Verification int

const (
	_ Verification = iota

	// Soft: an assertion must be present, not stand.
	Soft

	// Hard: an assertion must stand against the enrolled key. Cases that need
	// a forged signature refused run only against a Hard store, and are
	// skipped by name against a Soft one.
	Hard
)

func (v Verification) String() string {
	switch v {
	case Soft:
		return "Soft"
	case Hard:
		return "Hard"
	}
	return fmt.Sprintf("Verification(%d)", int(v))
}

type Harness struct {
	// Parallel runs the cases of each method side by side, each in its own
	// goroutine, so the store is also tested under concurrency and the suite
	// takes the time of its slowest case. A backend sets it only if its cases
	// cannot disturb one another: Open returns a store of its own per case, or
	// a shared one that is safe for concurrent use and whose reads of one
	// case's records are untouched by another's writes. Without it the cases
	// run one at a time. Cases that tamper with or alter stored content run
	// one at a time either way, before the method's other cases.
	Parallel bool
	// Open returns the store one case runs against. It is called once per
	// case, with that case's t, so a backend can register cleanup; it may
	// return a fresh store or a shared one.
	Open func(t *testing.T) store.Store

	// Unsigned returns the unsigned store the papers' publications are created
	// in, called once per case after Open. Optional: without it they are
	// created in Open's store, which must then be a store.Unsigned.
	Unsigned func(t *testing.T) store.Unsigned

	Signatures Verification

	// Tamper alters the stored content of record, an anchored record s holds,
	// so that it no longer yields its user signature's challenge. Optional: a
	// store that sets it is held to failing a read of the record; without it
	// those cases are skipped by name. Cases run one at a time. restore must
	// be non-nil: it undoes the tamper when the case ends, so a shared store is
	// left as found.
	Tamper func(t *testing.T, s store.Store, record proto.Message) (restore func())

	// Alter is Tamper's counterpart that keeps the content: it changes the
	// stored content of record, an anchored record s holds, without clearing
	// it. Optional, and held to the same read failure, which must carry no
	// Kind: a backend answers 500 for it.
	Alter func(t *testing.T, s store.Store, record proto.Message) (restore func())

	// RefusesForeignTopicAuthor declares that CreateTopic refuses, with
	// InvalidContent, a topic whose author_id is not callerID, as CreateProp
	// does. A store may refuse it; storetest checks this for a store that sets
	// the flag, and skips the case by name otherwise.
	RefusesForeignTopicAuthor bool

	// UnknownKey declares that Authenticate answers UnknownKey where
	// store.Store allows it; from a store that does not set it, storetest
	// wants Unauthenticated in its place.
	UnknownKey bool
}

// parallel lets c run beside the other cases of its method when on, unless it
// tampers with or alters what a store holds, which the others would read.
func (c storeCase) parallel(t *testing.T, on bool) {
	if on && !c.tamper && !c.alter {
		t.Parallel()
	}
}

// unsigned is the unsigned store a case beside s reaches publications
// through, or nil if it has none.
func (h Harness) unsigned(t *testing.T, s store.Store) store.Unsigned {
	if h.Unsigned != nil {
		return h.Unsigned(t)
	}
	u, _ := s.(store.Unsigned)
	return u
}

type UnsignedHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the unsigned store one case runs against, as Harness.Open
	// does. The cases of its paper methods put their topics in it, so what it
	// returns is also a store.Store, one that shares its topics with the papers
	// it holds.
	Open func(t *testing.T) store.Unsigned
}

func (h Harness) validate() error {
	if h.Open == nil {
		return errors.New("storetest: Harness.Open is nil")
	}
	if h.Signatures != Soft && h.Signatures != Hard {
		return fmt.Errorf("storetest: Harness.Signatures is %v; declare Soft or Hard", h.Signatures)
	}
	return nil
}

// Run runs every conformance case against the store h opens; the cases of
// store.Remover's methods run only if it is one.
func Run(t *testing.T, h Harness) {
	t.Helper()
	if err := h.validate(); err != nil {
		t.Fatal(err)
	}
	emails := newEmails()
	for _, method := range storeMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range suite[method] {
				if c.want == store.UnknownKey && !h.UnknownKey {
					c.want, c.promise = store.Unauthenticated, "answers Unauthenticated instead of UnknownKey"
				}
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.run(t, h, emails) })
			}
		})
	}
}

// RunUnsigned runs every conformance case of store.Unsigned against the
// unsigned store h opens.
func RunUnsigned(t *testing.T, h UnsignedHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: UnsignedHarness.Open is nil")
	}
	for _, method := range unsignedMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range unsignedSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runUnsigned(t, h) })
			}
		})
	}
}

type FilesHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the files store one case runs against, as Harness.Open
	// does.
	Open func(t *testing.T) store.Files

	// Unsigned returns the unsigned store the files' publications and versions
	// are created in, called once per case after Open. Optional: without it
	// they are created in Open's store, which must then be a store.Unsigned.
	Unsigned func(t *testing.T) store.Unsigned
}

// RunFiles runs every conformance case of store.Files against the files store
// h opens.
func RunFiles(t *testing.T, h FilesHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: FilesHarness.Open is nil")
	}
	for _, method := range filesMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range filesSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runFiles(t, h) })
			}
		})
	}
}

type BytesHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the bytes store one case runs against, as Harness.Open
	// does.
	Open func(t *testing.T) store.Bytes
}

// RunBytes runs every conformance case of store.Bytes against the bytes store
// h opens.
func RunBytes(t *testing.T, h BytesHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: BytesHarness.Open is nil")
	}
	for _, method := range bytesMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range bytesSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runBytes(t, h) })
			}
		})
	}
}

type ProtocolsHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the protocols store one case runs against, as Harness.Open
	// does.
	Open func(t *testing.T) store.Protocols
}

// RunProtocols runs every conformance case of store.Protocols against the
// protocols store h opens.
func RunProtocols(t *testing.T, h ProtocolsHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: ProtocolsHarness.Open is nil")
	}
	for _, method := range protocolsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range protocolsSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runProtocols(t, h) })
			}
		})
	}
}

type DeviceLinksHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the device-links store one case runs against, as
	// Harness.Open does.
	Open func(t *testing.T) store.DeviceLinks

	// Signatures is how hard the store checks the possession ProveDeviceLink
	// verifies, as Harness.Signatures is for a signature: a possession must
	// carry the challenge of its content either way, and under Hard must
	// stand against the link's key.
	Signatures Verification

	// Concurrent holds the store to claiming atomically under concurrent
	// calls: of several ClaimDeviceLink calls on one link, exactly one wins.
	// Optional: a store that is not safe for concurrent use leaves it false.
	Concurrent bool
}

// RunDeviceLinks runs every conformance case of store.DeviceLinks against the
// device-links store h opens.
func RunDeviceLinks(t *testing.T, h DeviceLinksHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: DeviceLinksHarness.Open is nil")
	}
	if h.Signatures != Soft && h.Signatures != Hard {
		t.Fatalf("storetest: DeviceLinksHarness.Signatures is %v; declare Soft or Hard", h.Signatures)
	}
	for _, method := range deviceLinksMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range deviceLinksSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runDeviceLinks(t, h) })
			}
			if method == "ClaimDeviceLink" && h.Concurrent {
				t.Run("success - exactly one of concurrent claims wins", func(t *testing.T) { concurrentClaims(t, h) })
			}
		})
	}
}

type KeyRequestsHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the key-requests store one case runs against, as
	// Harness.Open does.
	Open func(t *testing.T) store.KeyRequests

	// Signatures is how hard the store checks the possession
	// CreateKeyRequest verifies, as Harness.Signatures is for a signature: a
	// possession must carry the challenge of its content either way, and under
	// Hard must stand against the request's key.
	Signatures Verification

	// Concurrent holds the store to spending atomically under concurrent
	// calls: of several SpendKeyRequest calls on one request, exactly one wins.
	// Optional: a store that is not safe for concurrent use leaves it false.
	Concurrent bool
}

// RunKeyRequests runs every conformance case of store.KeyRequests against the
// key-requests store h opens.
func RunKeyRequests(t *testing.T, h KeyRequestsHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: KeyRequestsHarness.Open is nil")
	}
	if h.Signatures != Soft && h.Signatures != Hard {
		t.Fatalf("storetest: KeyRequestsHarness.Signatures is %v; declare Soft or Hard", h.Signatures)
	}
	for _, method := range keyRequestsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range keyRequestsSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runKeyRequests(t, h) })
			}
			if method == "SpendKeyRequest" && h.Concurrent {
				t.Run("success - exactly one of concurrent spends wins", func(t *testing.T) { concurrentSpends(t, h) })
			}
		})
	}
}

type ReviewsHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the reviews store one case runs against, as Harness.Open
	// does.
	Open func(t *testing.T) store.Reviews
}

// RunReviews runs every conformance case of store.Reviews against the reviews
// store h opens.
func RunReviews(t *testing.T, h ReviewsHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: ReviewsHarness.Open is nil")
	}
	for _, method := range reviewsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range reviewsSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runReviews(t, h) })
			}
		})
	}
}

type AnalysesHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the analyses store one case runs against, as Harness.Open
	// does.
	Open func(t *testing.T) store.Analyses

	// Concurrent holds the store to replying in one step: a reply's checks,
	// write and session update are one step against concurrent sends and
	// replies, so of concurrent ReplyAnalysisChatMessage calls to one member
	// message exactly one is stored, and a reply racing a send leaves the
	// session Reading. Optional, as DeviceLinksHarness.Concurrent is.
	Concurrent bool
}

// RunAnalyses runs every conformance case of store.Analyses against the
// analyses store h opens.
func RunAnalyses(t *testing.T, h AnalysesHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: AnalysesHarness.Open is nil")
	}
	for _, method := range analysesMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range analysesSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runAnalyses(t, h) })
			}
			if method == "ReplyAnalysisChatMessage" && h.Concurrent {
				t.Run("success - of concurrent replies to one message, one is stored", func(t *testing.T) { concurrentAnalysisReplies(t, h) })
				t.Run("success - a reply racing a send leaves the session Reading", func(t *testing.T) { concurrentAnalysisReplyAndSend(t, h) })
			}
		})
	}
}

type RunsHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the runs store one case runs against, as Harness.Open does.
	Open func(t *testing.T) store.Runs

	// Concurrent holds the store to versioning atomically under concurrent
	// calls: of several UpdateApprovedRun calls at one expected revision,
	// exactly one wins. Optional, as DeviceLinksHarness.Concurrent is.
	Concurrent bool
}

// RunRuns runs every conformance case of store.Runs against the runs store h
// opens.
func RunRuns(t *testing.T, h RunsHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: RunsHarness.Open is nil")
	}
	for _, method := range runsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range runsSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runRuns(t, h) })
			}
			if method == "UpdateApprovedRun" && h.Concurrent {
				t.Run("success - exactly one of concurrent saves at one revision wins", func(t *testing.T) { concurrentApprovedSaves(t, h) })
			}
		})
	}
}

// RunChatsStore is the backend a RunRunChats case runs against: the runs, and
// the conversations beside them that a reply's proposal is checked against the
// runs' approved version for.
type RunChatsStore interface {
	store.Runs
	store.RunChats
}

type RunChatsHarness struct {
	// Parallel runs the cases side by side, as Harness.Parallel does.
	Parallel bool
	// Open returns the store one case runs against, as Harness.Open does.
	Open func(t *testing.T) RunChatsStore

	// Concurrent holds the store to numbering atomically under concurrent
	// calls: concurrent SendRunChatMessage calls on one conversation take
	// distinct seqs with no gap, and of concurrent ReplyRunChatMessage calls
	// to one member message exactly one is stored. Optional, as
	// DeviceLinksHarness.Concurrent is.
	Concurrent bool
}

// RunRunChats runs every conformance case of store.RunChats against the store
// h opens. A backend that holds no run conversations does not call it.
func RunRunChats(t *testing.T, h RunChatsHarness) {
	t.Helper()
	if h.Open == nil {
		t.Fatal("storetest: RunChatsHarness.Open is nil")
	}
	for _, method := range runChatsMethods() {
		t.Run(method, func(t *testing.T) {
			for _, c := range runChatsSuite[method] {
				t.Run(c.title(), func(t *testing.T) { c.parallel(t, h.Parallel); c.runRunChats(t, h) })
			}
			if method == "SendRunChatMessage" && h.Concurrent {
				t.Run("success - concurrent sends take distinct seqs with no gap", func(t *testing.T) { concurrentChatSends(t, h) })
			}
			if method == "ReplyRunChatMessage" && h.Concurrent {
				t.Run("success - of concurrent replies to one message, one is stored", func(t *testing.T) { concurrentChatReplies(t, h) })
			}
		})
	}
}

// suite is every case of Run, keyed by the store.Store or store.Remover
// method it covers.
var suite = map[string][]storeCase{
	"CreateAccount":    append(createAccountCases, createAccountWindowCases...),
	"Authenticate":     authenticateCases,
	"GetUser":          append(getUserCases, failsOnTamperedUser...),
	"ListUsers":        listUsersCases,
	"EnrollKey":        append(enrollKeyCases, enrollKeyWindowCases...),
	"ListKeys":         append(listKeysCases, failsOnTamperedKey...),
	"ListCredentials":  listCredentialsCases,
	"CreateTopic":      append(createTopicCases, createTopicWindowCases...),
	"GetTopic":         append(getTopicCases, failsOnTamperedTopic...),
	"ListTopics":       listTopicsCases,
	"ListMemberTopics": append(listMemberTopicsCases, failsOnTamperedMemberTopic...),
	"ListMembers":      listMembersCases,
	"GetMember":        getMemberCases,
	"CreateProp":       append(createPropCases, createPropWindowCases...),
	"GetProp":          append(getPropCases, failsOnTamperedProp...),
	"ListProps":        listPropsCases,
	"SetVote":          append(setVoteCases, setVoteWindowCases...),
	"ListVotes":        append(listVotesCases, failsOnTamperedVote...),
	"ListTopicVotes":   append(listTopicVotesCases, failsOnTamperedTopicVote...),

	"CreateProtocolRegistration": append(createProtocolRegistrationCases, createProtocolRegistrationWindowCases...),
	"ListProtocolRegistrations":  append(listProtocolRegistrationsCases, failsOnTamperedRegistration...),

	"CreateKeyRevocation": append(createKeyRevocationCases, createKeyRevocationWindowCases...),
	"ListKeyRevocations":  append(listKeyRevocationsCases, failsOnTamperedRevocation...),

	"RemoveContent": slices.Concat(removeContentCases, removeAgainCases),
}

// unsignedSuite is every case of RunUnsigned, keyed by the store.Unsigned
// method it covers.
var unsignedSuite = map[string][]storeCase{
	"CreatePublication":            createPublicationCases,
	"GetPublication":               getPublicationCases,
	"FindPublicationByIdentifiers": findPublicationCases,

	"CreatePublicationVersion": createPublicationVersionCases,
	"GetPublicationVersion":    getPublicationVersionCases,
	"ListPublicationVersions":  listPublicationVersionsCases,

	"CreatePaper": withTopics(createPaperCases),
	"GetPaper":    withTopics(getPaperCases),
	"ListPapers":  withTopics(listPapersCases),
	"FindPaper":   withTopics(findPaperCases),
}

// filesSuite is every case of RunFiles, keyed by the store.Files method it
// covers.
var filesSuite = map[string][]storeCase{
	"CreatePublicationFile": createPublicationFileCases,
	"GetPublicationFile":    getPublicationFileCases,
	"ListPublicationFiles":  listPublicationFilesCases,
}

// bytesSuite is every case of RunBytes, keyed by the store.Bytes method it
// covers.
var bytesSuite = map[string][]storeCase{
	"PutBytes":    putBytesCases,
	"GetBytes":    getBytesCases,
	"DeleteBytes": deleteBytesCases,
}

// protocolsSuite is every case of RunProtocols, keyed by the store.Protocols
// method it covers.
var protocolsSuite = map[string][]storeCase{
	"CreateProtocol": createProtocolCases,
	"GetProtocol":    getProtocolCases,
	"UpdateProtocol": updateProtocolCases,
}

// reviewsSuite is every case of RunReviews, keyed by the store.Reviews method
// it covers.
var reviewsSuite = map[string][]storeCase{
	"CreateMethodology": createMethodologyCases,
	"GetMethodology":    getMethodologyCases,
	"ListMethodologies": listMethodologiesCases,
	"CreateQuestion":    createQuestionCases,
	"GetQuestion":       getQuestionCases,
	"ListQuestions":     listQuestionsCases,
	"SetHold":           setHoldCases,
	"SetAnswer":         setAnswerCases,
	"ListAnswers":       append(listAnswersCases, listAnswersMovedCases...),
	"SetGrade":          append(setGradeCases, setGradeMovedCases...),
	"ListGrades":        listGradesCases,

	"SetQuestionPaperFilter": setQuestionPaperFilterCases,
}

// analysesSuite is every case of RunAnalyses, keyed by the store.Analyses
// method it covers.
var analysesSuite = map[string][]storeCase{
	"CreateAnalysisSpec":      createAnalysisSpecCases,
	"UpdateAnalysisSpec":      append(updateAnalysisSpecCases, updateAnalysisSpecSessionCases...),
	"GetAnalysisSpec":         getAnalysisSpecCases,
	"ListAnalysisSpecs":       listAnalysisSpecsCases,
	"SetAnalysisConfirmation": setAnalysisConfirmationCases,
	"CreateAnalysis":          createAnalysisCases,
	"GetAnalysis":             getAnalysisCases,
	"AnalysisRunner":          analysisRunnerCases,
	"ListAnalyses":            listAnalysesCases,
	"UpdateAnalysis":          updateAnalysisCases,

	"SendAnalysisChatMessage":  sendAnalysisChatMessageCases,
	"ReplyAnalysisChatMessage": replyAnalysisChatMessageCases,
	"ListAnalysisChatMessages": listAnalysisChatMessagesCases,
	"AnalysisSessionSandbox":   analysisSessionSandboxCases,
	"GetAnalysisSession":       getAnalysisSessionCases,
	"FailAnalysisSession":      failAnalysisSessionCases,
}

// runsSuite is every case of RunRuns, keyed by the store.Runs method it
// covers.
var runsSuite = map[string][]storeCase{
	"CreateRun":           createRunCases,
	"GetRun":              getRunCases,
	"ListRuns":            listRunsCases,
	"HoldsCell":           holdsCellCases,
	"CreateResult":        createResultCases,
	"GetResult":           getResultCases,
	"ListResults":         listResultsCases,
	"ListResultSummaries": listResultSummariesCases,
	"CreateVocabulary":    createVocabularyCases,
	"ListVocabularies":    listVocabulariesCases,
	"CreateReviewSet":     createReviewSetCases,
	"CompleteRun":         completeRunCases,
	"ListReviewSets":      listReviewSetsCases,
	"CreateJudgment":      createJudgmentCases,
	"ListJudgments":       listJudgmentsCases,
	"GetApprovedRun":      getApprovedRunCases,
	"UpdateApprovedRun":   updateApprovedRunCases,
	"CreatePaperFilter":   createPaperFilterCases,
	"UpdatePaperFilter":   updatePaperFilterCases,
	"GetPaperFilter":      getPaperFilterCases,
	"ListPaperFilters":    listPaperFiltersCases,
}

// runChatsSuite is every case of RunRunChats, keyed by the store.RunChats
// method it covers.
var runChatsSuite = map[string][]storeCase{
	"SendRunChatMessage":  sendRunChatMessageCases,
	"ReplyRunChatMessage": replyRunChatMessageCases,
	"ListRunChatMessages": listRunChatMessagesCases,
}

// deviceLinksSuite is every case of RunDeviceLinks, keyed by the
// store.DeviceLinks method it covers.
var deviceLinksSuite = map[string][]storeCase{
	"CreateDeviceLink":   createDeviceLinkCases,
	"GetDeviceLink":      getDeviceLinkCases,
	"LookupDeviceLink":   lookupDeviceLinkCases,
	"ClaimDeviceLink":    claimDeviceLinkCases,
	"ProveDeviceLink":    append(proveDeviceLinkCases, proveDeviceLinkWindowCases...),
	"DeviceLinkHoldsKey": deviceLinkHoldsKeyCases,
}

// keyRequestsSuite is every case of RunKeyRequests, keyed by the
// store.KeyRequests method it covers.
var keyRequestsSuite = map[string][]storeCase{
	"CreateKeyRequest":   createKeyRequestCases,
	"GetKeyRequest":      getKeyRequestCases,
	"SpendKeyRequest":    spendKeyRequestCases,
	"KeyRequestHoldsKey": keyRequestHoldsKeyCases,
}

// storeMethods is every method of store.Store, then of store.Remover.
func storeMethods() []string {
	return methodsOf(reflect.TypeFor[store.Store](), reflect.TypeFor[store.Remover]())
}

// unsignedMethods is every method of store.Unsigned.
func unsignedMethods() []string { return methodsOf(reflect.TypeFor[store.Unsigned]()) }

// filesMethods is every method of store.Files.
func filesMethods() []string { return methodsOf(reflect.TypeFor[store.Files]()) }

// bytesMethods is every method of store.Bytes.
func bytesMethods() []string { return methodsOf(reflect.TypeFor[store.Bytes]()) }

// protocolsMethods is every method of store.Protocols.
func protocolsMethods() []string { return methodsOf(reflect.TypeFor[store.Protocols]()) }

// reviewsMethods is every method of store.Reviews.
func reviewsMethods() []string { return methodsOf(reflect.TypeFor[store.Reviews]()) }

// analysesMethods is every method of store.Analyses.
func analysesMethods() []string { return methodsOf(reflect.TypeFor[store.Analyses]()) }

// runsMethods is every method of store.Runs.
func runsMethods() []string { return methodsOf(reflect.TypeFor[store.Runs]()) }

// runChatsMethods is every method of store.RunChats.
func runChatsMethods() []string { return methodsOf(reflect.TypeFor[store.RunChats]()) }

// deviceLinksMethods is every method of store.DeviceLinks.
func deviceLinksMethods() []string { return methodsOf(reflect.TypeFor[store.DeviceLinks]()) }

// keyRequestsMethods is every method of store.KeyRequests.
func keyRequestsMethods() []string { return methodsOf(reflect.TypeFor[store.KeyRequests]()) }

func methodsOf(ifaces ...reflect.Type) []string {
	var out []string
	for _, iface := range ifaces {
		for i := range iface.NumMethod() {
			out = append(out, iface.Method(i).Name)
		}
	}
	return out
}

// emails issues addresses unique to one Run, so cases never collide with each
// other or with whatever a shared store already holds. Ids need no such help:
// store.NewID is unique on its own.
type emails struct {
	prefix string
	n      atomic.Int64
}

func newEmails() *emails { return &emails{prefix: "conformance-" + rand.Text()} }

func (e *emails) next() string {
	return fmt.Sprintf("%s-%d@%s", e.prefix, e.n.Add(1), RPID)
}
