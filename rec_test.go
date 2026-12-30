// ©Hayabusa Cloud Co., Ltd. 2026. All rights reserved.
// Use of this source code is governed by a MIT-style
// license that can be found in the LICENSE file.

package sess_test

import (
	"fmt"
	"testing"

	"code.hybscloud.com/kont"
	"code.hybscloud.com/sess"
)

func TestLoopCounter(t *testing.T) {
	// Counter protocol: send 0..4 via SelectR, then SelectL to close
	server := sess.Loop(0, func(acc int) kont.Eff[kont.Either[int, int]] {
		return sess.OfferBranch(
			func() kont.Eff[kont.Either[int, int]] {
				// closed
				return kont.Pure(kont.Right[int, int](acc))
			},
			func() kont.Eff[kont.Either[int, int]] {
				return sess.RecvBind(func(n int) kont.Eff[kont.Either[int, int]] {
					return kont.Pure(kont.Left[int, int](acc + n))
				})
			},
		)
	})

	client := sess.Loop(0, func(i int) kont.Eff[kont.Either[int, string]] {
		if i >= 5 {
			return sess.SelectLThen(
				sess.CloseDone(kont.Right[int, string]("done")),
			)
		}
		return sess.SelectRThen(
			sess.SendThen(i, kont.Pure(kont.Left[int, string](i+1))),
		)
	})

	clientResult, serverResult := sess.Run[string, int](client, server)
	if clientResult != "done" {
		t.Fatalf("client got %q, want %q", clientResult, "done")
	}
	// 0+1+2+3+4 = 10
	if serverResult != 10 {
		t.Fatalf("server got %d, want 10", serverResult)
	}
}

func TestLoopPingPong(t *testing.T) {
	// Ping-pong: client sends int, server echoes doubled, accumulate until >= 100
	// Client signals close (SelectL) when done, continue (SelectR) otherwise
	server := sess.Loop(struct{}{}, func(_ struct{}) kont.Eff[kont.Either[struct{}, string]] {
		return sess.RecvBind(func(n int) kont.Eff[kont.Either[struct{}, string]] {
			return sess.SendThen(n*2,
				sess.OfferBranch(
					func() kont.Eff[kont.Either[struct{}, string]] {
						return kont.Pure(kont.Right[struct{}, string]("finished"))
					},
					func() kont.Eff[kont.Either[struct{}, string]] {
						return kont.Pure(kont.Left[struct{}, string](struct{}{}))
					},
				),
			)
		})
	})

	client := sess.Loop(1, func(n int) kont.Eff[kont.Either[int, int]] {
		return sess.SendThen(n,
			sess.RecvBind(func(doubled int) kont.Eff[kont.Either[int, int]] {
				if doubled >= 100 {
					return sess.SelectLThen(
						sess.CloseDone(kont.Right[int, int](doubled)),
					)
				}
				return sess.SelectRThen(
					kont.Pure(kont.Left[int, int](doubled)),
				)
			}),
		)
	})

	clientResult, serverResult := sess.Run[int, string](client, server)
	// 1 → 2 → 4 → 8 → 16 → 32 → 64 → 128 (≥100)
	if clientResult != 128 {
		t.Fatalf("client got %d, want 128", clientResult)
	}
	if serverResult != "finished" {
		t.Fatalf("server got %q, want %q", serverResult, "finished")
	}
}

func TestLoopImmediateTermination(t *testing.T) {
	// Loop that terminates immediately (Right on first step)
	client := sess.Loop(0, func(_ int) kont.Eff[kont.Either[int, string]] {
		return sess.CloseDone(kont.Right[int, string]("immediate"))
	})

	server := sess.CloseDone("peer")

	clientResult, serverResult := sess.Run[string, string](client, server)
	if clientResult != "immediate" {
		t.Fatalf("client got %q, want %q", clientResult, "immediate")
	}
	if serverResult != "peer" {
		t.Fatalf("server got %q, want %q", serverResult, "peer")
	}
}

func TestLoopStepAnswer(t *testing.T) {
	type decision = kont.Either[int, int]
	loop := sess.Loop(1, func(state int) kont.Eff[decision] {
		stop := kont.Suspend(func(func(int) kont.Resumed) kont.Resumed {
			if state == 1 {
				return nil // The zero decision is Left(0).
			}
			return kont.Right[int](41)
		})
		// Each callback skips the 99 after the send has committed.
		return sess.SendThen(state, kont.Then(stop, kont.Pure(kont.Right[int](99))))
	})
	sender := kont.Map(loop, func(n int) int { return n + 1 })
	receiver := sess.RecvBind(func(first int) kont.Eff[int] {
		if first != 1 {
			t.Fatalf("initial state = %d, want 1", first)
		}
		return sess.RecvBind(sess.CloseDone[int])
	})

	result, state, cause := sess.RunError[string](sender, receiver)
	requireNoSessionThrow(t, cause)
	if result != kont.Right[string](42) || state != kont.Right[string](0) {
		t.Fatalf("role result = %v, next state = %v, want Right(42) and Right(0)", result, state)
	}
}

func TestLoopDeepPureStackSafe(t *testing.T) {
	const depth = 5000000
	protocol := sess.Loop(depth, func(i int) kont.Eff[kont.Either[int, int]] {
		if i == 0 {
			return kont.Pure(kont.Right[int, int](1))
		}
		return kont.Pure(kont.Left[int, int](i - 1))
	})
	result := kont.Handle(protocol, kont.HandleFunc[int](func(op kont.Operation) (kont.Resumed, bool) {
		t.Fatalf("unexpected effect in pure loop: %T", op)
		return nil, false
	}))
	if result != 1 {
		t.Fatalf("got %d, want 1", result)
	}
}

func TestExprLoopCounter(t *testing.T) {
	// Expr-world counter: send 0..4 via SelectR, then SelectL to close
	client := sess.ExprLoop(0, func(i int) kont.Expr[kont.Either[int, string]] {
		if i >= 5 {
			return sess.ExprSelectLThen(
				sess.ExprCloseDone(kont.Right[int, string]("done")),
			)
		}
		return sess.ExprSelectRThen(
			sess.ExprSendThen(i, kont.ExprReturn(kont.Left[int, string](i+1))),
		)
	})

	server := sess.ExprLoop(0, func(acc int) kont.Expr[kont.Either[int, int]] {
		return sess.ExprOfferBranch(
			func() kont.Expr[kont.Either[int, int]] {
				return kont.ExprReturn(kont.Right[int, int](acc))
			},
			func() kont.Expr[kont.Either[int, int]] {
				return sess.ExprRecvBind(func(n int) kont.Expr[kont.Either[int, int]] {
					return kont.ExprReturn(kont.Left[int, int](acc + n))
				})
			},
		)
	})

	clientResult, serverResult := sess.RunExpr[string, int](client, server)
	if clientResult != "done" {
		t.Fatalf("client got %q, want %q", clientResult, "done")
	}
	if serverResult != 10 {
		t.Fatalf("server got %d, want 10", serverResult)
	}
}

func TestExprLoopImmediateTermination(t *testing.T) {
	client := sess.ExprLoop(0, func(_ int) kont.Expr[kont.Either[int, string]] {
		return sess.ExprCloseDone(kont.Right[int, string]("immediate"))
	})

	server := sess.ExprCloseDone("peer")

	clientResult, serverResult := sess.RunExpr[string, string](client, server)
	if clientResult != "immediate" {
		t.Fatalf("client got %q, want %q", clientResult, "immediate")
	}
	if serverResult != "peer" {
		t.Fatalf("server got %q, want %q", serverResult, "peer")
	}
}

func TestExprLoopPureStep(t *testing.T) {
	// Pure loop: no effects at all, only ExprReturn
	result := kont.RunPure(sess.ExprLoop(0, func(i int) kont.Expr[kont.Either[int, string]] {
		if i >= 5 {
			return kont.ExprReturn(kont.Right[int, string](fmt.Sprintf("done:%d", i)))
		}
		return kont.ExprReturn(kont.Left[int, string](i + 1))
	}))
	if result != "done:5" {
		t.Fatalf("got %q, want %q", result, "done:5")
	}
}

func TestExprLoopPointerReturn(t *testing.T) {
	type choice = kont.Either[int, int]
	steps := 0
	loop := sess.ExprLoop(0, func(i int) kont.Expr[choice] {
		steps++
		value := kont.Left[int, int](i + 1)
		if i == 2 {
			value = kont.Right[int](42)
		}
		return kont.Expr[choice]{Value: value, Frame: &kont.ReturnFrame{}}
	})
	if steps != 3 {
		t.Fatalf("performed %d immediate steps, want 3", steps)
	}
	for range 2 {
		if got := kont.RunPure(loop); got != 42 || steps != 3 {
			t.Fatalf("got %d after %d steps, want 42 after 3", got, steps)
		}
	}
}

func TestExprLoopPreservesStepInput(t *testing.T) {
	type choice = kont.Either[int, int]
	frame := &kont.MapFrame[any, any]{
		F: func(v any) any {
			n, _ := v.(choice).GetLeft()
			return kont.Left[int, int](n + 1)
		},
		Next: kont.ReturnFrame{},
	}
	m := sess.ExprLoop(40, func(n int) kont.Expr[choice] {
		if n == 40 || n == 41 {
			return kont.Expr[choice]{Value: kont.Left[int, int](n), Frame: frame}
		}
		return kont.ExprReturn(kont.Right[int](n))
	})
	if n := kont.RunPure(m); n != 42 {
		t.Fatalf("got %d, want 42", n)
	}
}

func TestLoopNilResult(t *testing.T) {
	type choice = kont.Either[int, error]
	done := kont.Right[int, error](nil)
	cps := sess.Loop(0, func(int) kont.Eff[choice] { return kont.Pure(done) })
	if err, pending := kont.Step(cps); err != nil || pending != nil {
		t.Fatalf("Loop returned (%v, %v), want (nil, nil)", err, pending)
	}
	pure := sess.ExprLoop(0, func(int) kont.Expr[choice] { return kont.ExprReturn(done) })
	if err := kont.RunPure(pure); err != nil {
		t.Fatalf("pure loop returned %v", err)
	}
	ep, _ := sess.New()
	withClose := sess.ExprLoop(0, func(int) kont.Expr[choice] { return sess.ExprCloseDone(done) })
	if err := sess.ExecExpr(ep, withClose); err != nil {
		t.Fatalf("loop returned %v after Close", err)
	}
}

func TestExprLoopZeroStepContinues(t *testing.T) {
	type choice = kont.Either[int, string]
	// A bare nil returned by this frame is the zero choice, Left(0).
	frame := &kont.MapFrame[any, any]{F: func(any) any { return nil }, Next: kont.ReturnFrame{}}
	m := sess.ExprLoop(1, func(n int) kont.Expr[choice] {
		if n == 0 {
			return kont.ExprReturn(kont.Right[int]("done"))
		}
		return kont.Expr[choice]{Frame: frame}
	})
	if got := kont.RunPure(m); got != "done" {
		t.Fatalf("got %q, want done", got)
	}
}

func TestExprLoopDeepPureStackSafe(t *testing.T) {
	const depth = 5000000
	result := kont.RunPure(sess.ExprLoop(depth, func(i int) kont.Expr[kont.Either[int, int]] {
		if i == 0 {
			return kont.ExprReturn(kont.Right[int, int](1))
		}
		return kont.ExprReturn(kont.Left[int, int](i - 1))
	}))
	if result != 1 {
		t.Fatalf("got %d, want 1", result)
	}
}

func TestLoopUltraDeepMixedEffectPureStackSafe(t *testing.T) {
	const depth = 5000000
	const stride = 4096

	maxK := int64(depth / stride)
	expectedSum := int64(stride) * maxK * (maxK + 1) / 2

	client := sess.Loop(depth, func(i int) kont.Eff[kont.Either[int, string]] {
		if i == 0 {
			return sess.CloseDone(kont.Right[int, string]("done"))
		}
		if i%stride == 0 {
			return sess.SendThen(int64(i), kont.Pure(kont.Left[int, string](i-1)))
		}
		return kont.Pure(kont.Left[int, string](i - 1))
	})

	server := sess.Loop(struct {
		seen int
		sum  int64
	}{}, func(state struct {
		seen int
		sum  int64
	}) kont.Eff[kont.Either[struct {
		seen int
		sum  int64
	}, int64]] {
		if state.seen == int(maxK) {
			return sess.CloseDone(kont.Right[struct {
				seen int
				sum  int64
			}, int64](state.sum))
		}
		return sess.RecvBind(func(n int64) kont.Eff[kont.Either[struct {
			seen int
			sum  int64
		}, int64]] {
			return kont.Pure(kont.Left[struct {
				seen int
				sum  int64
			}, int64](struct {
				seen int
				sum  int64
			}{
				seen: state.seen + 1,
				sum:  state.sum + n,
			}))
		})
	})

	clientResult, serverResult := sess.Run[string, int64](client, server)
	if clientResult != "done" {
		t.Fatalf("client got %q, want %q", clientResult, "done")
	}
	if serverResult != expectedSum {
		t.Fatalf("sum got %d, want %d", serverResult, expectedSum)
	}
}

func TestExprLoopUltraDeepMixedEffectPureStackSafe(t *testing.T) {
	const depth = 5000000
	const stride = 4096

	maxK := int64(depth / stride)
	expectedSum := int64(stride) * maxK * (maxK + 1) / 2

	client := sess.ExprLoop(depth, func(i int) kont.Expr[kont.Either[int, string]] {
		if i == 0 {
			return sess.ExprCloseDone(kont.Right[int, string]("done"))
		}
		if i%stride == 0 {
			return sess.ExprSendThen(int64(i), kont.ExprReturn(kont.Left[int, string](i-1)))
		}
		return kont.ExprReturn(kont.Left[int, string](i - 1))
	})

	server := sess.ExprLoop(struct {
		seen int
		sum  int64
	}{}, func(state struct {
		seen int
		sum  int64
	}) kont.Expr[kont.Either[struct {
		seen int
		sum  int64
	}, int64]] {
		if state.seen == int(maxK) {
			return sess.ExprCloseDone(kont.Right[struct {
				seen int
				sum  int64
			}, int64](state.sum))
		}
		return sess.ExprRecvBind(func(n int64) kont.Expr[kont.Either[struct {
			seen int
			sum  int64
		}, int64]] {
			return kont.ExprReturn(kont.Left[struct {
				seen int
				sum  int64
			}, int64](struct {
				seen int
				sum  int64
			}{
				seen: state.seen + 1,
				sum:  state.sum + n,
			}))
		})
	})

	clientResult, serverResult := sess.RunExpr[string, int64](client, server)
	if clientResult != "done" {
		t.Fatalf("client got %q, want %q", clientResult, "done")
	}
	if serverResult != expectedSum {
		t.Fatalf("sum got %d, want %d", serverResult, expectedSum)
	}
}

func TestExprLoopPureTermination(t *testing.T) {
	// Mixed: effects in early iterations, pure Right on termination
	client := sess.ExprLoop(0, func(i int) kont.Expr[kont.Either[int, string]] {
		if i >= 2 {
			return kont.ExprReturn(kont.Right[int, string]("pure-done"))
		}
		return sess.ExprSendThen(i, kont.ExprReturn(kont.Left[int, string](i+1)))
	})

	server := sess.ExprRecvBind(func(a int) kont.Expr[int] {
		return sess.ExprRecvBind(func(b int) kont.Expr[int] {
			return sess.ExprCloseDone(a + b)
		})
	})

	clientResult, _ := sess.RunExpr[string, int](client, server)
	if clientResult != "pure-done" {
		t.Fatalf("client got %q, want %q", clientResult, "pure-done")
	}
}

func TestExprLoopStepping(t *testing.T) {
	skipRace(t)
	// Step through a simple loop: send 0, 1, 2 then close
	client := sess.ExprLoop(0, func(i int) kont.Expr[kont.Either[int, string]] {
		if i >= 3 {
			return sess.ExprCloseDone(kont.Right[int, string](fmt.Sprintf("sent %d", i)))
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

	epA, epB := sess.New()

	var clientResult string
	done := make(chan struct{})
	go func() {
		clientResult = execExpr(epA, client)
		close(done)
	}()
	serverResult := execExpr(epB, server)
	<-done

	if clientResult != "sent 3" {
		t.Fatalf("client got %q, want %q", clientResult, "sent 3")
	}
	// 0+1+2 = 3
	if serverResult != 3 {
		t.Fatalf("server got %d, want 3", serverResult)
	}
}
