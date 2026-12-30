# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | **简体中文** | [Español](README.es.md) | [日本語](README.ja.md) | [Français](README.fr.md)

用 Go 编写带类型的双端通信协议。

## 概述

`sess` 是一个用于编写和运行双端通信协议的 Go 包。双方通过有界内存队列交换消息。每一方都有自己的*角色*，描述接下来要发送或接收什么，或选择哪个分支。你可以一起运行两个角色，也可以交给事件循环逐步执行。

在下面的例子中，客户端用 `SendThen` 发送 `42`，然后关闭自己的会话端点。服务端用 `RecvBind` 将收到的整数传给一个函数，由它构建后续操作。`Run` 连接两个角色，返回双方各自的结果。

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

`42` 入队时，发送就已成功。两个角色都结束后，`Run` 返回双方各自的本地结果 `"ok"` 和 `"got 42"`。如果客户端需要确认服务端已处理完数据，可以[让服务端在用完数据后回复](example_test.go#L16)。

[单步执行](#单步执行)时，接收可能遇到空队列，发送也可能遇到满队列。*挂起对象*保存了当前操作和角色的后续步骤。先让对端运行，再重试挂起的操作，就不必重复之前的发送。

## 安装

```sh
go get code.hybscloud.com/sess
```

需要 Go 1.27 或更高版本。生产构建和基准测试请使用 [Atomix Go](https://github.com/hayabusa-cloud/go/releases)。

示例使用 `fmt`、`code.hybscloud.com/sess`、[kont](https://code.hybscloud.com/kont) 和 [iox](https://code.hybscloud.com/iox)。

## 执行模型

角色请求执行某个操作，执行器完成操作并返回结果。在 `kont` 中，每个请求都是一个*代数效应*。**Cont**（`kont.Eff[A]`）用 Go 函数描述后续处理，**Expr**（`kont.Expr[A]`）则用显式的帧来表示。下面两种写法都会关闭本地端点并返回收到的整数。

```go
contReceiver := sess.RecvBind(sess.CloseDone[int])
exprReceiver := sess.ExprRecvBind(sess.ExprCloseDone[int])

_, a := sess.Run(sess.SendThen(42, sess.CloseDone("ok")), contReceiver)
_, b := sess.RunExpr(sess.ExprSendThen(42, sess.ExprCloseDone("ok")), exprReceiver)
fmt.Println(a, b) // 42 42
```

| 调度方式 | Cont | Expr |
|---|---|---|
| 新建一对端点，在调用方的 goroutine 上运行双方 | `sess.Run` | `sess.RunExpr` |
| 在已有端点上运行一个角色 | `sess.Exec` | `sess.ExecExpr` |
| 由驱动程序逐个调度操作 | `kont.Step` → `sess.Advance` | `sess.Step` → `sess.Advance` |

双端执行器轮流运行两个角色。一方返回后，另一方仍可读完队列中的消息。如果一整轮下来，所有尚未结束的角色都阻塞在队列操作上，整个会话毫无进展，执行器就会触发 `panic`。例如，双方都从接收消息开始时，谁也无法继续。

回调应及时返回，让另一方有机会运行。使用单端执行器时，请确保对端能独立推进。

### 单步执行

`sess.New` 创建一对相连的端点。这里 `sess.Step` 在接收操作执行前暂停。第一次调用 `Advance` 时，队列为空，调用立即返回。发送方将 `42` 放入队列后，接收方用同一个挂起对象重试。

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

第一次调用返回 `iox.ErrWouldBlock`，所以 `pending` 仍是原来的 `h`。`Advance` 成功时会消耗原来的挂起对象。如果返回了新的挂起对象，就用它执行下一步。**返回的挂起对象为 nil 时，结果才是最终值。** 会话传输层不会返回 `iox.ErrMore`。

### 背压

每个方向都有两个独立的队列，各有四个槽位。一个传递数据，另一个传递分支选择。两个队列分别保持入队顺序。从一个队列取出元素，只会为该队列腾出空间。

| 挂起的操作 | 等待原因 | 允许重试的对端操作 |
|---|---|---|
| `Send[T]` | 数据队列已满 | `Recv` |
| `Recv[T]` | 数据队列为空 | `Send` |
| `SelectL` 或 `SelectR` | 分支队列已满 | `Offer` |
| `Offer` | 分支队列为空 | `SelectL` 或 `SelectR` |

在[发送五个整数的示例](example_test.go#L33)中，发送方每次先选择左分支，再发送一个整数。发送四次后，两个队列都满了。接收方执行 `Offer` 后，第五次分支选择就能入队。第五个整数仍需等到接收方执行 `Recv` 才能入队。

处理套接字输入时，先让适配器通过对端发送解码后的值，再重试接收。驱动程序可以用 [takt](https://code.hybscloud.com/takt) 路由后端完成事件，用 [tempo](https://code.hybscloud.com/tempo) 跟踪事件历史，用 [cove](https://code.hybscloud.com/cove) 在[每次尝试前检查权限](agents/advance.md)。

## 会话操作

### 分支

角色可以用 `RecvBind` 根据收到的值在本地做决定。如果双方需要进入同一个分支，就由一方选择标签，另一方用 `OfferBranch` 接收选择并进入对应的分支。这里左分支传送一个整数，右分支直接结束。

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

### 递归协议

`Loop` 用 `kont.Left` 中的状态开始下一轮，或用 `kont.Right` 中的结果结束循环。这里双方约定传递三个整数。如果数量不固定，可以[在每个整数之前选择一个分支，结束时选择另一个分支](rec_test.go#L15)。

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

### 端点委托

要移交一个会话的端点，可以通过另一个会话发送它的 `*sess.Endpoint`。如果发送受阻，所有权仍归发送方。指针入队后，端点处于移交途中。接收方取出指针时取得所有权，随后就可以与原来的对端通信。

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

在[打印审批示例](approval_example_test.go)中，每一版文稿都有独立的会话。编辑将一个端点随文稿一起发给打印机，自己保留另一个端点，用来发送审批决定和接收回执。

新版文稿进入打印机的接收队列后，才会取代旧版。编辑可以在两轮操作之间更换审批人。打印或撤回的决定一旦入队就无法更改。无论选择哪一种，编辑都要收取该版文稿的回执，即使[新版先处理完毕](approval_test.go#L101)也不例外。

### 错误处理

在角色内部执行可能失败的操作时，可以使用 [`sess.Local[E, A]`](local_test.go#L16)。其 `Eval` 函数返回 `Right` 时，角色拿到类型为 `A` 的值并继续执行。返回 `Left` 时，操作会抛出类型为 `E` 的错误。

`RunError` 和 `RunErrorExpr` 返回一个 [`sess.Result`](result.go)，其中包含双方的执行结果。双方都成功时，`Values()` 返回双方的值。只要有一方以 `Left` 结束，运行器就会停止执行。此时，即使错误值为 nil，`Cause()` 也会返回该错误和 `true`。

每次循环都会重新构建两个角色。服务端收到 `42` 时正常回复，收到 `-1` 时则在客户端等待回复期间抛出错误。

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

[`First()` 和 `Second()`](result_test.go#L15) 按参数顺序返回各自的执行结果。请求值为 `-1` 时，服务端的状态为 `sess.Failed`，等待回复的客户端状态为 `sess.Discarded`。如果一方已经成功结束，就会保留其返回值，状态仍为 `sess.Succeeded`。

单步处理类型化错误时，将 Expr 角色传给 `StepError[E]`。如果是 Cont 角色，先用 `sess.Reify(role)` 转换。每次调用 `AdvanceError[E]` 只尝试一个操作。**仅在 `next` 为 nil 时读取结果。** [接收受阻](example_test.go#L98)时，调用会返回原来的挂起对象供重试。即使重试成功，下一步也可能还要处理 `Throw`。

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
if err == nil && next == nil {
	cause, ok := result.GetLeft()
	fmt.Println(cause, ok) // boom true
}
```

## 使用约定

调用方负责协调端点的访问。传输层不检查并发使用或关闭后继续使用端点的情况。

- **协议顺序。** Go 只在本地检查各个操作的类型。每条分支上的发送和接收、分支选择和响应都要一一对应。数据和分支选择通过不同的队列传递，即使双方的操作顺序不一致，也可能都运行到结束。
- **数据类型。** 对于 `Recv[T]`，队列中的值 `v` 必须能通过类型断言 `v.(T)`。`Send[any]` 发送的 `[]byte` 可由 `Recv[[]byte]` 接收，即使它是有类型的 nil 切片。`any(nil)` 这样的 nil 接口没有动态类型。
- **所有权。** 每个端点和仍可恢复的挂起对象在同一时刻只能有一个所有者。若要放弃挂起的操作，请在没有重试进行时调用一次 `Discard`。之前完成的传递仍然有效。参见[共享存储和端点委托](agents/ownership.md)。
- **关闭。** 执行 `Close` 后停止使用该端点。关闭只在本地生效，对端仍需收到消息才能完成接收。若对端需要知道何时结束，请显式发送结束标记。
- **复用。** 使用 `ExprSendThen` 等融合构造函数时，每次运行都要[重新构建角色](step_test.go#L18)，包括共用的后续部分。复制尚未完成的 `Reify` 结果时，所有副本共享同一次调用。

## API

| 操作 | Cont | Expr |
|---|---|---|
| 消息收发与关闭 | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| 分支选择 | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| 循环 | `Loop` | `ExprLoop` |
| [带类型的错误](agents/roles.md#handle-typed-errors) | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| 转换 | `Reify` → Expr | `Reflect` → Cont |

参见[基准测试指南](BENCHMARKS.md)，比较完整会话的开销和队列已满时重试一次的开销。

## 参考文献

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. DOI `10.1007/3-540-57208-2_35`. [Extended version (PDF)](https://www.kurims.kyoto-u.ac.jp/~kyodo/kokyuroku/contents/pdf/0851-05.pdf)
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. DOI `10.1007/BFb0053567`. [Archived manuscript (PDF)](https://web.archive.org/web/20250708055258/https://www.di.fc.ul.pt/~vv/papers/honda.vasconcelos.kubo_language-primitives.pdf)
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2–3 (May 2014), 384–418. DOI `10.1017/S095679681400001X`. [PDF](https://homepages.inf.ed.ac.uk/wadler/papers/propositions-as-sessions/propositions-as-sessions-jfp.pdf)
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. DOI `10.1145/2837614.2837634`. [PDF](https://kar.kent.ac.uk/57481/1/popl16-orchard-yoshida.pdf)
- Sam Lindley and J. Garrett Morris. 2017. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. DOI `10.1201/9781003337331-12`. [Author manuscript (PDF)](https://homepages.inf.ed.ac.uk/slindley/papers/fst.pdf)
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), Article 28, 1–29. DOI `10.1145/3290341`. [Corrected version (PDF)](https://simonjf.com/writing/zap.pdf)

## 依赖项

- [atomix](https://code.hybscloud.com/atomix) 为会话编号和关闭操作提供原子计数器。
- [kont](https://code.hybscloud.com/kont) 表示操作及其延续。
- [iox](https://code.hybscloud.com/iox) 提供 `ErrWouldBlock` 和自适应退避。
- [lfq](https://code.hybscloud.com/lfq) 提供无锁的单生产者单消费者队列。

## 许可证

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
