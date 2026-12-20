// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"slices"
	"testing"

	"code.hybscloud.com/iox"
	"code.hybscloud.com/sess"
)

func TestApprovalBackpressure(t *testing.T) {
	outbox, inbox := sess.New()
	var press printer
	var owners, workers [5]*approvalRole
	var editors [5]editor
	for i := range editors {
		editors[i].review = func(string) bool { return true }
	}
	for i, text := range []string{"a", "b", "c", "d"} {
		owners[i] = advanceOne(t, outbox, editors[i].propose(text))
		if owners[i] == nil || editors[i].current != owners[i] {
			t.Fatalf("accepted proposal %q did not become current", text)
		}
	}

	// Abandon a replacement while the inbox is full. The original draft
	// must still be eligible when the printer gets to it.
	_, replacement := sess.Step(editors[0].propose("replacement"))
	draft, live, err := sess.Advance(outbox, replacement)
	if !iox.IsWouldBlock(err) || live != replacement || draft != nil {
		t.Fatalf("refused replacement: draft=%p same=%t err=%v", draft, live == replacement, err)
	}
	live.Discard()
	if editors[0].current != owners[0] {
		t.Fatal("unpublished replacement superseded the first draft")
	}

	_, send := sess.Step(editors[4].propose("e"))
	// Average batches because Go can populate its type assertion cache
	// during a retry. A recurring allocation per batch still fails the test.
	if n := testing.AllocsPerRun(10, func() {
		for range 100 {
			draft, next, err := sess.Advance(outbox, send)
			if !iox.IsWouldBlock(err) || next != send || draft != nil || editors[4].current != nil {
				t.Fatal("retry changed the blocked proposal")
			}
		}
	}); n != 0 {
		t.Fatalf("blocked send: %g allocations per 100 attempts", n)
	}

	editors[4].review = func(string) bool { return false }
	workers[0] = advanceOne(t, inbox, press.accept())
	fifth, next, err := sess.Advance(outbox, send)
	if err != nil || next != nil || fifth == nil || editors[4].current != fifth {
		t.Fatalf("fifth send after dequeue: %v", err)
	}
	owners[4] = fifth
	for i := 1; i < len(workers); i++ {
		workers[i] = advanceOne(t, inbox, press.accept())
	}
	sess.Exec(outbox, sess.CloseDone(struct{}{}))
	sess.Exec(inbox, sess.CloseDone(struct{}{}))

	for i, worker := range workers {
		owner := owners[i]
		worker.turn()
		owner.turn()
		if worker.pending == nil || owner.pending == nil {
			t.Fatalf("proposal %d omitted the decision or receipt", i)
		}
		worker.turn()
		owner.turn()
		want := printed
		if i == 4 {
			want = withdrawn
		}
		checkApproval(t, owner, worker, want)
	}
	if !slices.Equal(press.pages, []string{"a", "b", "c", "d"}) {
		t.Fatalf("printed %q", press.pages)
	}
}

func checkApproval(t *testing.T, owner, worker *approvalRole, want receipt) {
	t.Helper()
	if owner.pending != nil || worker.pending != nil {
		t.Fatal("unfinished approval exchange")
	}
	if owner.result != want || worker.result != want {
		t.Fatalf("editor %q printer %q, want %q", owner.result, worker.result, want)
	}
}

// Finish a newer draft at each boundary of the old exchange, including
// after the old decision and before its receipt has been collected.
func TestApprovalRevisionOrder(t *testing.T) {
	for _, tc := range []struct {
		after    int // Completed turns on the older draft.
		allowNew bool
		old, new receipt
		pages    []string
	}{
		{0, true, withdrawn, printed, []string{"new"}},
		{1, true, withdrawn, printed, []string{"new"}},
		{2, true, printed, printed, []string{"new", "old"}},
		{3, true, printed, printed, []string{"old", "new"}},
		{4, true, printed, printed, []string{"old", "new"}},
		// Different receipts make a late overwrite observable.
		{3, false, printed, withdrawn, []string{"old"}},
	} {
		outbox, inbox := sess.New()
		var press printer
		ed := editor{review: func(string) bool { return true }}
		start := func(text string) (*approvalRole, *approvalRole) {
			draft := advanceOne(t, outbox, ed.propose(text))
			return draft, advanceOne(t, inbox, press.accept())
		}

		old, worker := start("old")
		turns := []*approvalRole{worker, old, worker, old}
		for _, role := range turns[:tc.after] {
			role.turn()
		}
		ed.review = func(text string) bool {
			if text != "new" {
				t.Fatalf("reviewed superseded draft %q", text)
			}
			return tc.allowNew
		}
		fresh, other := start("new")
		other.turn()
		fresh.turn()
		other.turn()
		fresh.turn()
		for _, role := range turns[tc.after:] {
			role.turn()
		}

		if ed.current != fresh {
			t.Fatalf("old draft became current again after %d turns", tc.after)
		}
		checkApproval(t, fresh, other, tc.new)
		checkApproval(t, old, worker, tc.old)
		if !slices.Equal(press.pages, tc.pages) {
			t.Fatalf("after %d turns: printed %q, want %q", tc.after, press.pages, tc.pages)
		}
		sess.Exec(outbox, sess.CloseDone(struct{}{}))
		sess.Exec(inbox, sess.CloseDone(struct{}{}))
	}
}
