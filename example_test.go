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

// Wait for a reply before reusing the shared buffer.
func ExampleRun() {
	buf := []byte("ping")
	client := sess.SendThen(buf, sess.RecvBind(func(struct{}) kont.Eff[string] {
		copy(buf, "pong")
		return sess.CloseDone(string(buf))
	}))
	server := sess.RecvBind(func(data []byte) kont.Eff[string] {
		message := string(data)
		return sess.SendThen(struct{}{}, sess.CloseDone(message))
	})

	reused, received := sess.Run(client, server)
	fmt.Println(received, reused)
	// Output: ping pong
}

// Each left choice introduces one integer. The two queues fill independently.
func ExampleAdvance_backpressure() {
	sender, receiver := sess.New()
	item := func(n int) kont.Eff[struct{}] {
		return sess.SelectLThen(kont.Perform(sess.Send[int]{Value: n}))
	}
	for n := 1; n <= 4; n++ {
		sess.Exec(sender, item(n))
	}

	_, choice := kont.Step(item(5))
	_, pending, err := sess.Advance(sender, choice)
	fmt.Printf("choice blocked=%t same=%t\n", iox.IsWouldBlock(err), pending == choice)

	// Offer frees a choice slot. The fifth payload still has to wait.
	branch := sess.Exec(receiver, kont.Perform(sess.Offer{}))
	_, send, err := sess.Advance(sender, pending)
	fmt.Printf("left=%t send pending=%t err=%v\n", branch.IsLeft(), send != nil, err)
	_, pending, err = sess.Advance(sender, send)
	fmt.Printf("send blocked=%t same=%t\n", iox.IsWouldBlock(err), pending == send)

	first := sess.Exec(receiver, kont.Perform(sess.Recv[int]{}))
	_, next, err := sess.Advance(sender, pending)
	fmt.Printf("item complete=%t err=%v\n", next == nil, err)

	values := []int{first}
	for range 4 {
		sess.Exec(receiver, kont.Perform(sess.Offer{}))
		values = append(values, sess.Exec(receiver, kont.Perform(sess.Recv[int]{})))
	}
	fmt.Println(values)
	// Output:
	// choice blocked=true same=true
	// left=true send pending=true err=<nil>
	// send blocked=true same=true
	// item complete=true err=<nil>
	// [1 2 3 4 5]
}

// Check the shared cause before reading either local result.
func ExampleRunErrorExpr() {
	type RequestError struct{ Reason string }

	for _, n := range []int{42, -1} {
		client := sess.ExprSendThen(n, sess.ExprRecvBind(sess.ExprCloseDone[string]))
		server := sess.ExprRecvBind(func(n int) kont.Expr[string] {
			if n < 0 {
				return kont.ExprThrowError[RequestError, string](RequestError{Reason: "negative request"})
			}
			return sess.ExprSendThen(fmt.Sprintf("got %d", n), sess.ExprCloseDone("ok"))
		})

		a, b, thrown := sess.RunErrorExpr[RequestError](client, server)
		if thrown != nil {
			fmt.Println(thrown.Reason)
			continue
		}
		reply, _ := a.GetRight()
		status, _ := b.GetRight()
		fmt.Println(reply, status)
	}
	// Output:
	// got 42 ok
	// negative request
}

// A successful receive can leave a Throw for the next step.
func ExampleAdvanceError() {
	sender, receiver := sess.New()
	role := sess.ExprRecvBind(func(n int) kont.Expr[int] {
		if n < 0 {
			return kont.ExprThrowError[string, int]("negative request")
		}
		return kont.ExprReturn(n)
	})

	result, pending := sess.StepError[string](role)
	for pending != nil {
		var err error
		result, pending, err = sess.AdvanceError(receiver, pending)
		if iox.IsWouldBlock(err) {
			fmt.Println("waiting for request")
			sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: -1}))
		} else if pending != nil {
			fmt.Printf("next %T\n", pending.Op())
		}
	}
	if cause, failed := result.GetLeft(); failed {
		fmt.Println(cause)
	}
	// Output:
	// waiting for request
	// next kont.Throw[string]
	// negative request
}
