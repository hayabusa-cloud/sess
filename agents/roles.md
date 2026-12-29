# Pair the roles

Sketch both sides of one exchange, including each exit. Go checks each operation locally. The caller matches the two sequences.

- Pair `Send` with `Recv[T]` where the queued value `v` satisfies `v.(T)`. A `Send[any]` carrying a byte slice works with `Recv[[]byte]`. A typed nil slice works too. A nil interface has no dynamic type.
- Use `RecvBind` to decide locally from a payload. If the peer needs a branch label, pair `SelectLThen` or `SelectRThen` with `OfferBranch`. Each queue preserves its own order, so completion alone cannot establish that both sequences match.
- Agree on the number of iterations or send a choice to end the loop. `Close` retires the local endpoint. A peer waiting in `Recv` still needs a message.

## Choose a runner

`Run` and `RunExpr` drive both peers on the calling goroutine. Keep callbacks short and let them return so the other role can run. Use `Exec` or `ExecExpr` for one endpoint when the other can make progress independently. [Step the role](advance.md) when your application schedules both.

Use Go functions for Cont roles and explicit frames for Expr roles. Rebuild fused Expr roles, including their suffixes, on each run. Copies of a pending `Reify` result share one invocation. `Reflect` preserves the expression’s reuse constraints.

## Handle typed errors

`RunError` and `RunErrorExpr` stop when either role finishes with `Left`, including a matching uncaught `Throw`. Read the third result first. A nil pointer means both roles succeeded. A non-nil pointer carries the cause, even if the cause itself is nil.

A peer that already finished keeps its `Right` result. If the peer is still waiting, the runner discards its suspension. The peer’s zero-value result also reports `Left`, so `IsLeft()` alone cannot identify which role failed. With a [nil cause](../error_test.go#L799), both local results can be identical.

If the peer must act on a rejection, send it as a reply or branch and let both roles finish. Throwing immediately after a send can stop the pair before the peer reads the message. If the sender needs confirmation, [wait for an acknowledgment](../example_test.go#L15).

`kont.CatchError` handles only error operations in its body and recovery function. Use `kont.Bind` to [send the recovered value](../error_test.go#L277) afterward.

For a Cont role that runs with either `ExecError` or `RunError`, use `kont.Pure(v)` or call the continuation with `v`. If a `Shift` or `Suspend` callback skips its continuation, `ExecError` expects a final `kont.Either[E, R]`. A bare nil here gives `Right` of the zero value of `R`. `RunError` expects the role's local result `R`. Pass `sess.Reflect(sess.Reify(role))` to `ExecError` for a callback that returns `R` directly.

For a custom `DispatchError`, check [how long the runner keeps the error context](advance.md#custom-error-operations).

[Compare an accepted request with a rejected one](../example_test.go#L72) and [check both branches](../session_test.go#L184).

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleRun|ExampleRunExpr|ExampleRunErrorExpr|TestSelectOfferLeft|TestSelectOfferRight|TestLoopCounter|TestErrorRunnersNilThrow|TestErrorRunnersNormalNil|Test(Exec|Run)Error(Expr)?CatchRecovery|TestErrorRunnerLocalAnswer)$' -v .
```
