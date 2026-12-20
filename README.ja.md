# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | [简体中文](README.zh-CN.md) | [Español](README.es.md) | **日本語** | [Français](README.fr.md)

Go で記述する型付きの二者間通信プロトコル。

## 概要

`sess` は、容量に上限のあるメモリ内キューでやり取りする二者の振る舞いを記述し、実行するための Go パッケージです。各参加者の振る舞いを表すプログラムを*ロール*と呼びます。ロールには、次に何を送受信するか、どの分岐を選ぶかを記述します。

クライアントが整数を送り、サーバーが受け取る例を考えます。`SendThen` は送信後の処理を指定します。`RecvBind` は受け取った値を関数に渡し、その関数がサーバーの後続処理を組み立てます。`Run` は両方のロールを接続し、それぞれの実行結果を返します。

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

`"ok"` はクライアント自身が返した値です。送信の成功は、`42` がキューに入ったことを意味します。サーバーでの処理完了を確認するには、[データを使い終えた時点でサーバーから応答を返します](example_test.go#L16)。

同じロールをアプリケーションのイベントループから実行することもできます。キューが空または満杯で先に進めないときは、保留中の操作とその後の処理をまとめて*サスペンション*に保持します。ドライバーは相手に実行の機会を与えてから、すでに送った値を再送することなく、保留中の操作だけを再試行できます。

## インストール

```sh
go get code.hybscloud.com/sess
```

Go 1.27 以降が必要です。本番用のビルドとベンチマークには [Atomix Go](https://github.com/hayabusa-cloud/go/releases) を使用してください。

以下の例では `fmt`、`code.hybscloud.com/sess`、[kont](https://code.hybscloud.com/kont)、[iox](https://code.hybscloud.com/iox) を使用します。

## 実行モデル

セッションの各操作は `kont` の代数的エフェクトです。ロールが操作を要求し、実行側がその応答を返します。**Cont**（`kont.Eff[A]`）は後続処理を Go の関数で記述し、**Expr**（`kont.Expr[A]`）は明示的なフレームに保存します。次の二つの受信側ロールはどちらも、自分のエンドポイントを閉じて受信した整数を返します。

```go
contReceiver := sess.RecvBind(sess.CloseDone[int])
exprReceiver := sess.ExprRecvBind(sess.ExprCloseDone[int])

_, a := sess.Run(sess.SendThen(42, sess.CloseDone("ok")), contReceiver)
_, b := sess.RunExpr(sess.ExprSendThen(42, sess.ExprCloseDone("ok")), exprReceiver)
fmt.Println(a, b) // 42 42
```

| 実行方法 | Cont | Expr |
|---|---|---|
| エンドポイントのペアを作成し、呼び出し元の goroutine で両方のロールを実行する | `sess.Run` | `sess.RunExpr` |
| 既存のエンドポイントで一方のロールを実行する | `sess.Exec` | `sess.ExecExpr` |
| ドライバーが操作ごとに実行のタイミングを決める | `kont.Step` → `sess.Advance` | `sess.Step` → `sess.Advance` |

両方のロールをまとめて実行する場合、どちらも進めなくなると、少し待ってから再試行します。相手にも実行の機会が回るよう、コールバックは速やかに制御を返してください。一方のロールだけを実行する場合は、相手の操作を待つことがあるため、相手が独立して実行を進められるようにします。

### ステップ実行

`sess.New` は接続済みのエンドポイントを二つ作成します。この例では `sess.Step` が受信操作の手前で停止します。`Advance` は受信を一度だけ試み、キューが空なのですぐに制御を返します。相手が送信した後、ドライバーは同じサスペンションを使って再試行します。

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

**返されたサスペンションが nil になった時点で結果を使います。** `Advance` が成功すると元のサスペンションは消費され、新しいサスペンションが返る場合があります。`iox.ErrWouldBlock` が返った場合は元のサスペンションを保持します。セッションの転送層が `iox.ErrMore` を返すことはありません。

### バックプレッシャー

通信の方向ごとに独立したキューが二つあり、それぞれ 4 件まで格納できます。一方はデータを、もう一方は分岐の選択を運びます。順序はキューごとに保たれます。どちらが満杯かによって、空きを作るために相手が行う操作が決まります。

| 保留中の操作 | 待機の理由 | 再試行のきっかけとなる相手の操作 |
|---|---|---|
| `Send[T]` | データキューが満杯 | `Recv` |
| `Recv[T]` | データキューが空 | `Send` |
| `SelectL` または `SelectR` | 選択キューが満杯 | `Offer` |
| `Offer` | 選択キューが空 | `SelectL` または `SelectR` |

[5 件のデータを送る例](example_test.go#L33)では、毎回左の分岐を選んでから整数を送ります。4 件送ると両方のキューが満杯になります。相手が `Offer` を実行すると 5 件目の分岐を選べますが、整数を送るには相手の `Recv` を待つ必要があります。

ソケットから入力を受け取る場合は、アダプターがデコードした値を相手側のエンドポイントから送信してから、受信を再試行します。ドライバーは [takt](https://code.hybscloud.com/takt) でバックエンドの完了通知を振り分け、[tempo](https://code.hybscloud.com/tempo) でイベント履歴を追跡し、[cove](https://code.hybscloud.com/cove) で[試行のたびに実行許可を確認](agents/advance.md)できます。

## セッション操作

### 分岐

受け取った値を使って手元で判断するには `RecvBind` を使います。どの分岐に進むかを相手に伝えるにはラベルを選択します。この例では左の分岐で整数を送り、右の分岐ではすぐに終了します。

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

### 再帰的なプロトコル

`Loop` は `kont.Left` の状態で反復を続け、`kont.Right` の結果を返して終了します。ここでは双方が整数を三つやり取りすることをあらかじめ決めています。件数が変わる場合は、[各データの前に一方の分岐を選び、終了時にもう一方を選びます](rec_test.go#L15)。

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

### エンドポイントの委譲

別のセッションの一端を引き渡すには、その `*sess.Endpoint` を送ります。送信が保留になった場合、所有権は送信側に残ります。ポインターがキューに入ってから受信側が取り出すまでは引き渡しの途中です。取り出した時点で受信側が新しい所有者となり、元の通信相手とやり取りできます。

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

### エラー処理

`RunError` と `RunErrorExpr` は、指定した型に一致する未捕捉の `Throw` を最初に処理した時点で停止します。**まず `thrown` を確認してください。** nil 以外なら `*thrown` が中止の原因で、もう一方の結果はまだ確定していない場合があります。nil なら両方の結果が確定しています。

サーバーは `42` に応答しますが、`-1` の場合はクライアントが応答を待っている間に要求を拒否します。反復のたびに両方のロールを新しく組み立てます。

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

ドライバーで実行する場合は、`StepError[E]` に Expr のロールを渡します。Cont の場合は先に `sess.Reify(role)` で変換します。型の一致する未捕捉のエラーに対し、`AdvanceError[E]` は最終結果として `Left` を返します。キューの状態で操作が進まない場合は、再試行用に同じサスペンションを返します。

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
cause, ok := result.GetLeft()
fmt.Println(cause, ok, next == nil, err) // boom true true <nil>
```

## 利用上の契約

エンドポイントへのアクセスは呼び出し側で調整します。転送層は、エンドポイントの同時使用や終了後の使用を検査しません。

- **操作の順序。** Go が型を検査する単位は個々の操作です。各分岐で両者の操作が対応するようにしてください。データと分岐の選択は別々に届くため、操作の順序が一致しなくても双方が終了する場合があります。
- **データの型。** `Recv[T]` では、キュー内の値 `v` に対する型アサーション `v.(T)` が成功する必要があります。`Send[any]` で送った `[]byte` は、型付きの nil スライスでも `Recv[[]byte]` で受信できます。`any(nil)` のような nil インターフェースには動的な型がありません。
- **所有権。** 各エンドポイントと保留中の各サスペンションは、それぞれ一度に一つの処理主体が所有します。保留中の操作を中止するには、再試行中でないことを確認して `Discard` を一度だけ呼び出します。完了した転送は取り消されません。[共有メモリと委譲](agents/ownership.md)
- **終了。** `Close` の後はそのエンドポイントの使用を終えます。終了はローカルな操作なので、相手側の受信待ちは続きます。終了を知らせる必要がある場合は明示的な終了マーカーを送ります。
- **再利用。** `ExprSendThen` などの融合コンストラクターを使う場合は、共通の後続処理も含めて、実行のたびに[ロールを組み立て直します](step_test.go#L18)。`Reify` が返した保留中の結果をコピーしても、すべてのコピーが一回の呼び出しを共有します。

## API

| 操作 | Cont | Expr |
|---|---|---|
| 送受信と終了 | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| 分岐 | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| 反復 | `Loop` | `ExprLoop` |
| 型付きエラー | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| 変換 | `Reify` → Expr | `Reflect` → Cont |

一連のやり取り全体と、満杯のキューでの一回の再試行を比較するには、[ベンチマークガイド](BENCHMARKS.md)を参照してください。

## 参考文献

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. https://doi.org/10.1007/3-540-57208-2_35
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. https://doi.org/10.1007/BFb0053567
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2-3 (2014), 384–418. https://doi.org/10.1017/S095679681400001X
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. https://doi.org/10.1145/2837614.2837634
- Sam Lindley and J. Garrett Morris. 2022. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. https://doi.org/10.1201/9781003337331-12
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), 1–29. https://doi.org/10.1145/3290341

## 依存パッケージ

- [atomix](https://code.hybscloud.com/atomix) はセッション識別子と終了回数のカウンターにアトミック操作を提供します。
- [kont](https://code.hybscloud.com/kont) は操作とその継続を表現します。
- [iox](https://code.hybscloud.com/iox) は `ErrWouldBlock` と適応型バックオフを提供します。
- [lfq](https://code.hybscloud.com/lfq) は単一生産者・単一消費者向けのロックフリーキューを提供します。

## ライセンス

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
