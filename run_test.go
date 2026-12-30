// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"testing"

	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

func TestPairedRunnersBlockedAfterPeerReturn(t *testing.T) {
	const (
		first  = "sess: first role blocked after second role finished"
		second = "sess: second role blocked after first role finished"
	)
	for _, tc := range []struct {
		name string
		want string
		run  func()
	}{
		{"Run/empty choice", first, func() {
			sess.Run(kont.Perform(sess.Offer{}), sess.CloseDone(1))
		}},
		{"RunExpr/full payload lane", second, func() {
			send := sess.ExprCloseDone(1)
			for i := range 5 {
				send = sess.ExprSendThen(i, send)
			}
			sess.RunExpr(kont.ExprReturn(0), send)
		}},
		{"RunError/skipped send", first, func() {
			exit := errorExit{value: kont.Right[string](41)}
			send := kont.Then(kont.Perform(exit), sess.SendThen(7, kont.Pure(42)))
			sess.RunError[string](sess.RecvBind(sess.CloseDone[int]), send)
		}},
		{"RunErrorExpr/full choice lane", second, func() {
			selects := sess.ExprCloseDone(1)
			for range 5 {
				selects = sess.ExprSelectLThen(selects)
			}
			sess.RunErrorExpr[string](kont.ExprReturn(0), selects)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != tc.want {
					t.Fatalf("panic = %v, want %q", got, tc.want)
				}
			}()
			tc.run()
		})
	}
}

func TestPairedRunnersDrainAfterPeerReturn(t *testing.T) {
	// The receive blocks before the other role's last operation in this pass.
	got, _ := sess.Run(kont.Perform(sess.Recv[int]{}), kont.Perform(sess.Send[int]{Value: 42}))
	if got != 42 {
		t.Fatalf("last send = %d, want 42", got)
	}

	// Delay the offer so the sender finishes with both outputs queued.
	delay := sess.Local[string, int]{Eval: func() kont.Either[string, int] {
		return kont.Right[string](0)
	}}
	receive := sess.ExprOfferBranch(func() kont.Expr[int] {
		return sess.ExprRecvBind(sess.ExprCloseDone[int])
	}, func() kont.Expr[int] { return sess.ExprCloseDone(-1) })
	for range 3 {
		receive = kont.ExprThen(kont.ExprPerform(delay), receive)
	}
	exit := errorExit{value: kont.Right[string]("done")}
	finish := kont.ExprThen(kont.ExprPerform(exit), kont.ExprReturn("skipped"))
	send := sess.ExprSelectLThen(sess.ExprSendThen(7, finish))
	requireValues(t, sess.RunErrorExpr[string](receive, send), 7, "done")
}

func TestPairedRunnersBothRolesBlocked(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func()
	}{
		{"Run/two receives", func() {
			sess.Run(kont.Perform(sess.Recv[int]{}), kont.Perform(sess.Recv[int]{}))
		}},
		{"RunExpr/receive and offer", func() {
			sess.RunExpr(kont.ExprPerform(&sess.Recv[int]{}), kont.ExprPerform(sess.Offer{}))
		}},
		{"RunError/full payload lanes", func() {
			send := sess.CloseDone(0)
			for i := range 5 {
				send = sess.SendThen(i, send)
			}
			sess.RunError[string](send, send)
		}},
		{"RunErrorExpr/full choice lanes", func() {
			left, right := sess.ExprCloseDone(0), sess.ExprCloseDone(1)
			for range 5 {
				left = sess.ExprSelectLThen(left)
				right = sess.ExprSelectRThen(right)
			}
			sess.RunErrorExpr[string](left, right)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				const want = "sess: both roles blocked on session queues"
				if got := recover(); got != want {
					t.Fatalf("panic = %v, want %q", got, want)
				}
			}()
			tc.run()
		})
	}
}

func TestPairedRunnersRetryFullQueue(t *testing.T) {
	// The fifth send blocks just before the receiver frees the first slot.
	send := sess.ExprCloseDone("sent")
	for i := 5; i > 0; i-- {
		send = sess.ExprSendThen(i, send)
	}
	recv := sess.ExprRecvBind(sess.ExprCloseDone[int])
	for range 4 {
		recv = kont.ExprThen(kont.ExprPerform(sess.Recv[int]{}), recv)
	}
	delay := sess.Local[string, int]{Eval: func() kont.Either[string, int] {
		return kont.Right[string](0)
	}}
	for range 4 {
		recv = kont.ExprThen(kont.ExprPerform(delay), recv)
	}
	requireValues(t, sess.RunErrorExpr[string](send, recv), "sent", 5)
}

func TestPairedRunnersDrainFullQueues(t *testing.T) {
	// Both queues fill on the fourth round. Each role can now receive.
	exchange := func(base int) kont.Eff[int] {
		role := sess.RecvBind(sess.CloseDone[int])
		for range 3 {
			role = kont.Then(kont.Perform(sess.Recv[int]{}), role)
		}
		for i := 4; i > 0; i-- {
			role = sess.SendThen(base+i, role)
		}
		return role
	}
	a, b := sess.Run(exchange(10), exchange(20))
	if a != 24 || b != 14 {
		t.Fatalf("last messages = (%d, %d), want (24, 14)", a, b)
	}
}

func TestPairedRunnersDiscardOnStartupPanic(t *testing.T) {
	const abort = "second role stopped"
	frame := kont.MapFrame[int, int]{F: func(int) int { panic(abort) }, Next: kont.ReturnFrame{}}
	second := kont.Expr[int]{Frame: frame.AsFrame()}
	for _, tc := range []struct {
		name string
		run  func(kont.Expr[int])
	}{
		{"Run", func(first kont.Expr[int]) {
			sess.Run(sess.Reflect(first), sess.Reflect(second))
		}},
		{"RunExpr", func(first kont.Expr[int]) {
			sess.RunExpr(first, second)
		}},
		{"RunError", func(first kont.Expr[int]) {
			sess.RunError[string](sess.Reflect(first), sess.Reflect(second))
		}},
		{"RunErrorExpr", func(first kont.Expr[int]) {
			sess.RunErrorExpr[string](first, second)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A copy of a pending Reify shares the same one-shot invocation.
			suffix := sess.Reify(kont.Perform(sess.Recv[int]{}))
			func() {
				defer func() {
					if got := recover(); got != abort {
						t.Fatalf("panic = %v, want %q", got, abort)
					}
				}()
				tc.run(sess.ExprSendThen(1, suffix))
			}()
			requireDiscardedSuffix(t, suffix)
		})
	}
}

func TestPairedRunnersDiscardAfterProgress(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(kont.Expr[int], kont.Expr[int]) sess.Result[string, int, int]
	}{
		{"RunError", func(a, b kont.Expr[int]) sess.Result[string, int, int] {
			return sess.RunError[string](sess.Reflect(a), sess.Reflect(b))
		}},
		{"RunErrorExpr", sess.RunErrorExpr[string, int, int]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// In either order the receiver gets one message before the sender
			// throws. Only its new suspension owns the reified suffix.
			roles := func() (sender, receiver, suffix kont.Expr[int]) {
				sender = sess.ExprSendThen(1, kont.ExprThrowError[string, int]("stop"))
				suffix = sess.Reify(kont.Perform(sess.Recv[int]{}))
				receiver = sess.ExprRecvBind(func(n int) kont.Expr[int] {
					if n != 1 {
						t.Fatalf("received %d, want 1", n)
					}
					// Both resume and discard consume the suffix. Only resume runs the map.
					reply := kont.ExprMap(kont.ExprPerform(sess.Send[int]{Value: 2}), func(ack struct{}) struct{} {
						t.Error("resumed the pending reply after peer failure")
						return ack
					})
					return kont.ExprThen(reply, suffix)
				})
				return sender, receiver, suffix
			}
			send, recv, suffix := roles()
			requireFailure(t, tc.run(send, recv), "stop", sess.Failed, sess.Discarded)
			requireDiscardedSuffix(t, suffix)

			send, recv, suffix = roles()
			requireFailure(t, tc.run(recv, send), "stop", sess.Discarded, sess.Failed)
			requireDiscardedSuffix(t, suffix)
		})
	}
}

func requireDiscardedSuffix(t *testing.T, suffix kont.Expr[int]) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("pending suffix was still usable after discard")
		}
	}()
	if _, pending := sess.Step(suffix); pending != nil {
		pending.Discard()
	}
}

func TestPairedRunnersUnhandledEffectAfterSend(t *testing.T) {
	// A string throw is unhandled both without an error handler and
	// with a handler for a different type.
	send := sess.SendThen(1, kont.ThrowError[string, int]("stop"))
	recv := kont.Perform(sess.Recv[int]{})
	for _, tc := range []struct {
		name string
		run  func()
	}{
		{"Run", func() { sess.Run(send, recv) }},
		{"RunExpr", func() { sess.RunExpr(sess.Reify(send), sess.Reify(recv)) }},
		{"RunError", func() { sess.RunError[int](send, recv) }},
		{"RunErrorExpr", func() { sess.RunErrorExpr[int](sess.Reify(send), sess.Reify(recv)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if got, want := recover(), "sess: unhandled effect in "+tc.name; got != want {
					t.Fatalf("panic = %v, want %q", got, want)
				}
			}()
			tc.run()
		})
	}
}
