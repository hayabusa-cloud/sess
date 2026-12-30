# Pair the roles

Sketch both sides of one exchange, including each exit. Go checks each operation locally. The caller matches the two sequences.

- Pair `Send` with `Recv[T]` where the queued value `v` satisfies `v.(T)`. A `Send[any]` carrying a byte slice works with `Recv[[]byte]`. A typed nil slice works too. A nil interface has no dynamic type.
- Use `RecvBind` to decide locally from a payload. If the peer needs a branch label, pair `SelectLThen` or `SelectRThen` with `OfferBranch`. Each queue preserves its own order, so completion alone cannot establish that both sequences match.
- Agree on the number of iterations or send a choice to end the loop. `Close` retires the local endpoint. A peer waiting in `Recv` still needs a message.

## Choose a runner

`Run` and `RunExpr` drive both peers on the calling goroutine. Keep callbacks short and let them return so the other role can run. Use `Exec` or `ExecExpr` for one endpoint when the other can make progress independently. [Step the role](advance.md) when your application schedules both.

All four paired runners let a role [drain messages after its peer succeeds](../run_test.go#L58). If a full round makes no progress because every unfinished role is waiting on a queue, the runner panics. Only these two roles can change the queues.

[Both payload queues can fill and still drain](../run_test.go#L147) if the roles receive next. A [fifth send can succeed on retry](../run_test.go#L124) after the peer frees a slot. If [both roles start with a receive or both try a fifth send before either receives](../run_test.go#L85), neither can proceed.

Use Go functions for Cont roles and explicit frames for Expr roles. Rebuild fused Expr roles, including their suffixes, on each run. Copies of a pending `Reify` result share one invocation. `Reflect` preserves the expression’s reuse constraints.

## Handle typed errors

For a fallible step within a role, use [`sess.Local[E, A]`](../local_test.go#L16) with `kont.Perform` or `kont.ExprPerform`. A successful lookup can supply a price of type `int` even when the seller returns a status of type `string`. Only the subsequent send delivers the price to the buyer.

`RunError` and `RunErrorExpr` stop when either role finishes with `Left`, including a matching uncaught `Throw`. Read the third result first. A nil pointer means both roles succeeded. A non-nil pointer carries the cause, even if the cause itself is nil.

A peer that already finished keeps its `Right` result. If the peer is still waiting, the runner discards its suspension. The peer’s zero-value result also reports `Left`, so `IsLeft()` alone cannot identify which role failed. With a [nil cause](../error_test.go#L864), both local results can be identical.

A final `Right` ends one role. If the peer must act on a rejection, communicate it before returning. For example, use `SelectRThen` to choose the rejection branch and have the peer handle it with `OfferBranch`. Throwing immediately after a send can stop the pair before the peer reads the message. If the sender needs confirmation, [wait for an acknowledgment](../example_test.go#L15).

`kont.CatchError` handles only error operations in its body and recovery function. Use `kont.Bind` to [send the recovered value](../error_test.go#L278) afterward.

For a custom `DispatchError`, check [how long the runner keeps the error context](advance.md#custom-error-operations).

### Early returns in Cont roles

For normal completion, use `kont.Pure(v)` or return `k(v)` from a `Shift` or `Suspend` callback. If the callback skips its continuation `k`, the answer depends on which computation it ends.

When the callback ends the role, `RunError` expects the role’s local result `R`. `ExecError` expects a final `kont.Either[E, R]` or a bare nil for `Right` of the zero value of `R`. Any other answer to `ExecError` panics.

To return `R` directly on an existing endpoint, use `sess.ExecErrorExpr[E](ep, sess.Reify(role))`. [Reify the complete role](../error_test.go#L728) on each run. Wrapping just the callback in `Reflect(Reify(...))` can run a later send that the callback meant to skip.

`kont.CatchError[E, A]` runs its body and recovery separately with `kont.RunError[E, A]`, even when you reify the whole role. A callback that ends either computation must return a `kont.Either[E, A]` or a bare nil. For `CatchError[string, int]`, `return 41` panics. With `return kont.Right[string](41)`, [the role continues with 41](../error_test.go#L691).

`sess.Loop[S, A]` reifies each step separately. A callback that ends a step supplies a `kont.Either[S, A]`. A bare `nil` [starts another iteration with the zero state](../rec_test.go#L112). To exit the loop and continue the role with `v`, return `kont.Right[S, A](v)`. If `A` is an interface, inferring the concrete type of `v` can produce the wrong answer type and panic.

## Check the roles

[Compare an accepted request with a rejected one](../example_test.go#L72) and [check both branches](../session_test.go#L184).

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleRun|ExampleRunExpr|ExampleRunErrorExpr|ExampleLocal|TestLocalRaiseAndRecovery|TestPairedRunners.*|TestSelectOfferLeft|TestSelectOfferRight|TestLoop(Counter|StepAnswer)|TestErrorRunnersNilThrow|TestErrorRunnersNormalNil|Test(Exec|Run)Error(Expr)?CatchRecovery|TestErrorRunnerLocalAnswer|TestExecErrorExpr(CatchAnswer|ReifiedLocalAnswer))$' -v .
```
