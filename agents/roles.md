# Pair the roles

Sketch both sides of one exchange, including each exit. Go checks each operation locally. The caller matches the two sequences.

- Pair `Send` with `Recv[T]` where the queued value `v` satisfies `v.(T)`. A `Send[any]` carrying a byte slice works with `Recv[[]byte]`. A typed nil slice works too. A nil interface has no dynamic type.
- Use `RecvBind` to decide locally from a payload. If the peer needs a branch label, pair `SelectLThen` or `SelectRThen` with `OfferBranch`. Each queue preserves its own order, so completion alone cannot establish that both sequences match.
- Agree on the number of iterations or send a choice to end the loop. `Close` retires the local endpoint. A peer waiting in `Recv` still needs a message.

## Check the order before dispatch

The sender chooses a branch. On the left it sends a Boolean. On the right it sends no payload. The receiver starts with `Offer` and returns the received bit on the left or `false` on the right.

| Scripted peer | Expected receiver operations | Answer |
|---|---|---|
| `SelectL`, `Send(true)`, `Close` | `Offer`, `Recv[bool]`, `Close` | `true` |
| `SelectL`, `Send(false)`, `Close` | `Offer`, `Recv[bool]`, `Close` | `false` |
| `SelectR`, `Close` | `Offer`, `Close` | `false` |

The [example](../protocol_test.go#L15) starts a fresh receiver for each script. Check `h.Op()` before each `sess.Advance` and verify the answer after `Close`. The last two scripts return the same answer. Only one should receive a payload.

The [sender test](../protocol_test.go#L59) expects the first script. Swapping `SelectL` and `Send(true)` can produce the same answers because choices and payloads use separate queues. The test rejects the early send before either action commits. If `Send(false)` follows a successful `SelectL`, discarding the send leaves the left choice queued.

The operations in these scripts support `==`. Comparing two `h.Op()` values can panic for [sends carrying byte slices](../step_test.go#L258). For `Send[any]`, assert the operation type and the payload's `[]byte` type, then use `bytes.Equal`.

The driver owns the pending suspension. [Retry the same handle](advance.md) after a refusal or discard it once if the script fails. Discard leaves [earlier transfers](ownership.md) intact.

## Choose a runner

`Run` and `RunExpr` drive both peers on the calling goroutine. Keep callbacks short and let them return so the other role can run. Use `Exec` or `ExecExpr` for one endpoint when the other can make progress independently. [Step the role](advance.md) when your application schedules both.

All four paired runners let a role [drain messages after its peer succeeds](../run_test.go#L58). If a full round makes no progress because every unfinished role is waiting on a queue, the runner panics. Only these two roles can change the queues.

[Both payload queues can fill and still drain](../run_test.go#L139) if the roles receive next. A [fifth send can succeed on retry](../run_test.go#L120) after the peer frees a slot. If [both roles start with a receive or both try a fifth send before either receives](../run_test.go#L81), neither can proceed.

Use Go functions for Cont roles and explicit frames for Expr roles. Rebuild fused Expr roles, including their suffixes, on each run. Copies of a pending `Reify` result share one invocation. `Reflect` preserves the expression’s reuse constraints.

## Handle typed errors

For a fallible step within a role, use [`sess.Local[E, A]`](../local_test.go#L16) with `kont.Perform` or `kont.ExprPerform`. A successful lookup can supply a price of type `int` even when the seller returns a status of type `string`. Only the subsequent send delivers the price to the buyer.

`RunError` and `RunErrorExpr` return one [`sess.Result`](../result.go) for the pair. `Values()` returns both values and `true` when both roles succeed. The first final `Left` stops the pair. In that case `Values()` returns two zero values and `false`, and `Cause()` returns the error and `true` even for a [nil error](../error_test.go#L686).

If you used `a, b, thrown` in v0.2.3, assign the call to `result` and [check `cause, failed := result.Cause()`](../example_test.go#L72). Replace `thrown != nil` with `failed` and `*thrown` with `cause`. On success, replace both `GetRight()` calls with `result.Values()`.

Use `First()` and `Second()` in argument order to [inspect each role](../result_test.go#L15). Each returns a value and a status.

| Status | What happened |
| --- | --- |
| `sess.Succeeded` | The role finished. Its value is available even if the peer failed later. |
| `sess.Failed` | The role supplied the error reported by `Cause()`. |
| `sess.Discarded` | The peer failed. The runner [discarded the pending suspension](../run_test.go#L194) without resuming it. Earlier transfers remain in effect. |

A final `Right` ends one role. If the peer must act on a rejection, communicate it before returning. For example, use `SelectRThen` to choose the rejection branch and have the peer handle it with `OfferBranch`. Throwing immediately after a send can stop the pair before the peer reads the message. If the sender needs confirmation, [wait for an acknowledgment](../example_test.go#L15).

`kont.CatchError` handles only error operations in its body and recovery function. Use `kont.Bind` to [send the recovered value](../error_test.go#L232) afterward.

For a custom `DispatchError`, check [how long the runner keeps the error context](advance.md#custom-error-operations).

### Early returns in Cont roles

For normal completion, use `kont.Pure(v)` or return `k(v)` from a `Shift` or `Suspend` callback. If the callback skips its continuation `k`, the answer depends on which computation it ends.

When the callback ends the role, `RunError` expects the role’s local result `R`. `ExecError` expects a final `kont.Either[E, R]` or a bare nil for `Right` of the zero value of `R`. Any other answer to `ExecError` panics.

To return `R` directly on an existing endpoint, use `sess.ExecErrorExpr[E](ep, sess.Reify(role))`. [Reify the complete role](../error_test.go#L567) on each run. Wrapping just the callback in `Reflect(Reify(...))` can run a later send that the callback meant to skip.

`kont.CatchError[E, A]` runs its body and recovery separately with `kont.RunError[E, A]`, even when you reify the whole role. A callback that ends either computation must return a `kont.Either[E, A]` or a bare nil. For `CatchError[string, int]`, `return 41` panics. With `return kont.Right[string](41)`, [the role continues with 41](../error_test.go#L530).

`sess.Loop[S, A]` reifies each step separately. A callback that ends a step supplies a `kont.Either[S, A]`. A bare `nil` [starts another iteration with the zero state](../rec_test.go#L112). To exit the loop and continue the role with `v`, return `kont.Right[S, A](v)`. If `A` is an interface, inferring the concrete type of `v` can produce the wrong answer type and panic.

## Check the roles

[Compare an accepted request with a rejected one](../example_test.go#L72) and [check both branches](../session_test.go#L184).

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleStep_protocol|TestProtocolOrder|ExampleRun|ExampleRunExpr|ExampleRunErrorExpr|ExampleResult|TestResult.*|ExampleLocal|TestLocalRaiseAndRecovery|TestPairedRunners.*|TestSelectOfferLeft|TestSelectOfferRight|TestLoop(Counter|StepAnswer)|TestErrorRunnersNilThrow|TestErrorRunnersNormalNil|Test(Exec|Run)Error(Expr)?CatchRecovery|TestErrorRunnerLocalAnswer|TestExecErrorExpr(CatchAnswer|ReifiedLocalAnswer))$' -v .
```
