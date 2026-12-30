# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | [简体中文](README.zh-CN.md) | [Español](README.es.md) | **日本語** | [Français](README.fr.md)

Go で記述する型付きの二者間通信プロトコル。

## 概要

`sess` は、容量に上限のあるメモリ内キューを使って二者間の通信プロトコルを記述し、実行するための Go パッケージです。参加者ごとに、次に何を送受信するか、どの分岐を選ぶかを*ロール*として記述します。二つのロールをまとめて実行することも、イベントループから一操作ずつ進めることもできます。

次の例では、クライアントは `SendThen` で `42` を送った後、自分のエンドポイントを閉じます。サーバー側では、`RecvBind` が受け取った整数を関数に渡し、その関数が後続の処理を組み立てます。`Run` は二つのロールを接続し、それぞれの実行結果を返します。

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

`42` がキューに入った時点で送信は成功します。両方のロールが終了すると、`Run` はそれぞれのロールの戻り値 `"ok"` と `"got 42"` をまとめて返します。クライアントがサーバーでの処理完了を確認するには、[データを使い終えた時点でサーバーから応答を返します](example_test.go#L16)。

[ステップ実行](#ステップ実行)では、受信時にキューが空であったり、送信時に満杯であったりすると、操作は保留になります。*サスペンション*は、その操作と後続の処理をまとめて保持します。相手に実行の機会を与えてから保留中の操作を再試行すれば、すでに送った値を再送せずに済みます。

## インストール

```sh
go get code.hybscloud.com/sess
```

Go 1.27 以降が必要です。本番用のビルドとベンチマークには [Atomix Go](https://github.com/hayabusa-cloud/go/releases) を使用してください。

以下の例では `fmt`、`code.hybscloud.com/sess`、[kont](https://code.hybscloud.com/kont)、[iox](https://code.hybscloud.com/iox) を使用します。

## 実行モデル

ロールが操作を要求し、実行側がその操作を行って結果を返します。`kont` では、この要求を*代数的エフェクト*として表します。操作に続く処理を **Cont**（`kont.Eff[A]`）では Go の関数で、**Expr**（`kont.Expr[A]`）では明示的なフレームで表します。次の二つの受信側ロールはどちらも、自分のエンドポイントを閉じて受け取った整数を返します。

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

ランナーは二つのロールを交互に実行します。相手が終了した後も、キューに残ったメッセージを受信できます。実行中の各ロールに一度ずつ順番が回っても、すべてのロールがキュー操作で待たされ、どのロールも進めなければ、ランナーは `panic` を起こします。たとえば、両方が受信から始めると、どちらも先に進めません。

相手にも順番が回るように、コールバックは速やかに制御を返してください。一方のロールだけを実行する場合は、相手が独立して処理を進められるようにします。

### ステップ実行

`sess.New` は相互に接続された一対のエンドポイントを作成します。この例では、`sess.Step` が受信の直前で停止します。最初の `Advance` 呼び出しではキューが空なので、すぐに制御が戻ります。送信側が `42` をキューに入れた後、受信側は同じサスペンションで再試行します。

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

最初の呼び出しでは `iox.ErrWouldBlock` が返り、`pending` は元の `h` と同じです。`Advance` は成功すると元のサスペンションを消費します。新しいサスペンションが返ったら、それを使って次の操作に進みます。**返されたサスペンションが nil なら、結果は確定しています。** セッションの転送層が `iox.ErrMore` を返すことはありません。

### バックプレッシャー

通信の方向ごとに独立したキューが二つあり、それぞれ 4 件まで格納できます。一方はデータを、もう一方は分岐の選択を保持します。順序はキューごとに保たれます。要素を取り出すと、そのキューにだけ空きができます。

| 保留中の操作 | 待機の理由 | 再試行のきっかけとなる相手の操作 |
|---|---|---|
| `Send[T]` | データキューが満杯 | `Recv` |
| `Recv[T]` | データキューが空 | `Send` |
| `SelectL` または `SelectR` | 選択キューが満杯 | `Offer` |
| `Offer` | 選択キューが空 | `SelectL` または `SelectR` |

[5 件のデータを送る例](example_test.go#L33)では、送信側は整数を送る前に毎回左の分岐を選びます。4 件送ると両方のキューが満杯になります。受信側が `Offer` を実行すると、5 回目の分岐選択をキューに入れられます。5 個目の整数を送るには、さらに受信側の `Recv` を待つ必要があります。

ソケットから入力を受け取る場合は、アダプターがデコードした値を相手側のエンドポイントから送信してから、受信を再試行します。ドライバーは [takt](https://code.hybscloud.com/takt) でバックエンドの完了通知を振り分け、[tempo](https://code.hybscloud.com/tempo) でイベント履歴を追跡し、[cove](https://code.hybscloud.com/cove) で[試行のたびに実行許可を確認](agents/advance.md)できます。

## セッション操作

### 分岐

受け取った値に基づいて手元で判断するには `RecvBind` を使います。双方が同じ分岐に進むには、一方がラベルを選び、もう一方が `OfferBranch` でその選択を受け取ります。この例では左の分岐で整数を送り、右の分岐ではすぐに終了します。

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

`Loop` は `kont.Left` の状態で次の反復を始め、`kont.Right` を受け取るとその結果を返して終了します。ここでは整数を三つやり取りすることを双方であらかじめ決めています。件数が変わる場合は、[各データの前に一方の分岐を選び、終了時にもう一方を選びます](rec_test.go#L15)。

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

セッションの一端を引き渡すには、別のセッションを通じてその `*sess.Endpoint` を送ります。送信が保留になった場合、所有権は送信側に残ります。ポインターがキューに入ってから受信側が取り出すまでは引き渡しの途中です。取り出した時点で受信側が所有権を取得し、元の通信相手とやり取りできるようになります。

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

[印刷の承認例](approval_example_test.go)では、原稿の版ごとに専用のセッションを用意します。編集者は一方のエンドポイントを原稿と一緒にプリンターに送り、もう一方を使って判断を伝え、処理結果を受け取ります。

新しい版がプリンターの受信キューに入ると、その版が承認の対象になります。編集者は次の処理に移る前に承認者を変更できます。印刷するか取り下げるかの決定は、キューに入れた時点で確定します。どちらを選んでも、編集者は各版の処理結果を受け取ります。[新しい版の処理が先に終わる場合](approval_test.go#L101)も同じです。

### エラー処理

ロール内で失敗する可能性のある操作には [`sess.Local[E, A]`](local_test.go#L16) を使います。`Eval` が `Right` を返すと、ロールは `A` 型の値を受け取って処理を再開します。`Left` を返すと、`E` 型のエラーが送出されます。

`RunError` と `RunErrorExpr` は、ペア全体の結果を一つの [`sess.Result`](result.go) として返します。両方のロールが成功すると、`Values()` で両方の値を取得できます。どちらかのロールが `Left` で終了した時点で、ペアの実行は停止します。このとき、エラーが nil でも `Cause()` はエラーと `true` を返します。

反復のたびに二つのロールを新しく組み立てます。サーバーは `42` を受け取ると応答を返します。`-1` を受け取ると、クライアントが応答を待っている間にエラーを送出します。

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

[`First()` と `Second()`](result_test.go#L15) は引数の順に各ロールの結果を返します。`-1` の場合、サーバーは `sess.Failed`、応答を待っていたクライアントは `sess.Discarded` になります。すでに成功したロールは、返した値と `sess.Succeeded` の状態を保持します。

型付きエラーをステップごとに扱うには、`StepError[E]` に Expr のロールを渡します。Cont のロールは先に `sess.Reify(role)` で変換します。`AdvanceError[E]` は呼び出すたびに 1 つの操作を試みます。**結果を読むのは `next` が nil のときだけです。** [受信がブロックした場合](example_test.go#L98)は、再試行用に同じサスペンションが返ります。再試行が成功しても、次のステップで `Throw` を処理する必要がある場合があります。

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
if err == nil && next == nil {
	cause, ok := result.GetLeft()
	fmt.Println(cause, ok) // boom true
}
```

## 利用上の契約

エンドポイントへのアクセスは呼び出し側で調整します。転送層は、エンドポイントの同時使用や終了後の使用を検査しません。

- **操作の順序。** Go は個々の操作の型を検査します。各分岐で、送信には受信を、分岐の選択にはその選択を受け取る操作を対応させてください。データと分岐の選択は別々のキューを通るため、操作の順序が一致しなくても双方が終了する場合があります。
- **データの型。** `Recv[T]` では、キュー内の値 `v` に対する型アサーション `v.(T)` が成功する必要があります。`Send[any]` で送った `[]byte` は、型付きの nil スライスでも `Recv[[]byte]` で受信できます。`any(nil)` のような nil インターフェースには動的な型がありません。
- **所有権。** 各エンドポイントと保留中の各サスペンションは、それぞれ一度に一つの処理主体が所有します。保留中の操作を中止するには、再試行中でないことを確認して `Discard` を一度だけ呼び出します。完了した転送は取り消されません。[共有メモリと委譲](agents/ownership.md)
- **終了。** `Close` の後はそのエンドポイントの使用を終えます。終了はローカルな操作です。相手が受信を完了するにはメッセージが必要です。終了を知らせるには、明示的な終了マーカーを送ります。
- **再利用。** `ExprSendThen` などの融合コンストラクターを使う場合は、共通の後続処理も含めて、実行のたびに[ロールを組み立て直します](step_test.go#L18)。`Reify` が返した保留中の結果をコピーしても、すべてのコピーが一回の呼び出しを共有します。

## API

| 操作 | Cont | Expr |
|---|---|---|
| 送受信と終了 | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| 分岐 | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| 反復 | `Loop` | `ExprLoop` |
| [型付きエラー](agents/roles.md#handle-typed-errors) | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| 変換 | `Reify` → Expr | `Reflect` → Cont |

一連のやり取り全体と、満杯のキューでの一回の再試行を比較するには、[ベンチマークガイド](BENCHMARKS.md)を参照してください。

## 参考文献

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. DOI `10.1007/3-540-57208-2_35`. [Extended version (PDF)](https://www.kurims.kyoto-u.ac.jp/~kyodo/kokyuroku/contents/pdf/0851-05.pdf)
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. DOI `10.1007/BFb0053567`. [Archived manuscript (PDF)](https://web.archive.org/web/20250708055258/https://www.di.fc.ul.pt/~vv/papers/honda.vasconcelos.kubo_language-primitives.pdf)
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2–3 (May 2014), 384–418. DOI `10.1017/S095679681400001X`. [PDF](https://homepages.inf.ed.ac.uk/wadler/papers/propositions-as-sessions/propositions-as-sessions-jfp.pdf)
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. DOI `10.1145/2837614.2837634`. [PDF](https://kar.kent.ac.uk/57481/1/popl16-orchard-yoshida.pdf)
- Sam Lindley and J. Garrett Morris. 2017. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. DOI `10.1201/9781003337331-12`. [Author manuscript (PDF)](https://homepages.inf.ed.ac.uk/slindley/papers/fst.pdf)
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), Article 28, 1–29. DOI `10.1145/3290341`. [Corrected version (PDF)](https://simonjf.com/writing/zap.pdf)

## 依存パッケージ

- [atomix](https://code.hybscloud.com/atomix) はセッション番号の割り当てと終了操作の集計に使うアトミックカウンターを提供します。
- [kont](https://code.hybscloud.com/kont) は操作とその継続を表現します。
- [iox](https://code.hybscloud.com/iox) は `ErrWouldBlock` と適応型バックオフを提供します。
- [lfq](https://code.hybscloud.com/lfq) は単一生産者・単一消費者向けのロックフリーキューを提供します。

## ライセンス

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
