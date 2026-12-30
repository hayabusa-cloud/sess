// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess

import (
	"code.hybscloud.com/iox"
	"code.hybscloud.com/kont"
)

// Run creates a session pair, runs both Cont-world protocols, and returns
// both results. It interleaves the roles on the calling goroutine.
// As in [RunExpr], it panics on a queue deadlock.
func Run[A, B any](a kont.Eff[A], b kont.Eff[B]) (A, B) {
	resultA, suspA := kont.Step(a)
	resultB, suspB := kont.Step(b)
	epA, epB := New()
	return runPair(epA, epB, resultA, suspA, resultB, suspB)
}

// RunExpr creates a session pair, runs both Expr-world protocols, and
// returns both results. It interleaves the roles on the calling goroutine.
// Once one role finishes, the other can still drain queued messages.
// RunExpr panics if every unfinished role waits on a queue for a full
// round without progress. Only these two roles can change the queues.
func RunExpr[A, B any](a kont.Expr[A], b kont.Expr[B]) (A, B) {
	epA, epB := New()
	resultA, suspA := Step[A](a)
	resultB, suspB := Step[B](b)
	return runPair(epA, epB, resultA, suspA, resultB, suspB)
}

func runPair[A, B any](epA, epB *Endpoint, resultA A, suspA *kont.Suspension[A], resultB B, suspB *kont.Suspension[B]) (A, B) {
	var bo iox.Backoff
	defer func() { discardPair(suspA, suspB) }()

	sopA := pendingDispatcher(suspA)
	sopB := pendingDispatcher(suspB)

	for suspA != nil || suspB != nil {
		var pass pairPass
		if suspA != nil {
			if v, ok := pass.dispatch(&epA.ctx, sopA); ok {
				resultA, suspA = suspA.Resume(v)
				sopA = pendingDispatcher(suspA)
				pass.progress = true
			}
		}
		if suspB != nil {
			if v, ok := pass.dispatch(&epB.ctx, sopB); ok {
				resultB, suspB = suspB.Resume(v)
				sopB = pendingDispatcher(suspB)
				pass.progress = true
			}
		}
		if pass.progress {
			bo.Reset()
		} else {
			pass.wait(&bo, suspA == nil, suspB == nil)
		}
	}
	return resultA, resultB
}

type pairPass struct {
	progress  bool
	transient bool
}

func (p *pairPass) dispatch(ctx *sessionContext, sop sessionDispatcher) (kont.Resumed, bool) {
	v, err := sop.DispatchSession(ctx)
	if err == nil {
		return v, true
	}
	p.refused(v, err)
	return nil, false
}

func (p *pairPass) refused(v kont.Resumed, err error) {
	requireWouldBlock(err)
	if _, queue := v.(queueWait); !queue {
		p.transient = true
	}
}

// Only an idle pass is conclusive. The second role can unblock the first
// and finish in the same turn. A transient refusal can clear on its own.
func (p pairPass) wait(bo *iox.Backoff, firstDone, secondDone bool) {
	if p.transient {
		bo.Wait()
		return
	}
	if firstDone {
		panic("sess: second role blocked after first role finished")
	}
	if secondDone {
		panic("sess: first role blocked after second role finished")
	}
	panic("sess: both roles blocked on session queues")
}

func discardPair[A, B any](a *kont.Suspension[A], b *kont.Suspension[B]) {
	if a != nil {
		a.Discard()
	}
	if b != nil {
		b.Discard()
	}
}

// A completed role can release its last operation while its peer continues.
func pendingDispatcher[R any](susp *kont.Suspension[R]) sessionDispatcher {
	if susp == nil {
		return nil
	}
	sop, ok := susp.Op().(sessionDispatcher)
	if !ok {
		panic("sess: unhandled effect in RunExpr")
	}
	return sop
}
