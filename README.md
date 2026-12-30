# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**English** | [简体中文](README.zh-CN.md) | [Español](README.es.md) | [日本語](README.ja.md) | [Français](README.fr.md)

Typed two-party protocols in Go.

## Overview

Package sess is a Go library for defining and running two-party protocols over bounded in-memory queues. Each participant has a *role* that describes what to send, receive, or choose next. You can run both roles together or let an event loop advance them one operation at a time.

In this example, the client uses `SendThen` to send `42` and then close its end of the session. On the server, `RecvBind` passes the integer to a function that builds the rest of the role. `Run` connects the roles and returns a result from each.

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

The send succeeds as soon as `42` enters the queue. `Run` returns the two local results, `"ok"` and `"got 42"`, once both roles finish. If the client needs to know when the server has finished using the data, [have the server send a reply](example_test.go#L16).

When you [step through a role](#stepping), you may need to wait for data or for space in a queue. A *suspension* holds the pending operation and the rest of the role. The event loop can give the peer a turn, then retry the operation without repeating earlier sends.

## Installation

```sh
go get code.hybscloud.com/sess
```

Use Go 1.27 or later. For production builds and benchmarks, use [Atomix Go](https://github.com/hayabusa-cloud/go/releases).

The examples use `fmt`, `code.hybscloud.com/sess`, [kont](https://code.hybscloud.com/kont) and [iox](https://code.hybscloud.com/iox).

## Execution model

A role requests an operation. The runner carries it out and supplies the result. In `kont`, each request is an *algebraic effect*. **Cont** (`kont.Eff[A]`) uses Go functions to describe what happens next. **Expr** (`kont.Expr[A]`) represents the same work as explicit frames. Both receivers below close their end of the session and return the integer they received.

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

Paired runners alternate turns. A role can still read queued messages after its peer returns. If every remaining role waits on a queue for a full round without progress, the runner panics. For example, neither role can proceed if both start with a receive.

Keep callbacks short so the other role gets a turn. With a single-endpoint runner, make sure the peer can progress independently.

### Stepping

`sess.New` creates a pair of connected endpoints. Here `sess.Step` pauses just before a receive. The first call to `Advance` finds the queue empty and returns immediately. Once the sender queues `42`, the receiver retries with the same suspension.

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

The first call returns `iox.ErrWouldBlock`, so `pending` is still `h`. A successful `Advance` consumes the old suspension. If it returns a new one, use it for the next step. **A nil suspension means the result is final.** The session transport never returns `iox.ErrMore`.

### Backpressure

Each direction has two independent queues with four slots each. One carries payloads and the other carries branch choices. Each preserves its own order. Reading from one queue frees space only in that queue.

| Pending operation | Why it waits | Peer action that allows a retry |
|---|---|---|
| `Send[T]` | Payload queue full | `Recv` |
| `Recv[T]` | Payload queue empty | `Send` |
| `SelectL` or `SelectR` | Choice queue full | `Offer` |
| `Offer` | Choice queue empty | `SelectL` or `SelectR` |

In the [five-item example](example_test.go#L33), the sender chooses the left branch before sending each integer. Four items fill both queues. The receiver’s `Offer` makes room for the fifth choice. The fifth integer still has to wait for a `Recv`.

For socket input, let the adapter send the decoded value through the peer endpoint before retrying the receive. A driver can use [takt](https://code.hybscloud.com/takt) to route backend completions, [tempo](https://code.hybscloud.com/tempo) to track event history and [cove](https://code.hybscloud.com/cove) to [check permission before each attempt](agents/advance.md).

## Session operations

### Branching

A role can use `RecvBind` to make a local decision based on a value it receives. When both roles need to follow the same branch, one selects a label and the other receives it with `OfferBranch`. Here the left branch carries an integer and the right branch ends immediately.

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

`Loop` starts the next iteration with the state in `kont.Left` or finishes with the result in `kont.Right`. Here the roles agree in advance to exchange three integers. If the count can vary, [select one branch before each item and the other to finish](rec_test.go#L15).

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

To hand off one end of a session, send its `*sess.Endpoint` over a separate session. If the send would block, the sender retains ownership. Once the pointer enters the queue, the endpoint is in transit. The receiver takes ownership on dequeue and can then talk to the original peer.

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

In the [print approval example](approval_example_test.go), each draft has a private session. The editor sends one endpoint to the printer with the text and keeps the other for the decision and receipt.

A draft becomes current only when it enters the printer’s inbox. The editor can change reviewers between turns. Once the editor queues a decision to print or withdraw, that decision is final. In either case, the editor collects the draft’s receipt, even if [a newer draft finishes first](approval_test.go#L101).

### Error handling

Use [`sess.Local[E, A]`](local_test.go#L16) for a fallible operation within a role. Its `Eval` function returns `Right` to resume the role with a value of type `A` or `Left` to raise an error of type `E`.

`RunError` and `RunErrorExpr` return one [`sess.Result`](result.go) for the pair. `Values()` returns both values if both roles succeed. The first final `Left` stops the pair. `Cause()` then returns the error and `true`, even when the error is nil.

Each iteration creates a fresh pair of roles. The server replies to `42`. For `-1`, it throws an error while the client is waiting for a reply.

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

	result := sess.RunErrorExpr[RequestError](client, server)
	if cause, failed := result.Cause(); failed {
		fmt.Println(cause.Reason)
		continue
	}
	reply, status, _ := result.Values()
	fmt.Println(reply, status)
}
// Output:
// got 42 ok
// negative request
```

[`First()` and `Second()`](result_test.go#L15) follow argument order. For `-1`, the server reports `sess.Failed` and the waiting client reports `sess.Discarded`. A role that already succeeded keeps its value and reports `sess.Succeeded`.

To step through a role with typed errors, pass an Expr role to `StepError[E]`. Convert a Cont role first with `sess.Reify(role)`. Each call to `AdvanceError[E]` tries one operation. **Read the result only when `next` is nil.** A [blocked receive](example_test.go#L98) returns the same suspension for retry. The retry can succeed and leave a `Throw` for the next step.

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
if err == nil && next == nil {
	cause, ok := result.GetLeft()
	fmt.Println(cause, ok) // boom true
}
```

## Contract

The caller coordinates access to endpoints. The transport omits checks for concurrent use and use after close.

- **Protocol order.** Go type-checks each operation locally. Match each send with a receive and each selection with an offer on every branch. Payloads and choices travel in separate queues, so both roles can finish even if they disagree on the order of those actions.
- **Payloads.** For `Recv[T]`, the queued value `v` must satisfy `v.(T)`. A `Send[any]` carrying a `[]byte` works with `Recv[[]byte]`, even for a typed nil slice. A nil interface such as `any(nil)` has no dynamic type.
- **Ownership.** Give each endpoint and live suspension one owner at a time. To abandon a pending operation, call `Discard` once, with no retry in progress. Earlier transfers remain in effect. [Shared storage and delegation](agents/ownership.md)
- **Close.** Retire an endpoint after `Close`. Closing is local. A pending receive still needs a message. Send an explicit end marker if the peer needs one.
- **Reuse.** Build [fresh roles](step_test.go#L18) for each run with fused Expr constructors such as `ExprSendThen`, including any shared suffix. Copies of a pending `Reify` result share a single invocation.

## API

| Operation | Cont | Expr |
|---|---|---|
| Exchange | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| Choice | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| Repetition | `Loop` | `ExprLoop` |
| [Typed errors](agents/roles.md#handle-typed-errors) | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| Conversion | `Reify` → Expr | `Reflect` → Cont |

See the [benchmark guide](BENCHMARKS.md) to compare complete exchanges with individual retries on a full queue.

## References

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. DOI `10.1007/3-540-57208-2_35`. [Extended version (PDF)](https://www.kurims.kyoto-u.ac.jp/~kyodo/kokyuroku/contents/pdf/0851-05.pdf)
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. DOI `10.1007/BFb0053567`. [Archived manuscript (PDF)](https://web.archive.org/web/20250708055258/https://www.di.fc.ul.pt/~vv/papers/honda.vasconcelos.kubo_language-primitives.pdf)
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2–3 (May 2014), 384–418. DOI `10.1017/S095679681400001X`. [PDF](https://homepages.inf.ed.ac.uk/wadler/papers/propositions-as-sessions/propositions-as-sessions-jfp.pdf)
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. DOI `10.1145/2837614.2837634`. [PDF](https://kar.kent.ac.uk/57481/1/popl16-orchard-yoshida.pdf)
- Sam Lindley and J. Garrett Morris. 2017. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. DOI `10.1201/9781003337331-12`. [Author manuscript (PDF)](https://homepages.inf.ed.ac.uk/slindley/papers/fst.pdf)
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), Article 28, 1–29. DOI `10.1145/3290341`. [Corrected version (PDF)](https://simonjf.com/writing/zap.pdf)

## Dependencies

- [atomix](https://code.hybscloud.com/atomix) provides atomic counters for session numbers and close operations.
- [kont](https://code.hybscloud.com/kont) represents operations and their continuations.
- [iox](https://code.hybscloud.com/iox) provides `ErrWouldBlock` and adaptive backoff.
- [lfq](https://code.hybscloud.com/lfq) provides lock-free single-producer, single-consumer queues.

## License

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
