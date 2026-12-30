# Transfer ownership

A successful send puts the value in the peer’s queue. Decide what the sender may still access and what event permits reuse.

## Shared storage

A sent slice still refers to the same backing array. Let the receiver finish using it or copy the bytes, then send an acknowledgment. Wait for that reply before overwriting the buffer. In [the buffer example](../example_test.go#L16), the receiver saves `"ping"` before the sender writes `"pong"`.

## Delegating another endpoint

Send a `*sess.Endpoint` over a separate session. Stop using the delegated endpoint before handing it off and arrange for its receiver to run.

| Event | Owner of the delegated endpoint |
|---|---|
| Send returns `iox.ErrWouldBlock` | The sender retains it and can retry the same suspension. |
| Send enqueues the pointer | The endpoint is in transit until dequeue. |
| Receive dequeues the pointer | The recipient can use it with its original peer. |

The recipient can [use the endpoint while the sender is still resuming](../protocol_test.go#L130). Local `Close`, discard and paired abort leave prior queue actions intact.

With `RunError` or `RunErrorExpr`, a discarded role may already have received the endpoint. If the handoff is still queued when the pair stops, the caller has no access to the pair’s private inbox. When recovery matters, keep an independently driven receiver on a separate session and arrange who will retire the delegated endpoint.

[Follow the delegated endpoint](../deleg_test.go#L15) through its first message.

## Changing reviewers

In the [print approval example](../approval_example_test.go), one goroutine drives the editor and printer in short turns. Each draft has a private session. The editor sends one endpoint to the printer with the text and keeps the other for the decision and receipt. The reviewer sees only the text.

The editor [compares draft pointers](../approval_example_test.go#L62) to decide which draft is current. A [session serial](../serial.go#L9) can repeat while an older draft is still active.

| Event | Editor’s next step |
|---|---|
| The inbox is full | Retry the same send after a dequeue or discard it to abandon the proposal. The previous draft stays current. |
| The proposal enters the inbox | Make the new draft current and wait for the printer’s readiness message. |
| The editor receives that message | If the draft is still current, ask the current reviewer whether to print. Otherwise, withdraw it without review. |
| The editor queues its choice | Collect that draft’s receipt on either branch, even if a newer draft finishes first. Cancellation can no longer retract the choice. |

The editor checks approval and queues the choice in one turn. The choice always fits because the draft’s choice queue is unused. If the application allows a reviewer change between those steps, [check permission again](advance.md#integrate-a-driver) before sending.

```sh
GOWORK=off go test -timeout=120s -run '^(ExampleRun|ExampleEndpoint_delegation|ExampleAdvance_approval|TestApproval.*|TestDelegationBeforeAdvanceReturns|TestDelegStepping|TestDelegThreePartyChain)$' -v .
```
