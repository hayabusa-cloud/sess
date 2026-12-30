// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"fmt"
	"runtime"
	"testing"

	"code.hybscloud.com/iox"
	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

func requireNoSessionThrow[E any](t *testing.T, thrown *E) {
	t.Helper()
	if thrown != nil {
		t.Fatalf("expected nil session throw, got %v", *thrown)
	}
}

func requireSessionThrow[E comparable](t *testing.T, thrown *E, want E) {
	t.Helper()
	if thrown == nil {
		t.Fatal("expected non-nil session throw")
	}
	if *thrown != want {
		t.Fatalf("session throw got %v, want %v", *thrown, want)
	}
}

type errorExit struct {
	kont.Phantom[error]
	value  kont.Resumed
	resume bool
	raise  bool
}

func (op errorExit) DispatchError(ctx *kont.ErrorContext[string]) (kont.Resumed, bool) {
	if op.raise {
		ctx.Err, ctx.HasErr = "raised", true
	}
	return op.value, op.resume
}

func TestErrorRunnersHonorDispatchExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   errorExit
		want kont.Either[string, int]
	}{
		{"nil reply", errorExit{resume: true}, kont.Right[string](42)},
		{"nil exit", errorExit{}, kont.Left[string, int]("")},
		{"left", errorExit{value: kont.Left[string, int]("stop")}, kont.Left[string, int]("stop")},
		{"right", errorExit{value: kont.Right[string](7)}, kont.Right[string](7)},
		{"raised", errorExit{value: kont.Right[string](7), raise: true}, kont.Left[string, int]("raised")},
		{"raised with resume", errorExit{resume: true, raise: true}, kont.Left[string, int]("raised")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ep, _ := sess.New()
			after := func(error) int {
				if !tc.op.resume || tc.op.raise {
					t.Error("resumed after a terminal answer")
				}
				return 42
			}
			m := kont.Map(kont.Perform(tc.op), after)
			expr := func() kont.Expr[int] { return kont.ExprMap(kont.ExprPerform(tc.op), after) }
			if got := sess.ExecError[string](ep, m); got != tc.want {
				t.Errorf("ExecError = %v, want %v", got, tc.want)
			}
			if got := sess.ExecErrorExpr[string](ep, expr()); got != tc.want {
				t.Errorf("ExecErrorExpr = %v, want %v", got, tc.want)
			}
			_, pending := sess.StepError[string](expr())
			if pending == nil {
				t.Fatal("StepError skipped the operation")
			}
			got, next, err := sess.AdvanceError(ep, pending)
			if got != tc.want || next != nil || err != nil {
				t.Errorf("AdvanceError = (%v, %v, %v), want (%v, nil, nil)", got, next, err, tc.want)
			}
			if _, _, ok := pending.TryResume(nil); ok {
				t.Error("AdvanceError left the suspension live")
			}

			local, peer, thrown := sess.RunErrorExpr[string](expr(), sess.ExprCloseDone("done"))
			if local != tc.want {
				t.Errorf("RunErrorExpr = %v, want %v", local, tc.want)
			}
			if cause, failed := tc.want.GetLeft(); failed {
				requireSessionThrow(t, thrown, cause)
			} else {
				requireNoSessionThrow(t, thrown)
				if peer != kont.Right[string]("done") {
					t.Errorf("peer = %v, want Right(done)", peer)
				}
			}
		})
	}
}

type observeError struct {
	kont.Phantom[int]
	ctx    *kont.ErrorContext[string]
	answer kont.Resumed
	resume bool
}

func (op *observeError) DispatchError(ctx *kont.ErrorContext[string]) (kont.Resumed, bool) {
	op.ctx = ctx
	ctx.Err = "observed"
	return op.answer, op.resume
}

func TestErrorExitPreservesContext(t *testing.T) {
	ep, _ := sess.New()
	for _, answer := range []kont.Resumed{nil, kont.Left[string, int]("stop"), kont.Right[string](7)} {
		op := &observeError{answer: answer}
		want := kont.RunError[string](kont.Perform(op))
		cont := sess.ExecError[string](ep, kont.Perform(op))
		first := op.ctx
		expr := sess.ExecErrorExpr[string](ep, kont.ExprPerform(op))
		if cont != want || expr != want {
			t.Fatalf("got %v and %v, want %v", cont, expr, want)
		}
		if first == op.ctx {
			t.Fatal("independent runs shared an error context")
		}
		for _, ctx := range []*kont.ErrorContext[string]{first, op.ctx} {
			if ctx.HasErr || ctx.Err != "observed" {
				t.Errorf("answer %v changed the operation's context to %+v", answer, ctx)
			}
		}
	}
}

func TestErrorContextLifetime(t *testing.T) {
	ep, _ := sess.New()
	first, last := &observeError{answer: 1, resume: true}, &observeError{answer: kont.Right[string](7)}
	m := kont.Then(kont.Perform(first), kont.Perform(last))
	expr := func() kont.Expr[int] {
		return kont.ExprThen(kont.ExprPerform(first), kont.ExprPerform(last))
	}
	var previous *kont.ErrorContext[string]
	check := func(name string, got kont.Either[string, int], shared bool) {
		t.Helper()
		if got != kont.Right[string](7) || first.ctx == nil || last.ctx == nil ||
			first.ctx == previous || (first.ctx == last.ctx) != shared {
			t.Fatalf("%s = %v, contexts %p and %p, previous %p, want shared=%t", name, got, first.ctx, last.ctx, previous, shared)
		}
		previous = last.ctx
		first.ctx, last.ctx = nil, nil
	}
	check("ExecError", sess.ExecError[string](ep, m), true)
	check("ExecErrorExpr", sess.ExecErrorExpr[string](ep, expr()), true)

	left, _, thrown := sess.RunError[string](m, kont.Pure("peer"))
	requireNoSessionThrow(t, thrown)
	check("RunError", left, false)
	_, right, thrown := sess.RunErrorExpr[string](kont.ExprReturn("peer"), expr())
	requireNoSessionThrow(t, thrown)
	check("RunErrorExpr", right, false)

	_, pending := sess.StepError[string](sess.Reify(m))
	_, next, err := sess.AdvanceError(ep, pending)
	if err != nil || next == nil {
		t.Fatalf("first step = (%p, %v)", next, err)
	}
	got, next, err := sess.AdvanceError(ep, next)
	if err != nil || next != nil {
		t.Fatalf("last step = (%p, %v)", next, err)
	}
	check("AdvanceError", got, false)
}

func TestExecErrorContinuationAnswer(t *testing.T) {
	ep, peer := sess.New()
	var saved func(int) kont.Resumed
	body := kont.Shift(func(k func(int) kont.Resumed) kont.Resumed {
		saved = k
		if got := k(41); got != kont.Right[string](41) {
			t.Fatalf("continuation = %v, want Right(41)", got)
		}
		return kont.Left[string, int]("stop")
	})
	if got := sess.ExecError[string](ep, sess.SendThen(7, body)); got != kont.Left[string, int]("stop") {
		t.Fatalf("direct answer = %v, want Left(stop)", got)
	}
	if got := advanceOne(t, peer, kont.ExprPerform(sess.Recv[int]{})); got != 7 {
		t.Fatalf("queued value = %d, want 7", got)
	}
	if got := sess.ExecError[error](ep, kont.Pure(42)); got != kont.Right[error](42) {
		t.Fatalf("changed error type = %v, want Right(42)", got)
	}
	if got := saved(43); got != kont.Right[string](43) {
		t.Fatalf("saved continuation = %v, want Right(43)", got)
	}
	requireEmptyPayloadQueue(t, peer)
}

func TestErrorRunnerLocalAnswer(t *testing.T) {
	ep, _ := sess.New()
	role := kont.Suspend(func(func(int) kont.Resumed) kont.Resumed { return 41 })
	left, _, thrown := sess.RunError[string](role, kont.Pure("peer"))
	requireNoSessionThrow(t, thrown)
	if got := sess.ExecError[string](ep, sess.Reflect(sess.Reify(role))); got != left || got != kont.Right[string](41) {
		t.Fatalf("adapted ExecError = %v, RunError = %v, want Right(41)", got, left)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("ExecError accepted a raw int as its final Either")
		}
	}()
	sess.ExecError[string](ep, role)
}

func TestRunErrorCustomExitWithBlockedPeer(t *testing.T) {
	waiting := sess.RecvBind(func(v int) kont.Eff[int] {
		t.Fatal("resumed the waiting peer")
		return kont.Pure(v)
	})
	_, result, thrown := sess.RunError[string](waiting, kont.Perform(errorExit{}))
	requireSessionThrow(t, thrown, "")
	if result != kont.Left[string, error]("") {
		t.Fatalf("nil terminal answer = %v, want zero Left", result)
	}
}

func TestRunErrorSuccess(t *testing.T) {
	// Success path: no error thrown, result is Right
	client := sess.SendThen(42, sess.CloseDone("ok"))
	server := sess.RecvBind(func(n int) kont.Eff[string] {
		return sess.CloseDone(fmt.Sprintf("got %d", n))
	})

	clientResult, serverResult, thrown := sess.RunError[string, string, string](client, server)
	requireNoSessionThrow(t, thrown)
	if !clientResult.IsRight() {
		t.Fatalf("client expected Right, got Left")
	}
	cv, _ := clientResult.GetRight()
	if cv != "ok" {
		t.Fatalf("client got %q, want %q", cv, "ok")
	}
	if !serverResult.IsRight() {
		t.Fatalf("server expected Right, got Left")
	}
	sv, _ := serverResult.GetRight()
	if sv != "got 42" {
		t.Fatalf("server got %q, want %q", sv, "got 42")
	}
}

func TestRunErrorThrow(t *testing.T) {
	// Throw path: client throws, result is Left
	client := sess.SendThen(42,
		kont.ThrowError[string, string]("boom"),
	)
	server := sess.RecvBind(func(n int) kont.Eff[string] {
		return sess.CloseDone(fmt.Sprintf("got %d", n))
	})

	clientResult, _, thrown := sess.RunError[string, string, string](client, server)
	requireSessionThrow(t, thrown, "boom")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	errVal, _ := clientResult.GetLeft()
	if errVal != "boom" {
		t.Fatalf("client error got %q, want %q", errVal, "boom")
	}
}

func recoverAndSend() kont.Eff[string] {
	caught := kont.CatchError(
		kont.ThrowError[string, string]("fail"),
		func(e string) kont.Eff[string] { return kont.Pure("recovered: " + e) },
	)
	return kont.Bind(caught, func(s string) kont.Eff[string] {
		return sess.SendThen(s, sess.CloseDone(s))
	})
}

func requireRecovery(t *testing.T, peer *sess.Endpoint, result kont.Either[string, string]) {
	t.Helper()
	const want = "recovered: fail"
	if result != kont.Right[string](want) {
		t.Fatalf("sender returned %v, want Right(%q)", result, want)
	}
	if got := advanceOne(t, peer, kont.ExprPerform(sess.Recv[string]{})); got != want {
		t.Fatalf("received %q, want %q", got, want)
	}
	requireEmptyPayloadQueue(t, peer)
}

func TestExecErrorCatchRecovery(t *testing.T) {
	sender, peer := sess.New()
	result := sess.ExecError[string](sender, recoverAndSend())
	requireRecovery(t, peer, result)
}

func TestExecErrorExprCatchRecovery(t *testing.T) {
	sender, peer := sess.New()
	result := sess.ExecErrorExpr[string](sender, sess.Reify(recoverAndSend()))
	requireRecovery(t, peer, result)
}

func TestRunErrorCatchRecovery(t *testing.T) {
	client, server, thrown := sess.RunError[string](recoverAndSend(), sess.RecvBind(sess.CloseDone[string]))
	requireNoSessionThrow(t, thrown)
	want := kont.Right[string]("recovered: fail")
	if client != want || server != want {
		t.Fatalf("RunError returned (%v, %v), want (%v, %v)", client, server, want, want)
	}
}

func TestRunErrorExprSuccess(t *testing.T) {
	// Expr-world success path
	client := sess.ExprSendThen(42, sess.ExprCloseDone("ok"))
	server := sess.ExprRecvBind(func(n int) kont.Expr[string] {
		return sess.ExprCloseDone(fmt.Sprintf("got %d", n))
	})

	clientResult, serverResult, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireNoSessionThrow(t, thrown)
	if !clientResult.IsRight() {
		t.Fatalf("client expected Right, got Left")
	}
	cv, _ := clientResult.GetRight()
	if cv != "ok" {
		t.Fatalf("client got %q, want %q", cv, "ok")
	}
	if !serverResult.IsRight() {
		t.Fatalf("server expected Right, got Left")
	}
	sv, _ := serverResult.GetRight()
	if sv != "got 42" {
		t.Fatalf("server got %q, want %q", sv, "got 42")
	}
}

func TestRunErrorExprThrow(t *testing.T) {
	// Expr-world throw path
	client := sess.ExprSendThen(42,
		kont.ExprThrowError[string, string]("expr-boom"),
	)
	server := sess.ExprRecvBind(func(n int) kont.Expr[string] {
		return sess.ExprCloseDone(fmt.Sprintf("got %d", n))
	})

	clientResult, _, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireSessionThrow(t, thrown, "expr-boom")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	errVal, _ := clientResult.GetLeft()
	if errVal != "expr-boom" {
		t.Fatalf("client error got %q, want %q", errVal, "expr-boom")
	}
}

func TestRunErrorExprCatchRecovery(t *testing.T) {
	client, server, thrown := sess.RunErrorExpr[string](
		sess.Reify(recoverAndSend()),
		sess.ExprRecvBind(sess.ExprCloseDone[string]),
	)
	requireNoSessionThrow(t, thrown)
	want := kont.Right[string]("recovered: fail")
	if client != want || server != want {
		t.Fatalf("RunErrorExpr returned (%v, %v), want (%v, %v)", client, server, want, want)
	}
}

func TestRunErrorExprThrowKeepsBlockedPeerLocalResultUnresolved(t *testing.T) {
	client := kont.ExprThrowError[string, string]("boom")
	server := sess.ExprRecvBind(func(v int) kont.Expr[string] {
		return sess.ExprCloseDone(fmt.Sprintf("got %d", v))
	})

	clientResult, serverResult, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireSessionThrow(t, thrown, "boom")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	clientErr, _ := clientResult.GetLeft()
	if clientErr != "boom" {
		t.Fatalf("client error got %q, want %q", clientErr, "boom")
	}
	if !serverResult.IsLeft() {
		t.Fatalf("server expected zero Left while unresolved, got Right")
	}
	serverErr, _ := serverResult.GetLeft()
	if serverErr != "" {
		t.Fatalf("server unresolved peer result got %q, want zero-value left", serverErr)
	}
}

func TestRunErrorExprThrowFromServerKeepsBlockedPeerLocalResultUnresolved(t *testing.T) {
	client := sess.ExprRecvBind(func(v int) kont.Expr[string] {
		return sess.ExprCloseDone(fmt.Sprintf("got %d", v))
	})
	server := kont.ExprThrowError[string, string]("boom")

	clientResult, serverResult, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireSessionThrow(t, thrown, "boom")
	if !serverResult.IsLeft() {
		t.Fatalf("server expected Left, got Right")
	}
	serverErr, _ := serverResult.GetLeft()
	if serverErr != "boom" {
		t.Fatalf("server error got %q, want %q", serverErr, "boom")
	}
	if !clientResult.IsLeft() {
		t.Fatalf("client expected zero Left while unresolved, got Right")
	}
	clientErr, _ := clientResult.GetLeft()
	if clientErr != "" {
		t.Fatalf("client unresolved peer result got %q, want zero-value left", clientErr)
	}
}

func TestRunErrorExprBothSidesThrowUsesFirstObservedSessionThrow(t *testing.T) {
	client := kont.ExprThrowError[string, string]("left-boom")
	server := kont.ExprThrowError[string, string]("right-boom")

	clientResult, serverResult, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireSessionThrow(t, thrown, "left-boom")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	clientErr, _ := clientResult.GetLeft()
	if clientErr != "left-boom" {
		t.Fatalf("client error got %q, want %q", clientErr, "left-boom")
	}
	if !serverResult.IsLeft() {
		t.Fatalf("server expected zero Left while unresolved, got Right")
	}
	serverErr, _ := serverResult.GetLeft()
	if serverErr != "" {
		t.Fatalf("server unresolved peer result got %q, want zero-value left", serverErr)
	}
}

func TestRunErrorExprRetriesBlockedRecvUntilPeerSendSucceeds(t *testing.T) {
	client := sess.ExprRecvBind(func(n int) kont.Expr[string] {
		return sess.ExprCloseDone(fmt.Sprintf("got %d", n))
	})
	server := sess.ExprSendThen(42, sess.ExprCloseDone("peer"))

	clientResult, serverResult, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireNoSessionThrow(t, thrown)
	if !clientResult.IsRight() {
		t.Fatalf("client expected Right, got Left")
	}
	clientValue, _ := clientResult.GetRight()
	if clientValue != "got 42" {
		t.Fatalf("client got %q, want %q", clientValue, "got 42")
	}
	if !serverResult.IsRight() {
		t.Fatalf("server expected Right, got Left")
	}
	serverValue, _ := serverResult.GetRight()
	if serverValue != "peer" {
		t.Fatalf("server got %q, want %q", serverValue, "peer")
	}
}

func TestRunErrorExprRetriesBlockedRecvBeforeThrow(t *testing.T) {
	client := sess.ExprRecvBind(func(n int) kont.Expr[string] {
		return kont.ExprThrowError[string, string](fmt.Sprintf("boom %d", n))
	})
	server := sess.ExprSendThen(42, sess.ExprCloseDone("peer"))

	clientResult, serverResult, thrown := sess.RunErrorExpr[string, string, string](client, server)
	requireSessionThrow(t, thrown, "boom 42")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	clientErr, _ := clientResult.GetLeft()
	if clientErr != "boom 42" {
		t.Fatalf("client error got %q, want %q", clientErr, "boom 42")
	}
	if !serverResult.IsRight() {
		t.Fatalf("server expected Right, got Left")
	}
	serverValue, _ := serverResult.GetRight()
	if serverValue != "peer" {
		t.Fatalf("server got %q, want %q", serverValue, "peer")
	}
}

func TestStepErrorSuccess(t *testing.T) {
	sender, receiver := sess.New()
	_, send := sess.StepError[string](sess.ExprSendThen(42, kont.ExprReturn("ok")))
	_, recv := sess.StepError[string](sess.ExprRecvBind(func(n int) kont.Expr[string] {
		return kont.ExprReturn(fmt.Sprintf("got %d", n))
	}))
	if send == nil || recv == nil {
		t.Fatal("expected pending send and receive")
	}
	sent, next, err := sess.AdvanceError[string](sender, send)
	if got, ok := sent.GetRight(); !ok || got != "ok" || next != nil || err != nil {
		t.Fatalf("send returned (%v, %p, %v), want Right(ok) and completion", sent, next, err)
	}
	received, next, err := sess.AdvanceError[string](receiver, recv)
	if got, ok := received.GetRight(); !ok || got != "got 42" || next != nil || err != nil {
		t.Fatalf("receive returned (%v, %p, %v), want Right(got 42) and completion", received, next, err)
	}
}

func TestExecErrorExprThrowAfterSend(t *testing.T) {
	sender, peer := sess.New()
	protocol := sess.ExprSendThen(1, kont.ExprThrowError[string, string]("step-boom"))
	if got := sess.ExecErrorExpr[string](sender, protocol); got != kont.Left[string, string]("step-boom") {
		t.Fatalf("ExecErrorExpr returned %v, want Left(step-boom)", got)
	}
	if got := advanceOne(t, peer, kont.ExprPerform(sess.Recv[int]{})); got != 1 {
		t.Fatalf("received %d after throw, want 1", got)
	}
	requireEmptyPayloadQueue(t, peer)
}

func TestStepErrorThrow(t *testing.T) {
	const cause = "step-boom"
	protocol := kont.ExprMap(kont.ExprThrowError[string, int](cause), func(n int) int {
		t.Fatal("resumed past Throw")
		return n
	})
	_, pending := sess.StepError[string](protocol)
	if pending == nil {
		t.Fatal("StepError completed before yielding Throw")
	}
	if op, ok := pending.Op().(kont.Throw[string]); !ok || op.Err != cause {
		t.Fatalf("StepError yielded %v, want Throw(%q)", pending.Op(), cause)
	}
	ep, _ := sess.New()
	result, next, err := sess.AdvanceError[string](ep, pending)
	if msg, ok := result.GetLeft(); !ok || msg != cause || next != nil || err != nil {
		t.Fatalf("AdvanceError got (%v, %v, %v), want Left(%q) and completion", result, next, err, cause)
	}
	if _, _, ok := pending.TryResume(0); ok {
		t.Fatal("AdvanceError did not discard the Throw suspension")
	}
}

func TestAdvanceErrorWouldBlock(t *testing.T) {
	sender, receiver := sess.New()
	_, pending := sess.StepError[string](kont.ExprPerform(sess.Recv[int]{}))
	_, retry, err := sess.AdvanceError[string](receiver, pending)
	if !iox.IsWouldBlock(err) || retry != pending {
		t.Fatalf("empty receive returned (%p, %v), want original suspension and backpressure", retry, err)
	}
	advanceOne(t, sender, kont.ExprPerform(sess.Send[int]{Value: 99}))
	result, next, err := sess.AdvanceError[string](receiver, retry)
	if got, ok := result.GetRight(); !ok || got != 99 || next != nil || err != nil {
		t.Fatalf("receive retry returned (%v, %p, %v), want Right(99) and completion", result, next, err)
	}
}

func TestAdvanceErrorUnhandledPanics(t *testing.T) {
	// AdvanceError with bogus operation panics
	type bogus struct{ kont.Phantom[int] }

	protocol := kont.ExprPerform(bogus{})
	wrapped := kont.ExprMap(protocol, func(n int) kont.Either[string, int] {
		return kont.Right[string, int](n)
	})

	_, susp := kont.StepExpr(wrapped)
	if susp == nil {
		t.Fatal("expected suspension")
	}

	ep, _ := sess.New()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic for unhandled effect")
		}
		msg, ok := r.(string)
		if !ok || msg != "sess: unhandled effect in AdvanceError" {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()
	sess.AdvanceError[string](ep, susp)
}

func TestExecErrorDispatchUnhandledPanics(t *testing.T) {
	// ExecError with bogus operation panics (sessionErrorHandler.Dispatch)
	type bogus struct{ kont.Phantom[int] }

	ep, _ := sess.New()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic for unhandled effect")
		}
		msg, ok := r.(string)
		if !ok || msg != "sess: unhandled effect in SessionErrorHandler" {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()
	sess.ExecError[string](ep, kont.Perform(bogus{}))
}

func TestLoopWithError(t *testing.T) {
	// Combined Loop + Error: loop sends values, throws when reaching a limit
	client := sess.Loop(0, func(i int) kont.Eff[kont.Either[int, string]] {
		if i >= 3 {
			return kont.ThrowError[string, kont.Either[int, string]]("limit")
		}
		return sess.SendThen(i, kont.Pure(kont.Left[int, string](i+1)))
	})

	server := sess.RecvBind(func(a int) kont.Eff[int] {
		return sess.RecvBind(func(b int) kont.Eff[int] {
			return sess.RecvBind(func(c int) kont.Eff[int] {
				return sess.CloseDone(a + b + c)
			})
		})
	})

	clientResult, _, thrown := sess.RunError[string, string, int](client, server)
	requireSessionThrow(t, thrown, "limit")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	errVal, _ := clientResult.GetLeft()
	if errVal != "limit" {
		t.Fatalf("client error got %q, want %q", errVal, "limit")
	}
}

func TestExprLoopWithError(t *testing.T) {
	// Combined ExprLoop + Error: loop sends values, throws when reaching a limit
	client := sess.ExprLoop(0, func(i int) kont.Expr[kont.Either[int, string]] {
		if i >= 3 {
			return kont.ExprThrowError[string, kont.Either[int, string]]("limit")
		}
		return sess.ExprSendThen(i, kont.ExprReturn(kont.Left[int, string](i+1)))
	})

	server := sess.ExprRecvBind(func(a int) kont.Expr[int] {
		return sess.ExprRecvBind(func(b int) kont.Expr[int] {
			return sess.ExprRecvBind(func(c int) kont.Expr[int] {
				return sess.ExprCloseDone(a + b + c)
			})
		})
	})

	clientResult, _, thrown := sess.RunErrorExpr[string, string, int](client, server)
	requireSessionThrow(t, thrown, "limit")
	if !clientResult.IsLeft() {
		t.Fatalf("client expected Left, got Right")
	}
	errVal, _ := clientResult.GetLeft()
	if errVal != "limit" {
		t.Fatalf("client error got %q, want %q", errVal, "limit")
	}
}

func TestExecErrorSingleEndpoint(t *testing.T) {
	skipRace(t)
	// execError on a single endpoint
	epA, epB := sess.New()

	done := make(chan struct{})
	go func() {
		sess.Exec(epB, sess.RecvBind(func(n int) kont.Eff[string] {
			return sess.CloseDone(fmt.Sprintf("got %d", n))
		}))
		close(done)
	}()

	result := sess.ExecError[string](epA, sess.SendThen(7, sess.CloseDone("ok")))
	<-done

	if !result.IsRight() {
		t.Fatalf("expected Right, got Left")
	}
	rv, _ := result.GetRight()
	if rv != "ok" {
		t.Fatalf("got %q, want %q", rv, "ok")
	}
}

func TestExecErrorExprCatchAnswer(t *testing.T) {
	for _, branch := range []string{"body", "recovery"} {
		t.Run(branch, func(t *testing.T) {
			role := func(answer kont.Resumed) kont.Eff[int] {
				stop := kont.Suspend(func(func(int) kont.Resumed) kont.Resumed { return answer })
				inner := kont.Then(stop, kont.Pure(99))
				body := inner
				if branch == "recovery" {
					body = kont.ThrowError[string, int]("fail")
				}
				caught := kont.CatchError(body, func(string) kont.Eff[int] { return inner })
				return kont.Bind(caught, func(v int) kont.Eff[int] {
					return sess.SendThen(v, kont.Pure(42))
				})
			}

			sender, peer := sess.New()
			m := role(kont.Right[string](41))
			if got := sess.ExecErrorExpr[string](sender, sess.Reify(m)); got != kont.Right[string](42) {
				t.Fatalf("role returned %v, want Right(42)", got)
			}
			if got := advanceOne(t, peer, kont.ExprPerform(sess.Recv[int]{})); got != 41 {
				t.Fatalf("received %d, want 41", got)
			}
			requireEmptyPayloadQueue(t, peer)

			defer func() {
				got := recover()
				if _, ok := got.(*runtime.TypeAssertionError); !ok {
					t.Errorf("raw int panic = %v, want a type assertion error", got)
				}
			}()
			sess.ExecErrorExpr[string](sender, sess.Reify(role(41)))
		})
	}
}

func TestExecErrorExprReifiedLocalAnswer(t *testing.T) {
	sender, receiver := sess.New()
	stop := kont.Suspend(func(func(int) kont.Resumed) kont.Resumed { return 41 })
	next := sess.SendThen(8, kont.Pure(42))
	role := sess.SendThen(7, kont.Then(stop, next))

	if got := sess.ExecErrorExpr[string](sender, sess.Reify(role)); got != kont.Right[string](41) {
		t.Fatalf("ExecErrorExpr = %v, want Right(41)", got)
	}
	if got := advanceOne(t, receiver, kont.ExprPerform(sess.Recv[int]{})); got != 7 {
		t.Fatalf("received %d, want 7", got)
	}
	requireEmptyPayloadQueue(t, receiver)
}

func TestExecErrorExprSingleEndpoint(t *testing.T) {
	skipRace(t)
	// execErrorExpr on a single endpoint
	epA, epB := sess.New()

	done := make(chan struct{})
	go func() {
		execExpr(epB, sess.ExprRecvBind(func(n int) kont.Expr[string] {
			return sess.ExprCloseDone(fmt.Sprintf("got %d", n))
		}))
		close(done)
	}()

	result := sess.ExecErrorExpr[string](epA, sess.ExprSendThen(7, sess.ExprCloseDone("ok")))
	<-done

	if !result.IsRight() {
		t.Fatalf("expected Right, got Left")
	}
	rv, _ := result.GetRight()
	if rv != "ok" {
		t.Fatalf("got %q, want %q", rv, "ok")
	}
}

func TestExecErrorCatchSuccess(t *testing.T) {
	skipRace(t)
	epA, epB := sess.New()

	done := make(chan struct{})
	go func() {
		sess.Exec(epB, sess.RecvBind(func(s string) kont.Eff[string] {
			return sess.CloseDone(s)
		}))
		close(done)
	}()

	body := kont.Pure[string]("ok")
	caught := kont.CatchError[string](body, func(e string) kont.Eff[string] {
		return kont.Pure("caught: " + e)
	})
	protocol := kont.Bind(caught, func(s string) kont.Eff[string] {
		return sess.SendThen(s, sess.CloseDone(s))
	})

	result := sess.ExecError[string](epA, protocol)
	<-done

	if !result.IsRight() {
		t.Fatalf("expected Right, got Left")
	}
	rv, _ := result.GetRight()
	if rv != "ok" {
		t.Fatalf("got %q, want %q", rv, "ok")
	}
}

func TestStepErrorPureReturn(t *testing.T) {
	ep, _ := sess.New()
	for _, frame := range []kont.Frame{kont.ReturnFrame{}, &kont.ReturnFrame{}} {
		m := kont.Expr[int]{Value: 42, Frame: frame}
		if got := sess.ExecErrorExpr[string](ep, m); got != kont.Right[string](42) {
			t.Fatalf("%T: ExecErrorExpr = %v, want Right(42)", frame, got)
		}
		if got, h := sess.StepError[string](m); got != kont.Right[string](42) || h != nil {
			t.Fatalf("%T: StepError = (%v, %v), want (Right(42), nil)", frame, got, h)
		}
	}
}

func TestErrorRunnersPreserveFrameInput(t *testing.T) {
	addOne := &kont.MapFrame[any, any]{
		F:    func(v any) any { return v.(int) + 1 },
		Next: kont.ReturnFrame{},
	}
	m := kont.Expr[int]{Value: 41, Frame: addOne}

	ep, _ := sess.New()
	if n, ok := sess.ExecErrorExpr[string](ep, m).GetRight(); !ok || n != 42 {
		t.Fatalf("ExecErrorExpr got (%d, %t), want Right(42)", n, ok)
	}
	result, pending := sess.StepError[string](m)
	if n, ok := result.GetRight(); !ok || n != 42 || pending != nil {
		t.Fatalf("StepError got (%d, %t, %v), want Right(42) and completion", n, ok, pending)
	}
	left, right, thrown := sess.RunErrorExpr[string](m, kont.ExprReturn("peer"))
	n, ok := left.GetRight()
	peer, peerOK := right.GetRight()
	if thrown != nil || !ok || n != 42 || !peerOK || peer != "peer" {
		t.Fatalf("RunErrorExpr got (%v, %v, %v), want Right(42), Right(peer) and no throw", left, right, thrown)
	}
}

func TestErrorRunnersNormalNil(t *testing.T) {
	ep, _ := sess.New()
	m := kont.Suspend(func(func(int) kont.Resumed) kont.Resumed { return nil })
	if n, ok := sess.ExecError[string](ep, m).GetRight(); !ok || n != 0 {
		t.Fatalf("ExecError got (%d, %t), want Right(0)", n, ok)
	}
	if err, ok := sess.ExecErrorExpr[string](ep, sess.ExprCloseDone[error](nil)).GetRight(); !ok || err != nil {
		t.Fatalf("ExecErrorExpr got (%v, %t), want Right(nil)", err, ok)
	}
	frame := &kont.MapFrame[any, any]{F: func(any) any { return nil }, Next: kont.ReturnFrame{}}
	result, pending := sess.StepError[string](kont.Expr[int]{Value: 1, Frame: frame})
	if n, ok := result.GetRight(); !ok || n != 0 || pending != nil {
		t.Fatalf("StepError got (%d, %t, %v), want Right(0) and completion", n, ok, pending)
	}
}

func TestErrorRunnersNilThrow(t *testing.T) {
	ep, _ := sess.New()
	result := sess.ExecError[error](ep, kont.ThrowError[error, int](nil))
	if err, ok := result.GetLeft(); !ok || err != nil {
		t.Fatalf("ExecError got (%v, %t), want Left(nil)", err, ok)
	}
	zero := kont.Left[error, int](nil)
	failed, completed, thrown := sess.RunErrorExpr[error](kont.ExprThrowError[error, int](nil), kont.ExprReturn("peer"))
	if thrown == nil || *thrown != nil || failed != zero || completed != kont.Right[error]("peer") {
		t.Fatalf("RunErrorExpr got (%v, %v, %v), want Left(nil), Right(peer) and a reported nil throw", failed, completed, thrown)
	}

	// Both local results look alike when the peer was waiting and the cause is nil.
	waiting, failed, thrown := sess.RunError[error](kont.Perform(sess.Recv[int]{}), kont.ThrowError[error, int](nil))
	if thrown == nil || *thrown != nil || waiting != zero || failed != zero {
		t.Fatalf("RunError got (%v, %v, %v), want two zero results and a reported nil throw", waiting, failed, thrown)
	}
}

func TestAdvanceErrorCatchStepping(t *testing.T) {
	caught := kont.CatchError(kont.Pure("ok"), func(reason string) kont.Eff[string] {
		return kont.Pure("caught: " + reason)
	})
	_, pending := sess.StepError[string](sess.Reify(caught))
	if pending == nil {
		t.Fatal("expected a pending Catch")
	}
	ep, _ := sess.New()
	got, next, err := sess.AdvanceError(ep, pending)
	if err != nil || next != nil || got != kont.Right[string]("ok") {
		t.Fatalf("AdvanceError = (%v, %p, %v), want (Right(ok), nil, nil)", got, next, err)
	}
}

func TestAdvanceErrorCatchContexts(t *testing.T) {
	read := &observeError{answer: 1, resume: true}
	fail := &observeError{answer: kont.Left[string, int]("missing")}
	retry := &observeError{answer: 2, resume: true}
	done := &observeError{answer: kont.Right[string](42)}
	body := kont.Then(kont.Perform(read), kont.Perform(fail))
	caught := kont.CatchError(body, func(reason string) kont.Eff[int] {
		if reason != "missing" {
			t.Fatalf("caught %q, want missing", reason)
		}
		return kont.Then(kont.Perform(retry), kont.Perform(done))
	})
	role := kont.Map(caught, func(n int) string { return fmt.Sprint(n) })
	_, pending := sess.StepError[string](sess.Reify(role))
	if pending == nil || read.ctx != nil {
		t.Fatal("expected Catch to be pending before the body ran")
	}
	if _, ok := pending.Op().(kont.Catch[string, int]); !ok {
		t.Fatalf("StepError yielded %T, want Catch[string, int]", pending.Op())
	}
	ep, _ := sess.New()
	got, next, err := sess.AdvanceError(ep, pending)
	if err != nil || next != nil || got != kont.Right[string]("42") {
		t.Fatalf("AdvanceError = (%v, %p, %v), want (Right(42), nil, nil)", got, next, err)
	}
	if read.ctx == nil || read.ctx != fail.ctx {
		t.Fatalf("body contexts = %p and %p, want one shared context", read.ctx, fail.ctx)
	}
	if retry.ctx == nil || retry.ctx != done.ctx || retry.ctx == read.ctx {
		t.Fatalf("recovery contexts = %p and %p, want one context distinct from %p", retry.ctx, done.ctx, read.ctx)
	}
}
