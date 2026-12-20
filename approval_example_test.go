// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"fmt"

	"code.hybscloud.com/iox"
	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

// Each draft gets a private exchange. The shared inbox carries the text
// and the printer's endpoint together, so a refused send transfers neither.
type proposal struct {
	text    string
	printer *sess.Endpoint
}

type ready struct{}
type receipt string

const (
	printed   receipt = "printed"
	withdrawn receipt = "withdrawn"
)

type approvalRole struct {
	endpoint *sess.Endpoint
	pending  *kont.Suspension[receipt]
	result   receipt
}

// Each role has four operations. Stop at the first refusal and keep the
// same suspension for the next turn. A nil suspension means the result is final.
func (r *approvalRole) turn() {
	for r.pending != nil {
		var err error
		r.result, r.pending, err = sess.Advance(r.endpoint, r.pending)
		if iox.IsWouldBlock(err) {
			return
		}
		if err != nil {
			panic(err)
		}
	}
}

type editor struct {
	current *approvalRole
	review  func(string) bool // Pure decision. Replace only between turns.
}

func (e *editor) propose(text string) kont.Expr[*approvalRole] {
	owner, worker := sess.New()
	draft := &approvalRole{endpoint: owner}
	decide := func(ready) kont.Expr[receipt] {
		// Both choices leave the editor responsible for the receipt.
		wait := sess.ExprRecvBind(sess.ExprCloseDone[receipt])
		if e.current == draft && e.review(text) {
			return sess.ExprSelectLThen(wait)
		}
		return sess.ExprSelectRThen(wait)
	}

	// Only a successful send supersedes the previous draft. Until then
	// the sender can discard the proposal without leaving a receive behind.
	job := &proposal{text: text, printer: worker}
	send := kont.ExprPerform(sess.Send[*proposal]{Value: job})
	return kont.ExprMap(send, func(struct{}) *approvalRole {
		_, draft.pending = sess.Step(sess.ExprRecvBind(decide))
		e.current = draft
		return draft
	})
}

type printer struct{ pages []string }

func (p *printer) accept() kont.Expr[*approvalRole] {
	receive := kont.ExprPerform(sess.Recv[*proposal]{})
	return kont.ExprMap(receive, func(job *proposal) *approvalRole {
		reply := func(r receipt) kont.Expr[receipt] {
			return sess.ExprSendThen(r, sess.ExprCloseDone(r))
		}
		role := sess.ExprSendThen(ready{}, sess.ExprOfferBranch(
			func() kont.Expr[receipt] {
				p.pages = append(p.pages, job.text)
				return reply(printed)
			},
			func() kont.Expr[receipt] { return reply(withdrawn) },
		))
		_, pending := sess.Step(role)
		return &approvalRole{endpoint: job.printer, pending: pending}
	})
}

// The editor can change reviewers without handing over the endpoint.
// One goroutine drives the editor and printer in separate turns.
func ExampleAdvance_approval() {
	outbox, inbox := sess.New()
	var press printer
	ed := editor{review: func(string) bool { return true }}

	// The printer checks an empty inbox. Keep its pending receive.
	_, receive := sess.Step(press.accept())
	_, receive, err := sess.Advance(inbox, receive)
	fmt.Println("waiting for a draft", iox.IsWouldBlock(err))

	// Each send has a free slot. Retry the receive after the first send.
	draft := sess.ExecExpr(outbox, ed.propose("proof"))
	worker, _, err := sess.Advance(inbox, receive)
	if err != nil {
		panic(err)
	}
	worker.turn() // Signal readiness and wait for a decision.
	fmt.Println("before review", press.pages)

	// The replacement reviewer approves only the final draft.
	ed.review = func(text string) bool { return text == "final" }
	draft.turn() // Withdraw and wait for the receipt.
	worker.turn()
	draft.turn()
	fmt.Println("proof", draft.result)

	final := sess.ExecExpr(outbox, ed.propose("final"))
	worker = sess.ExecExpr(inbox, press.accept())
	worker.turn()
	final.turn() // The print choice fits in the unused choice queue.

	// Cancellation cannot retract the queued choice. Collect its receipt.
	ed.current = nil
	worker.turn()
	final.turn()
	fmt.Println(final.result, press.pages)

	sess.Exec(outbox, sess.CloseDone(struct{}{}))
	sess.Exec(inbox, sess.CloseDone(struct{}{}))
	// Output:
	// waiting for a draft true
	// before review []
	// proof withdrawn
	// printed [final]
}
