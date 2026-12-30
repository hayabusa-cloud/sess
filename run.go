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
	var p rolePair[A, B]
	defer p.discard()
	p.resultA, p.suspA = kont.Step(a)
	p.resultB, p.suspB = kont.Step(b)
	epA, epB := New()
	return p.run("Run", epA, epB)
}

// RunExpr creates a session pair, runs both Expr-world protocols, and
// returns both results. It interleaves the roles on the calling goroutine.
// Once one role finishes, the other can still drain queued messages.
// RunExpr panics if every unfinished role waits on a queue for a full
// round without progress. Only these two roles can change the queues.
func RunExpr[A, B any](a kont.Expr[A], b kont.Expr[B]) (A, B) {
	epA, epB := New()
	var p rolePair[A, B]
	defer p.discard()
	p.resultA, p.suspA = Step(a)
	p.resultB, p.suspB = Step(b)
	return p.run("RunExpr", epA, epB)
}

// The pair owns each suspension as soon as its role yields it. Starting
// the second role can panic while the first is already suspended.
type rolePair[A, B any] struct {
	resultA A
	resultB B
	suspA   *kont.Suspension[A]
	suspB   *kont.Suspension[B]
}

func (p *rolePair[A, B]) discard() {
	if p.suspA != nil {
		p.suspA.Discard()
	}
	if p.suspB != nil {
		p.suspB.Discard()
	}
}

func (p *rolePair[A, B]) run(runner string, epA, epB *Endpoint) (A, B) {
	var bo iox.Backoff

	sopA := pendingDispatcher(runner, p.suspA)
	sopB := pendingDispatcher(runner, p.suspB)

	for p.suspA != nil || p.suspB != nil {
		var pass pairPass
		if p.suspA != nil {
			if v, ok := pass.dispatch(&epA.ctx, sopA); ok {
				p.resultA, p.suspA = p.suspA.Resume(v)
				sopA = pendingDispatcher(runner, p.suspA)
				pass.progress = true
			}
		}
		if p.suspB != nil {
			if v, ok := pass.dispatch(&epB.ctx, sopB); ok {
				p.resultB, p.suspB = p.suspB.Resume(v)
				sopB = pendingDispatcher(runner, p.suspB)
				pass.progress = true
			}
		}
		if pass.progress {
			bo.Reset()
		} else {
			pass.wait(&bo, p.suspA == nil, p.suspB == nil)
		}
	}
	return p.resultA, p.resultB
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

// A completed role can release its last operation while its peer continues.
func pendingDispatcher[R any](runner string, susp *kont.Suspension[R]) sessionDispatcher {
	if susp == nil {
		return nil
	}
	sop, ok := susp.Op().(sessionDispatcher)
	if !ok {
		panic("sess: unhandled effect in " + runner)
	}
	return sop
}
