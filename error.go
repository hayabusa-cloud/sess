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

// RunError applies [Reify] to each role before calling [RunErrorExpr].
// A callback that ends a role without calling its continuation supplies
// that role's local value. Inside [kont.CatchError], the body and recovery
// follow the answer rules of [kont.RunError].
// RunError uses a fresh [kont.ErrorContext] for each direct error dispatch.
// Check the third result before reading either role's result. As in
// [RunErrorExpr], it panics on a queue deadlock.
func RunError[E, A, B any](a kont.Eff[A], b kont.Eff[B]) (kont.Either[E, A], kont.Either[E, B], *E) {
	return RunErrorExpr[E](Reify(a), Reify(b))
}

// RunErrorExpr runs both protocols on a fresh endpoint pair. The calling
// goroutine drives both roles. As in [AdvanceError], each error operation
// the runner dispatches directly gets a fresh [kont.ErrorContext].
//
// The first role to finish with Left ends the session. The third result
// points to that error, even if its value is zero. A nil pointer means
// both roles succeeded.
//
// Check this pointer before interpreting either local result. A peer that
// already finished keeps its Right result. If the peer is still pending,
// the runner discards its suspension and returns the zero [kont.Either]
// for that peer. This value also reports Left.
//
// A final Right ends only that role. Its peer can still use queued messages.
// As in [RunExpr], RunErrorExpr panics if every unfinished role waits
// on a queue for a full round without progress.
func RunErrorExpr[E, A, B any](a kont.Expr[A], b kont.Expr[B]) (kont.Either[E, A], kont.Either[E, B], *E) {
	epA, epB := New()
	resultA, suspA := StepError[E, A](a)
	resultB, suspB := StepError[E, B](b)

	defer func() { discardPair(suspA, suspB) }()

	var bo iox.Backoff
	for suspA != nil || suspB != nil {
		var pass pairPass
		if suspA != nil {
			var err error
			resultA, suspA, err = advanceError(epA, suspA, &pass)
			if err == nil {
				if suspA == nil && resultA.IsLeft() {
					errVal, _ := resultA.GetLeft()
					return resultA, resultB, &errVal
				}
				pass.progress = true
			}
		}
		if suspB != nil {
			var err error
			resultB, suspB, err = advanceError(epB, suspB, &pass)
			if err == nil {
				if suspB == nil && resultB.IsLeft() {
					errVal, _ := resultB.GetLeft()
					return resultA, resultB, &errVal
				}
				pass.progress = true
			}
		}
		if pass.progress {
			bo.Reset()
		} else {
			pass.wait(&bo, suspA == nil, suspB == nil)
		}
	}
	return resultA, resultB, nil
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
// returned suspension is nil. As with [Advance], one owner serializes
// attempts with discard.
//
// AdvanceError passes a fresh [kont.ErrorContext] to the suspended error
// operation. [kont.Catch] runs its body and any recovery within this
// call, each with its own context.
//
// At role level, a matching [kont.Throw] or a terminal DispatchError answer
// discards the suspension and returns the result described by [ExecError].
func AdvanceError[E, R any](ep *Endpoint, susp *kont.Suspension[kont.Either[E, R]]) (kont.Either[E, R], *kont.Suspension[kont.Either[E, R]], error) {
	return advanceError(ep, susp, nil)
}

func advanceError[E, R any](ep *Endpoint, susp *kont.Suspension[kont.Either[E, R]], pass *pairPass) (kont.Either[E, R], *kont.Suspension[kont.Either[E, R]], error) {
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
	panic("sess: unhandled effect in AdvanceError")
}
