# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | **简体中文** | [Español](README.es.md) | [日本語](README.ja.md) | [Français](README.fr.md)

用 Go 编写带类型的双端通信协议。

## 概述

`sess` 是一个 Go 包，用于编写和运行双端通信协议，双方通过有界内存队列交换消息。每一方的程序称为一个*角色*，它规定了这一方接下来要发送或接收什么，或者要选择哪个分支。

假设客户端发送一个整数，服务端接收它。`SendThen` 指定发送之后的操作。`RecvBind` 把收到的值传给一个函数，由它构建服务端后续的操作。`Run` 连接两个角色并返回双方各自的结果。

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

客户端返回的 `"ok"` 是它自己的结果。发送成功意味着 `42` 已入队。如果客户端需要确认服务端已处理完数据，可以[让服务端在用完数据后回复](example_test.go#L16)。

应用的事件循环也可以运行同一个角色。队列为空或已满时，当前操作和角色后续要做的工作会一起保存在一个*挂起对象*中。驱动程序可以先让对端运行，再重试当前操作，之前的发送无需重复。

## 安装

```sh
go get code.hybscloud.com/sess
```

需要 Go 1.27 或更高版本。生产构建和基准测试请使用 [Atomix Go](https://github.com/hayabusa-cloud/go/releases)。

示例使用 `fmt`、`code.hybscloud.com/sess`、[kont](https://code.hybscloud.com/kont) 和 [iox](https://code.hybscloud.com/iox)。

## 执行模型

每个会话操作都是 `kont` 中的代数效应。角色请求执行操作，执行器提供操作的返回值。**Cont**（`kont.Eff[A]`）用 Go 函数描述后续工作，**Expr**（`kont.Expr[A]`）则将其保存在显式的帧中。下面两种写法都会关闭本地端点并返回收到的整数。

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

当双方都无法推进时，双端执行器会退避等待。回调要及时返回，让另一方有机会运行。单端执行器可能需要等待对端，因此应确保对端可以独立推进。

### 单步执行

`sess.New` 创建一对相连的端点。这里 `sess.Step` 在接收操作处暂停。`Advance` 尝试接收一次，发现队列为空就立即返回。对端发送后，驱动程序用原来的挂起对象重试。

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

**返回的挂起对象为 nil 时，结果才是最终值。** `Advance` 成功时会消耗原来的挂起对象，并可能返回新的挂起对象。遇到 `iox.ErrWouldBlock` 时，保留原对象。会话传输层不会返回 `iox.ErrMore`。

### 背压

每个方向都有两个独立的队列，各有四个槽位。一个传递数据，另一个传递分支选择。它们分别保持入队顺序。哪个队列已满，决定了对端需要执行什么操作来腾出空间。

| 挂起的操作 | 等待原因 | 允许重试的对端操作 |
|---|---|---|
| `Send[T]` | 数据队列已满 | `Recv` |
| `Recv[T]` | 数据队列为空 | `Send` |
| `SelectL` 或 `SelectR` | 分支队列已满 | `Offer` |
| `Offer` | 分支队列为空 | `SelectL` 或 `SelectR` |

在[发送五个整数的示例](example_test.go#L33)中，发送方每次先选择左分支，再发送一个整数。发送四次后，两个队列都已满。对端执行 `Offer` 后，第五次分支选择可以成功，整数仍需等到对端执行 `Recv` 才能入队。

处理套接字输入时，先让适配器通过对端发送解码后的值，再重试接收。驱动程序可以用 [takt](https://code.hybscloud.com/takt) 路由后端完成事件，用 [tempo](https://code.hybscloud.com/tempo) 跟踪事件历史，用 [cove](https://code.hybscloud.com/cove) 在[每次尝试前检查权限](agents/advance.md)。

## 会话操作

### 分支

要根据收到的值在本地做决定，可以使用 `RecvBind`。要告诉对端走哪个分支，可以选择一个标签。这里左分支传送一个整数，右分支直接结束。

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

`Loop` 用 `kont.Left` 中的状态继续循环，用 `kont.Right` 中的结果结束循环。这里双方约定传递三个整数。如果数量不固定，可以[在每个整数之前选择一个分支，结束时选择另一个分支](rec_test.go#L15)。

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

要移交另一个会话的一端，发送它的 `*sess.Endpoint`。如果发送受阻，所有权仍归发送方。指针成功入队后，端点处于传递途中。接收方将指针出队时取得所有权，随后就可以与原来的对端通信。

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

### 错误处理

`RunError` 和 `RunErrorExpr` 遇到第一个类型匹配且未被捕获的 `Throw` 时就会停止。**先检查 `thrown`。** 如果它非 nil，`*thrown` 就是中止原因，另一方的结果可能尚未确定。如果它为 nil，双方的本地结果都已确定。

服务端对 `42` 正常回复，对 `-1` 则在客户端等待回复时拒绝请求。每次循环都会重新构建两个角色。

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

自行调度时，Expr 角色可直接传给 `StepError[E]`，Cont 角色先用 `sess.Reify(role)` 转换。遇到类型匹配且未捕获的错误时，`AdvanceError[E]` 返回最终结果 `Left`。如果是队列受阻，它仍会返回原来的挂起对象供重试。

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
cause, ok := result.GetLeft()
fmt.Println(cause, ok, next == nil, err) // boom true true <nil>
```

## 使用约定

调用方负责协调端点的访问。传输层不检查并发使用或关闭后继续使用端点的情况。

- **协议顺序。** Go 在本地检查每个操作。调用方要确保每条分支上双方的操作一一对应。数据与分支选择分别传输，即使双方的操作顺序不一致，也可能都运行到结束。
- **数据类型。** 对于 `Recv[T]`，队列中的值 `v` 必须能通过类型断言 `v.(T)`。`Send[any]` 发送的 `[]byte` 可由 `Recv[[]byte]` 接收，即使它是有类型的 nil 切片。`any(nil)` 这样的 nil 接口没有动态类型。
- **所有权。** 每个端点和仍可恢复的挂起对象在同一时刻只能有一个所有者。若要放弃挂起的操作，请在没有重试进行时调用一次 `Discard`。之前完成的传递仍然有效。参见[共享存储和端点委托](agents/ownership.md)。
- **关闭。** 执行 `Close` 后停止使用该端点。关闭只在本地生效，对端尚未完成的接收会继续等待。若对端需要知道何时结束，请显式发送结束标记。
- **复用。** 使用 `ExprSendThen` 等融合构造函数时，每次运行都要[重新构建角色](step_test.go#L18)，包括共用的后续部分。复制尚未完成的 `Reify` 结果时，所有副本共享同一次调用。

## API

| 操作 | Cont | Expr |
|---|---|---|
| 消息收发与关闭 | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| 分支选择 | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| 循环 | `Loop` | `ExprLoop` |
| 带类型的错误 | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| 转换 | `Reify` → Expr | `Reflect` → Cont |

参见[基准测试指南](BENCHMARKS.md)，比较完整会话的开销和队列已满时重试一次的开销。

## 参考文献

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. https://doi.org/10.1007/3-540-57208-2_35
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. https://doi.org/10.1007/BFb0053567
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2-3 (2014), 384–418. https://doi.org/10.1017/S095679681400001X
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. https://doi.org/10.1145/2837614.2837634
- Sam Lindley and J. Garrett Morris. 2022. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. https://doi.org/10.1201/9781003337331-12
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), 1–29. https://doi.org/10.1145/3290341

## 依赖项

- [atomix](https://code.hybscloud.com/atomix) 为会话编号和关闭计数提供原子操作。
- [kont](https://code.hybscloud.com/kont) 表示操作及其延续。
- [iox](https://code.hybscloud.com/iox) 提供 `ErrWouldBlock` 和自适应退避。
- [lfq](https://code.hybscloud.com/lfq) 提供无锁的单生产者单消费者队列。

## 许可证

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
