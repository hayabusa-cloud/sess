// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"testing"

	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

func TestRunCloseOnlyRaceSafe(t *testing.T) {
	left, right := sess.Run(
		sess.CloseDone("left"),
		sess.CloseDone("right"),
	)
	if left != "left" {
		t.Fatalf("left got %q, want %q", left, "left")
	}
	if right != "right" {
		t.Fatalf("right got %q, want %q", right, "right")
	}
}

func TestRunErrorCloseOnlyRaceSafe(t *testing.T) {
	pair := sess.RunError[string](sess.CloseDone("left"), sess.CloseDone("right"))
	requireValues(t, pair, "left", "right")
}

func TestExecReflectCloseOnlyRaceSafe(t *testing.T) {
	ep, _ := sess.New()
	result := sess.Exec(ep, sess.Reflect(sess.ExprCloseDone("ok")))
	if result != "ok" {
		t.Fatalf("got %q, want %q", result, "ok")
	}
}

func TestExecErrorExprCloseOnlyRaceSafe(t *testing.T) {
	ep, _ := sess.New()
	result := sess.ExecErrorExpr[string](ep, sess.ExprCloseDone("ok"))
	if !result.IsRight() {
		t.Fatal("expected Right, got Left")
	}
	value, _ := result.GetRight()
	if value != "ok" {
		t.Fatalf("got %q, want %q", value, "ok")
	}
}

func TestExecErrorPureThrowRaceSafe(t *testing.T) {
	ep, _ := sess.New()
	result := sess.ExecError[string](ep, kont.ThrowError[string, int]("boom"))
	if !result.IsLeft() {
		t.Fatal("expected Left, got Right")
	}
	value, _ := result.GetLeft()
	if value != "boom" {
		t.Fatalf("got %q, want %q", value, "boom")
	}
}

func TestContStepOpsRaceSafe(t *testing.T) {
	t.Run("send", func(t *testing.T) {
		ep, _ := sess.New()
		_, susp := sess.Step(sess.Reify(sess.SendThen(1, sess.CloseDone("done"))))
		if susp == nil || susp.Op() != (sess.Send[int]{Value: 1}) {
			t.Fatal("expected Send(1)")
		}
		_, next, err := sess.Advance(ep, susp)
		if err != nil {
			t.Fatal(err)
		}
		requireCloseResult(t, ep, next, "done")
	})

	t.Run("recv", func(t *testing.T) {
		receiver, sender := sess.New()
		_, recv := kont.Step(sess.RecvBind(func(n int) kont.Eff[int] {
			return sess.CloseDone(n + 1)
		}))
		retry := requireBlocked(t, receiver, recv)
		advanceOne(t, sender, kont.ExprPerform(sess.Send[int]{Value: 41}))
		result, next, err := sess.Advance(receiver, retry)
		if err != nil || result != 0 {
			t.Fatalf("receive before Close = (%d, %v), want (0, nil)", result, err)
		}
		requireCloseResult(t, receiver, next, 42)
	})

	for _, tc := range []struct {
		branch     string
		choice     kont.Operation
		selectRole kont.Eff[string]
	}{
		{"left", sess.SelectL{}, sess.SelectLThen(sess.CloseDone("left"))},
		{"right", sess.SelectR{}, sess.SelectRThen(sess.CloseDone("right"))},
	} {
		t.Run("select-offer-"+tc.branch, func(t *testing.T) {
			sender, receiver := sess.New()
			_, offer := sess.Step(sess.Reify(sess.OfferBranch(
				func() kont.Eff[string] { return sess.CloseDone("left") },
				func() kont.Eff[string] { return sess.CloseDone("right") },
			)))
			if offer == nil || offer.Op() != (sess.Offer{}) {
				t.Fatal("expected Offer")
			}
			retry := requireBlocked(t, receiver, offer)
			_, selectOp := sess.Step(sess.Reify(tc.selectRole))
			if selectOp == nil || selectOp.Op() != tc.choice {
				t.Fatalf("expected %T", tc.choice)
			}
			_, closing, err := sess.Advance(sender, selectOp)
			if err != nil {
				t.Fatal(err)
			}
			requireCloseResult(t, sender, closing, tc.branch)

			result, next, err := sess.Advance(receiver, retry)
			if err != nil || result != "" {
				t.Fatalf("offer before Close = (%q, %v), want an empty result and nil error", result, err)
			}
			requireCloseResult(t, receiver, next, tc.branch)
		})
	}
}

// Supply replies directly to check the expression independently of the queues.
func checkExprReply[O interface {
	kont.Op[O, A]
	comparable
}, A any, R comparable](t *testing.T, role kont.Expr[R], op O, reply A, want R) {
	t.Helper()
	_, pending := sess.Step(role)
	if pending == nil || pending.Op() != op {
		t.Fatalf("expected pending %#v", op)
	}
	result, closing := pending.Resume(reply)
	var zero R
	if result != zero || closing == nil || closing.Op() != (sess.Close{}) {
		t.Fatalf("reply to %T returned (%v, %p), want a zero result and pending Close", op, result, closing)
	}
	got, next := closing.Resume(struct{}{})
	if next != nil || got != want {
		t.Fatalf("close returned (%v, %p), want (%v, nil)", got, next, want)
	}
}

func TestExprStepAndResumeRaceSafe(t *testing.T) {
	t.Run("send", func(t *testing.T) {
		role := sess.ExprSendThen(1, sess.ExprCloseDone("done"))
		checkExprReply(t, role, sess.Send[int]{Value: 1}, struct{}{}, "done")
	})
	t.Run("recv", func(t *testing.T) {
		role := sess.ExprRecvBind(func(n int) kont.Expr[int] { return sess.ExprCloseDone(n + 1) })
		checkExprReply(t, role, sess.Recv[int]{}, 41, 42)
	})
	t.Run("select-left", func(t *testing.T) {
		role := sess.ExprSelectLThen(sess.ExprCloseDone("left"))
		checkExprReply(t, role, sess.SelectL{}, struct{}{}, "left")
	})
	t.Run("select-right", func(t *testing.T) {
		role := sess.ExprSelectRThen(sess.ExprCloseDone("right"))
		checkExprReply(t, role, sess.SelectR{}, struct{}{}, "right")
	})
	offer := func() kont.Expr[string] {
		return sess.ExprOfferBranch(
			func() kont.Expr[string] { return sess.ExprCloseDone("left") },
			func() kont.Expr[string] { return sess.ExprCloseDone("right") },
		)
	}
	t.Run("offer-left", func(t *testing.T) {
		checkExprReply(t, offer(), sess.Offer{}, kont.Left[struct{}, struct{}](struct{}{}), "left")
	})
	t.Run("offer-right", func(t *testing.T) {
		checkExprReply(t, offer(), sess.Offer{}, kont.Right[struct{}](struct{}{}), "right")
	})
}

func TestAdvanceWouldBlockRaceSafe(t *testing.T) {
	checkFull := func(t *testing.T, role kont.Expr[struct{}]) {
		t.Helper()
		ep, _ := sess.New()
		_, pending := sess.Step(role)
		for i := range 4 {
			_, next, err := sess.Advance(ep, pending)
			if err != nil || next == nil {
				t.Fatalf("advance %d returned (%p, %v), want another operation", i+1, next, err)
			}
			pending = next
		}
		if !requireBlocked(t, ep, pending).TryDiscard() {
			t.Fatal("full queue consumed the pending operation")
		}
	}
	t.Run("send-full", func(t *testing.T) {
		role := sess.ExprCloseDone(struct{}{})
		for i := 5; i > 0; i-- {
			role = sess.ExprSendThen(i, role)
		}
		checkFull(t, role)
	})
	t.Run("select-left-full", func(t *testing.T) {
		role := sess.ExprCloseDone(struct{}{})
		for range 5 {
			role = sess.ExprSelectLThen(role)
		}
		checkFull(t, role)
	})
	t.Run("select-right-full", func(t *testing.T) {
		role := sess.ExprCloseDone(struct{}{})
		for range 5 {
			role = sess.ExprSelectRThen(role)
		}
		checkFull(t, role)
	})
	t.Run("offer-empty", func(t *testing.T) {
		ep, _ := sess.New()
		_, offer := sess.Step(sess.Reify(sess.OfferBranch(
			func() kont.Eff[string] { return sess.CloseDone("left") },
			func() kont.Eff[string] { return sess.CloseDone("right") },
		)))
		if !requireBlocked(t, ep, offer).TryDiscard() {
			t.Fatal("empty queue consumed the pending offer")
		}
	})
}

func TestLoopEffectfulCloseOnlyRaceSafe(t *testing.T) {
	ep, _ := sess.New()
	result := sess.Exec(ep, sess.Loop(0, func(i int) kont.Eff[kont.Either[int, int]] {
		if i == 0 {
			return sess.CloseDone(kont.Left[int, int](1))
		}
		return kont.Pure(kont.Right[int, int](i))
	}))
	if result != 1 {
		t.Fatalf("got %d, want 1", result)
	}
}

func TestExprLoopEffectfulCloseOnlyRaceSafe(t *testing.T) {
	ep, _ := sess.New()
	result, susp := sess.Step(sess.ExprLoop(0, func(i int) kont.Expr[kont.Either[int, int]] {
		if i == 0 {
			return sess.ExprCloseDone(kont.Left[int, int](1))
		}
		return kont.ExprReturn(kont.Right[int, int](i))
	}))
	if result != 0 {
		t.Fatalf("got %d, want 0 before close", result)
	}
	if susp == nil {
		t.Fatal("expected close suspension")
	}
	if _, ok := susp.Op().(sess.Close); !ok {
		t.Fatalf("expected Close, got %T", susp.Op())
	}
	result, susp, err := sess.Advance(ep, susp)
	if err != nil {
		t.Fatalf("advance close: %v", err)
	}
	if susp != nil {
		t.Fatal("expected completion")
	}
	if result != 1 {
		t.Fatalf("got %d, want 1", result)
	}
}

func TestExprLoopEffectfulRightCloseOnlyRaceSafe(t *testing.T) {
	ep, _ := sess.New()
	result, susp := sess.Step(sess.ExprLoop(0, func(int) kont.Expr[kont.Either[int, int]] {
		return sess.ExprCloseDone(kont.Right[int, int](7))
	}))
	if result != 0 {
		t.Fatalf("got %d, want 0 before close", result)
	}
	if susp == nil {
		t.Fatal("expected close suspension")
	}
	result, susp, err := sess.Advance(ep, susp)
	if err != nil {
		t.Fatalf("advance close: %v", err)
	}
	if susp != nil {
		t.Fatal("expected completion")
	}
	if result != 7 {
		t.Fatalf("got %d, want 7", result)
	}
}
