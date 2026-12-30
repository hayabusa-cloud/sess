// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess

import (
	"sync"

	"code.hybscloud.com/iox"
	"code.hybscloud.com/kont"
)

type errorDispatcher[E any] interface {
	DispatchError(*kont.ErrorContext[E]) (kont.Resumed, bool)
}

func dispatchError[E any](op errorDispatcher[E], ctx *kont.ErrorContext[E]) (kont.Resumed, bool) {
	v, resume := op.DispatchError(ctx)
	return v, resume && !ctx.HasErr
}

func errorAnswer[E, R any](ctx *kont.ErrorContext[E], v kont.Resumed) kont.Either[E, R] {
	if ctx.HasErr {
		return kont.Left[E, R](ctx.Err)
	}
	return resultOrZero[kont.Either[E, R]](v)
}

// A handler exit can supply nil. Keep the decision separate from the
// answer until kont has discarded the rest of the computation.
type errorRun struct {
	right   kont.Erased // stateless rightCont[E, R] for a Cont role
	context kont.Erased // *kont.ErrorContext[E] after the first error operation
	answer  kont.Resumed
	stopped bool
}

var errorRuns = sync.Pool{New: func() any { return new(errorRun) }}

func (r *errorRun) release() {
	// Operations can retain their contexts. Keep only the stateless function.
	*r = errorRun{right: r.right}
	errorRuns.Put(r)
}

// Include E in the type even though the result is erased. A continuation
// saved by a Shift callback must keep its answer type across later runs.
type rightCont[E, R any] func(R) kont.Resumed

func (h sessionErrorHandler[E]) continuation[R any]() rightCont[E, R] {
	k, ok := h.right.(rightCont[E, R])
	if !ok {
		k = func(v R) kont.Resumed { return kont.Right[E](v) }
		h.right = k
	}
	return k
}

type sessionErrorHandler[E any] struct {
	ctx *sessionContext
	*errorRun
}

func newErrorHandler[E any](ep *Endpoint) sessionErrorHandler[E] {
	return sessionErrorHandler[E]{&ep.ctx, errorRuns.Get().(*errorRun)}
}

func (h sessionErrorHandler[E]) errorContext() *kont.ErrorContext[E] {
	return h.context.(*kont.ErrorContext[E])
}

func (h sessionErrorHandler[E]) Dispatch(op kont.Operation) (kont.Resumed, bool) {
	if sop, ok := op.(sessionDispatcher); ok {
		return dispatchWait(h.ctx, sop), true
	}
	eop, ok := op.(errorDispatcher[E])
	if !ok {
		panic("sess: unhandled effect in SessionErrorHandler")
	}
	if h.context == nil {
		h.context = new(kont.ErrorContext[E])
	}
	v, resume := dispatchError(eop, h.errorContext())
	if resume {
		return v, true
	}
	h.answer, h.stopped = v, true
	return nil, false
}

// ExecError runs a [kont.Eff] protocol on an existing endpoint.
// It waits on [iox.ErrWouldBlock] using [iox.Backoff] on the calling goroutine.
//
// A normal return produces Right. A matching [kont.Throw] produces Left.
// Use [Local] to supply a typed reply or raise an error at dispatch.
// As in [kont.RunError], a [kont.Shift] or [kont.Suspend] callback that
// ends the role without calling its continuation must return a final
// [kont.Either] or nil for Right of the zero value of R. Any other answer
// panics. For a callback that returns R directly, see [ExecErrorExpr].
//
// ExecError uses one [kont.ErrorContext] for the error operations it
// handles directly. [kont.CatchError] runs its body and recovery in
// separate contexts.
//
// At role level, DispatchError returns (reply, true) to resume the operation
// or (answer, false) to finish the role. The answer must be a
// [kont.Either][E, R] or nil for its zero value (Left). A raised error
// takes precedence. The runner leaves the context as the operation set it.
func ExecError[E, R any](ep *Endpoint, protocol kont.Eff[R]) kont.Either[E, R] {
	h := newErrorHandler[E](ep)
	defer h.release()
	// A Shift callback can inspect the Right supplied by its continuation.
	// Start once, then let Handle drive any effects from that invocation.
	start := protocol(h.continuation[R]())
	if result, ok := start.(kont.Either[E, R]); ok {
		return result
	}
	answer := kont.Handle(kont.Pure(start), h)
	if h.stopped {
		return errorAnswer[E, R](h.errorContext(), h.answer)
	}
	if answer == nil {
		var zero R
		return kont.Right[E](zero)
	}
	return answer.(kont.Either[E, R])
}

// ExecErrorExpr is the [kont.Expr] form of [ExecError].
//
// If a [kont.Shift] or [kont.Suspend] callback ends the role by returning
// R directly, use ExecErrorExpr[E](ep, Reify(role)). Apply [Reify] to the
// complete role on each run so the callback can skip later operations.
//
// [kont.CatchError] still runs its body and recovery separately with
// [kont.RunError]. A callback that ends either computation early supplies
// its final [kont.Either] or nil. On success the enclosing role continues.
func ExecErrorExpr[E, R any](ep *Endpoint, protocol kont.Expr[R]) kont.Either[E, R] {
	if isReturnFrame(protocol.Frame) {
		return kont.Right[E](protocol.Value)
	}
	h := newErrorHandler[E](ep)
	defer h.release()
	r := kont.HandleExpr(protocol, h)
	if h.stopped {
		return errorAnswer[E, R](h.errorContext(), h.answer)
	}
	return kont.Right[E](r)
}

// RunError applies [Reify] and [StepError] to each role in argument order.
// A callback that ends a role without calling its continuation supplies
// that role's local value. Inside [kont.CatchError], the body and recovery
// follow the answer rules of [kont.RunError].
// RunError uses a fresh [kont.ErrorContext] for each direct error dispatch.
// The [Result] follows argument order. As in [RunErrorExpr], a queue
// deadlock causes a panic.
func RunError[E, A, B any](a kont.Eff[A], b kont.Eff[B]) Result[E, A, B] {
	var p rolePair[kont.Either[E, A], kont.Either[E, B]]
	defer p.discard()
	p.resultA, p.suspA = StepError[E](Reify(a))
	p.resultB, p.suspB = StepError[E](Reify(b))
	epA, epB := New()
	return runErrorPair("RunError", &p, epA, epB)
}

// RunErrorExpr runs both protocols on a fresh endpoint pair. The calling
// goroutine drives both roles. As in [AdvanceError], each error operation
// the runner dispatches directly gets a fresh [kont.ErrorContext].
//
// A final Right ends only that role. Its peer can still use queued messages.
// The first final Left stops the pair and supplies [Result.Cause]. The
// runner preserves a successful peer's value and discards a pending peer.
// [Result.First] reports on a and [Result.Second] reports on b.
//
// As in [RunExpr], RunErrorExpr panics if every unfinished role waits
// on a queue for a full round without progress.
func RunErrorExpr[E, A, B any](a kont.Expr[A], b kont.Expr[B]) Result[E, A, B] {
	epA, epB := New()
	var p rolePair[kont.Either[E, A], kont.Either[E, B]]
	defer p.discard()
	p.resultA, p.suspA = StepError[E](a)
	p.resultB, p.suspB = StepError[E](b)
	return runErrorPair("RunErrorExpr", &p, epA, epB)
}

func runErrorPair[E, A, B any](runner string, p *rolePair[kont.Either[E, A], kont.Either[E, B]], epA, epB *Endpoint) Result[E, A, B] {
	var bo iox.Backoff
	for p.suspA != nil || p.suspB != nil {
		var pass pairPass
		if p.suspA != nil {
			var err error
			p.resultA, p.suspA, err = advanceError(runner, epA, p.suspA, &pass)
			if err == nil {
				if p.suspA == nil && p.resultA.IsLeft() {
					cause, _ := p.resultA.GetLeft()
					peer, status := peerResult(p.resultB, p.suspB != nil)
					return Result[E, A, B]{cause: cause, firstStatus: Failed, second: peer, secondStatus: status}
				}
				pass.progress = true
			}
		}
		if p.suspB != nil {
			var err error
			p.resultB, p.suspB, err = advanceError(runner, epB, p.suspB, &pass)
			if err == nil {
				if p.suspB == nil && p.resultB.IsLeft() {
					cause, _ := p.resultB.GetLeft()
					peer, status := peerResult(p.resultA, p.suspA != nil)
					return Result[E, A, B]{cause: cause, secondStatus: Failed, first: peer, firstStatus: status}
				}
				pass.progress = true
			}
		}
		if pass.progress {
			bo.Reset()
		} else {
			pass.wait(&bo, p.suspA == nil, p.suspB == nil)
		}
	}
	first, _ := p.resultA.GetRight()
	second, _ := p.resultB.GetRight()
	return Result[E, A, B]{first: first, second: second}
}

// At the first failure, any peer that already finished must have succeeded.
func peerResult[E, R any](result kont.Either[E, R], pending bool) (R, RoleStatus) {
	if pending {
		var zero R
		return zero, Discarded
	}
	value, _ := result.GetRight()
	return value, Succeeded
}

// StepError runs a protocol to its first return or operation. A return yields
// Right(result) and a nil suspension. For an operation, including [kont.Throw],
// ignore the result and pass the suspension to [AdvanceError]. A call to
// [kont.CatchError] exposes a single [kont.Catch] to the driver.
func StepError[E, R any](protocol kont.Expr[R]) (kont.Either[E, R], *kont.Suspension[kont.Either[E, R]]) {
	if isReturnFrame(protocol.Frame) {
		return kont.Right[E](protocol.Value), nil
	}
	frame := enterExpr(protocol, rightFrame[E, R]{})
	return kont.StepExpr(kont.ExprSuspend[kont.Either[E, R]](frame))
}

type rightFrame[E, R any] struct{ kont.ReturnFrame }

func (rightFrame[E, R]) Unwind(v kont.Erased) (kont.Erased, kont.Frame) {
	return kont.Right[E](resultOrZero[R](v)), kont.ReturnFrame{}
}

// AdvanceError tries one suspended operation on the endpoint. On
// [iox.ErrWouldBlock] it returns the same suspension for retry. A successful
// step may yield another operation. Read the [kont.Either] only when the
// returned suspension is nil. Follow the ownership rules of [Advance].
// Reusing a consumed suspension can repeat a queue action or error callback.
//
// AdvanceError passes a fresh [kont.ErrorContext] to the suspended error
// operation. [kont.Catch] runs its body and any recovery within this
// call, each with its own context.
//
// At role level, a matching [kont.Throw] or a terminal DispatchError answer
// discards the suspension and returns the result described by [ExecError].
func AdvanceError[E, R any](ep *Endpoint, susp *kont.Suspension[kont.Either[E, R]]) (kont.Either[E, R], *kont.Suspension[kont.Either[E, R]], error) {
	return advanceError("AdvanceError", ep, susp, nil)
}

func advanceError[E, R any](runner string, ep *Endpoint, susp *kont.Suspension[kont.Either[E, R]], pass *pairPass) (kont.Either[E, R], *kont.Suspension[kont.Either[E, R]], error) {
	// Session ops: non-blocking dispatch
	op := susp.Op()
	if sop, ok := op.(sessionDispatcher); ok {
		v, err := sop.DispatchSession(&ep.ctx)
		if err != nil {
			if pass != nil {
				pass.refused(v, err)
			}
			var zero kont.Either[E, R]
			return zero, susp, err
		}
		result, next := susp.Resume(v)
		return result, next, nil
	}
	// Error ops: eager dispatch
	if eop, ok := op.(errorDispatcher[E]); ok {
		var ctx kont.ErrorContext[E]
		v, resume := dispatchError(eop, &ctx)
		if resume {
			result, next := susp.Resume(v)
			return result, next, nil
		}
		susp.Discard()
		return errorAnswer[E, R](&ctx, v), nil, nil
	}
	panic("sess: unhandled effect in " + runner)
}
