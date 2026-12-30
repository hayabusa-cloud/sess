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
	price, status, cause := sess.RunErrorExpr[string](receive, send)
	requireNoSessionThrow(t, cause)
	if price != kont.Right[string](7) || status != kont.Right[string]("done") {
		t.Fatalf("after final Right = %v, %v", price, status)
	}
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
	sent, last, cause := sess.RunErrorExpr[string](send, recv)
	requireNoSessionThrow(t, cause)
	if sent != kont.Right[string]("sent") || last != kont.Right[string](5) {
		t.Fatalf("after retry = %v, %v", sent, last)
	}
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
