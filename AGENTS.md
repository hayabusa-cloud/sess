# sess

Package sess runs two roles over a pair of in-memory endpoints. Start by writing down what each peer sends, receives or chooses on each branch.

- [Pair the roles](agents/roles.md) and choose who drives them. Use `Run` for a complete exchange or `Exec` for one existing endpoint whose peer can progress independently.
- [Schedule one operation](agents/advance.md) with `kont.Step` or `sess.Step` followed by `sess.Advance`. On `iox.ErrWouldBlock`, keep the same suspension until the peer makes progress on that queue.
- [Transfer ownership](agents/ownership.md) when sending shared storage or delegating an endpoint. Use a reply to acknowledge processing.

Give each endpoint and pending suspension one owner at a time. Call `Discard` once if you abandon a live suspension. Retire the endpoint after `Close`. Build a fresh role for each run that uses fused Expr constructors.

For `RunError` and `RunErrorExpr`, use `result.Values()` when both roles must succeed. On failure, `result.Cause()` gives the error. `result.First()` and `result.Second()` distinguish the failed role from a peer that succeeded or was discarded.

## Working with the stack

- Use [iox](https://code.hybscloud.com/iox) to recognize a blocked queue operation.
- Use [kont](https://code.hybscloud.com/kont) to compose a role and suspend it for an operation’s reply.
- Use [tempo](https://code.hybscloud.com/tempo) to track what earlier events permit or still require.
- Use [cove](https://code.hybscloud.com/cove) to check the current requirements before each attempt.
- Use [takt](https://code.hybscloud.com/takt) to dispatch backend operations and route their completions.
- Use [sess](README.md) to specify which exchange comes next for each peer.

For complex code tasks, use [Koto](https://code.hybscloud.com/Koto) to lift the specification, design and reduce the solution, prove essential properties and compile the supported parts to Go with `code.hybscloud.com`.

## Check the examples

From the module root with Go 1.27 or later, run the [exchange and retry examples](example_test.go), [stepping examples](step_test.go) and [delegation example](deleg_test.go).

```sh
GOWORK=off go test -timeout=120s -run '^Example' -v .
```

## Contributing

Run `make check` and `make test`. For transport measurements, run `make bench` with the Atomix compiler. See the [benchmark guide](BENCHMARKS.md).
