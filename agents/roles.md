# Pair the roles

Sketch both sides of one exchange, including each exit. Go checks each operation locally. The caller matches the two sequences.

- Pair `Send` with `Recv[T]` where the queued value `v` satisfies `v.(T)`. A `Send[any]` carrying a byte slice works with `Recv[[]byte]`. A typed nil slice works too. A nil interface has no dynamic type.
- Use `RecvBind` to decide locally from a payload. If the peer needs a branch label, pair `SelectLThen` or `SelectRThen` with `OfferBranch`. Each queue preserves its own order, so completion alone cannot establish that both sequences match.
- Agree on the number of iterations or send a choice to end the loop. `Close` retires the local endpoint. A peer waiting in `Recv` still needs a message.

## Choose a runner

`Run` and `RunExpr` drive both peers on the calling goroutine. Keep callbacks short and let them return so the other role can run. Use `Exec` or `ExecExpr` for one endpoint when the other can make progress independently. [Step the role](advance.md) when your application schedules both.

Use Go functions for Cont roles and explicit frames for Expr roles. Rebuild fused Expr roles, including their suffixes, on each run. Copies of a pending `Reify` result share one invocation. `Reflect` preserves the expression’s reuse constraints.

## Handle rejection

Send a reply or branch if the peer must act on a rejection. A matching uncaught `Throw` ends `RunError` or `RunErrorExpr` immediately. Read the third result first. A non-nil pointer carries the first uncaught cause, even if the cause itself is nil. Only a nil pointer guarantees both local results are final.

[Compare an accepted request with a rejected one](../example_test.go#L72) and [check both branches](../session_test.go#L184).

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleRunExpr|ExampleRunErrorExpr|TestSelectOfferLeft|TestSelectOfferRight|TestLoopCounter|TestErrorRunnersNilThrow)$' -v .
```
