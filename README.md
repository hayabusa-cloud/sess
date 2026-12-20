# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**English** | [简体中文](README.zh-CN.md) | [Español](README.es.md) | [日本語](README.ja.md) | [Français](README.fr.md)

Typed two-party protocols in Go.

## Overview

Package sess is a Go library for describing and running both sides of a conversation over bounded in-memory queues. Each side has a *role*, a program that specifies what that peer sends, receives or chooses next.

Consider a client that sends an integer and a server that receives it. `SendThen` describes what follows the send. `RecvBind` passes the received value to a function that builds the rest of the server’s role. `Run` connects the roles and returns both local results.

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

The client’s `"ok"` is its own return value. A successful send means that `42` entered the queue. To confirm processing, [have the server reply](example_test.go#L16) after its last use of the data.

An application’s event loop can also drive the same role one operation at a time. If a queue is empty or full, a *suspension* holds the pending operation and the rest of the role. The driver can give the peer a turn and retry without repeating earlier sends.

## Installation

```sh
go get code.hybscloud.com/sess
```

Use Go 1.27 or later. For production builds and benchmarks, use [Atomix Go](https://github.com/hayabusa-cloud/go/releases).

The examples use `fmt`, `code.hybscloud.com/sess`, [kont](https://code.hybscloud.com/kont) and [iox](https://code.hybscloud.com/iox).

## Execution model

Each session operation is an algebraic effect in `kont`. The role requests an action and the runner supplies its reply. **Cont** (`kont.Eff[A]`) uses Go functions to describe what comes next. **Expr** (`kont.Expr[A]`) stores that work in explicit frames. Both receivers below close their local endpoint and return the integer.

```go
contReceiver := sess.RecvBind(sess.CloseDone[int])
exprReceiver := sess.ExprRecvBind(sess.ExprCloseDone[int])

_, a := sess.Run(sess.SendThen(42, sess.CloseDone("ok")), contReceiver)
_, b := sess.RunExpr(sess.ExprSendThen(42, sess.ExprCloseDone("ok")), exprReceiver)
fmt.Println(a, b) // 42 42
```

| Scheduling | Cont | Expr |
|---|---|---|
| Run both roles on the calling goroutine with a new pair | `sess.Run` | `sess.RunExpr` |
| Run one role on an existing endpoint | `sess.Exec` | `sess.ExecExpr` |
| Let a driver schedule individual operations | `kont.Step` → `sess.Advance` | `sess.Step` → `sess.Advance` |

The paired runners back off when neither role advances. Let callbacks return so the other role gets a turn. A single-endpoint runner can wait for its peer, so arrange for that peer to run independently.

### Stepping

`sess.New` creates two connected endpoints. Here `sess.Step` stops at a receive. `Advance` tries it once and returns immediately because the queue is empty. After the peer sends, the driver retries with the same suspension.

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

**Use the result when the returned suspension is nil.** A successful `Advance` consumes the old suspension and may return a new one. On `iox.ErrWouldBlock`, keep the original suspension. The session transport never returns `iox.ErrMore`.

### Backpressure

Each direction has two independent four-slot queues. One carries payloads and the other carries branch choices. Each preserves its own order. The operation that frees space depends on which queue filled up.

| Pending operation | Why it waits | Peer action that allows a retry |
|---|---|---|
| `Send[T]` | Payload queue full | `Recv` |
| `Recv[T]` | Payload queue empty | `Send` |
| `SelectL` or `SelectR` | Choice queue full | `Offer` |
| `Offer` | Choice queue empty | `SelectL` or `SelectR` |

In the [five-item example](example_test.go#L33), each item starts with a left choice followed by an integer. After four items, both queues are full. The peer’s `Offer` lets the fifth choice through. The integer still has to wait for a `Recv`.

For socket input, let the adapter send the decoded value through the peer endpoint before retrying the receive. A driver can use [takt](https://code.hybscloud.com/takt) to route backend completions, [tempo](https://code.hybscloud.com/tempo) to track event history and [cove](https://code.hybscloud.com/cove) to [check permission before each attempt](agents/advance.md).

## Session operations

### Branching

Use `RecvBind` to decide locally from a received value. To tell the peer which branch to follow, select a label. Here the left branch carries an integer and the right branch ends immediately.

```go
client := sess.SelectLThen(sess.SendThen(1, sess.CloseDone("left")))
server := sess.OfferBranch(
	func() kont.Eff[string] {
		return sess.RecvBind(func(n int) kont.Eff[string] {
			return sess.CloseDone(fmt.Sprintf("left %d", n))
		})
	},
	func() kont.Eff[string] { return sess.CloseDone("right") },
)
a, b := sess.Run(client, server)
fmt.Println(a, b) // left left 1
```

### Recursive protocols

`Loop` continues with the state in `kont.Left` and finishes with the result in `kont.Right`. These roles agree on three integers. For a variable number of items, [send a choice before each item and another to finish](rec_test.go#L15).

```go
counter := sess.Loop(0, func(i int) kont.Eff[kont.Either[int, string]] {
	if i >= 3 {
		return sess.CloseDone(kont.Right[int, string]("done"))
	}
	return sess.SendThen(i, kont.Pure(kont.Left[int, string](i+1)))
})

type Batch = kont.Either[[]int, []int]
collector := sess.Loop([]int(nil), func(values []int) kont.Eff[Batch] {
	if len(values) == 3 {
		return sess.CloseDone(kont.Right[[]int, []int](values))
	}
	return sess.RecvBind(func(n int) kont.Eff[Batch] {
		return kont.Pure(kont.Left[[]int, []int](append(values, n)))
	})
})
status, values := sess.Run(counter, collector)
fmt.Println(status, values) // done [0 1 2]
```

### Delegation

To hand off one end of another session, send its `*sess.Endpoint`. A blocked send leaves it with the sender. Successful enqueue puts it in transit until the receiver dequeues it. The new owner can then talk to the original peer.

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

### Error handling

`RunError` and `RunErrorExpr` stop at the first matching uncaught `Throw`. **Check `thrown` first.** If it is non-nil, `*thrown` is the cause and the other role’s result may still be unresolved. If it is nil, both local results are final.

The server replies to `42` and rejects `-1` while the client is waiting for a reply. Each iteration builds a fresh pair of roles.

```go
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
```

For a driver, use `StepError[E]` with an Expr role or pass `sess.Reify(role)` for Cont. `AdvanceError[E]` returns a matching uncaught throw as a final `Left`. A blocked queue operation still returns the same suspension for retry.

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
cause, ok := result.GetLeft()
fmt.Println(cause, ok, next == nil, err) // boom true true <nil>
```

## Contract

The caller coordinates access to endpoints. The transport omits checks for concurrent use and use after close.

- **Protocol order.** Go checks each operation locally. Pair the actions on every branch. Because payloads and choices travel separately, both roles can finish even if they disagree on the order of those actions.
- **Payloads.** For `Recv[T]`, the queued value `v` must satisfy `v.(T)`. A `Send[any]` carrying a `[]byte` works with `Recv[[]byte]`, even for a typed nil slice. A nil interface such as `any(nil)` has no dynamic type.
- **Ownership.** Give each endpoint and live suspension one owner at a time. To abandon a pending operation, call `Discard` once, with no retry in progress. Earlier transfers remain in effect. [Shared storage and delegation](agents/ownership.md)
- **Close.** Retire an endpoint after `Close`. Closing is local and leaves a peer’s pending receive waiting. Send an explicit end marker if the peer needs one.
- **Reuse.** Build [fresh roles](step_test.go#L18) for each run with fused Expr constructors such as `ExprSendThen`, including any shared suffix. Copies of a pending `Reify` result share a single invocation.

## API

| Operation | Cont | Expr |
|---|---|---|
| Exchange | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| Choice | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| Repetition | `Loop` | `ExprLoop` |
| Typed errors | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| Conversion | `Reify` → Expr | `Reflect` → Cont |

See the [benchmark guide](BENCHMARKS.md) to compare complete exchanges with individual retries on a full queue.

## References

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. https://doi.org/10.1007/3-540-57208-2_35
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. https://doi.org/10.1007/BFb0053567
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2-3 (2014), 384–418. https://doi.org/10.1017/S095679681400001X
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. https://doi.org/10.1145/2837614.2837634
- Sam Lindley and J. Garrett Morris. 2022. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. https://doi.org/10.1201/9781003337331-12
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), 1–29. https://doi.org/10.1145/3290341

## Dependencies

- [atomix](https://code.hybscloud.com/atomix) supplies atomic session identifiers and close counters.
- [kont](https://code.hybscloud.com/kont) represents operations and their continuations.
- [iox](https://code.hybscloud.com/iox) provides `ErrWouldBlock` and adaptive backoff.
- [lfq](https://code.hybscloud.com/lfq) provides lock-free single-producer, single-consumer queues.

## License

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
