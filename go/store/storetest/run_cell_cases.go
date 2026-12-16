package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
)

const holdsCellPromise = "HoldsCell reports whether a result of the topic's run holds a row keyed cell's row_id with a cell of its field"

var holdsCellCases = []storeCase{
	{
		name:    "a row and field a result holds",
		promise: holdsCellPromise,
		given:   []step{runHeld, resultHeld, cellOf("batch/1", "label")},
		call:    holdsCell,
		then:    []step{holds(true)},
	},
	{
		name:    "a field the row does not hold",
		promise: holdsCellPromise,
		given:   []step{runHeld, resultHeld, cellOf("batch/1", "weight")},
		call:    holdsCell,
		then:    []step{holds(false)},
	},
	{
		name:    "a row no result holds",
		promise: holdsCellPromise,
		given:   []step{runHeld, resultHeld, cellOf("batch/9", "label")},
		call:    holdsCell,
		then:    []step{holds(false)},
	},
	{
		name:    "a run with no results",
		promise: holdsCellPromise,
		given:   []step{runHeld, cellOf("batch/1", "label")},
		call:    holdsCell,
		then:    []step{holds(false)},
	},
	{
		name:    "another topic's run",
		promise: "false for a run the topic does not hold.",
		given:   []step{runHeld, resultHeld, cellOf("batch/1", "label"), func(sc *scene) { sc.rn.heldRun.TopicId = store.NewID(store.TopicID) }},
		call:    holdsCell,
		then:    []step{holds(false)},
	},
	{
		name:    "no such run",
		promise: "false for a run the topic does not hold.",
		given:   []step{runDrafted, cellOf("batch/1", "label")},
		call:    holdsCell,
		then:    []step{holds(false)},
	},
}

func cellOf(rowID, field string) step {
	return func(sc *scene) { sc.rn.cell = &v1.AnalysisCell{RowId: rowID, Field: field} }
}

// holdsCell asks of the held run, or of the drafted one when none is held.
func holdsCell(sc *scene) (err error) {
	r := sc.rn.run
	if sc.rn.heldRun != nil {
		r = sc.rn.heldRun
	}
	sc.rn.holds, err = sc.runs.HoldsCell(sc.ctx, r.GetTopicId(), r.GetId(), sc.rn.cell)
	return err
}

func holds(want bool) step {
	return func(sc *scene) {
		sc.t.Helper()
		if sc.rn.holds != want {
			sc.t.Fatalf("HoldsCell = %v, want %v\n  promise: %s", sc.rn.holds, want, sc.c.promise)
		}
	}
}
