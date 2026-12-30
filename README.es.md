# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | [简体中文](README.zh-CN.md) | **Español** | [日本語](README.ja.md) | [Français](README.fr.md)

Protocolos tipados entre dos participantes en Go.

## Descripción general

El paquete `sess` permite definir y ejecutar en Go protocolos entre dos participantes que se comunican mediante colas en memoria de capacidad limitada. Cada participante tiene un *rol* que indica qué debe enviar, recibir o elegir a continuación. Puedes ejecutar ambos roles juntos o dejar que un bucle de eventos los haga avanzar paso a paso.

En este ejemplo, el cliente usa `SendThen` para enviar `42` y cerrar después su extremo de la sesión. En el servidor, `RecvBind` pasa el entero recibido a una función que construye el resto del rol. `Run` conecta los dos roles y devuelve el resultado de cada uno.

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

El envío se completa en cuanto `42` entra en la cola. Cuando ambos roles terminan, `Run` devuelve los dos resultados locales, `"ok"` y `"got 42"`. Si el cliente necesita una confirmación, [haz que el servidor responda cuando termine de usar los datos](example_test.go#L16).

Al [ejecutar un rol paso a paso](#ejecución-paso-a-paso), puedes encontrar la cola vacía al recibir o llena al enviar. Una *suspensión* conserva la operación pendiente y el resto del rol. Da paso al otro participante y vuelve a intentar la operación sin repetir los envíos anteriores.

## Instalación

```sh
go get code.hybscloud.com/sess
```

Se requiere Go 1.27 o posterior. Usa [Atomix Go](https://github.com/hayabusa-cloud/go/releases) para las compilaciones de producción y las pruebas de rendimiento.

Los ejemplos usan `fmt`, `code.hybscloud.com/sess`, [kont](https://code.hybscloud.com/kont) e [iox](https://code.hybscloud.com/iox).

## Modelo de ejecución

El rol solicita una operación. El ejecutor la realiza y le devuelve el resultado. En `kont`, cada solicitud es un *efecto algebraico*. Para describir lo que sigue, **Cont** (`kont.Eff[A]`) usa funciones de Go y **Expr** (`kont.Expr[A]`) usa marcos explícitos de continuación. Los dos receptores siguientes cierran su extremo de la sesión y devuelven el entero recibido.

```go
contReceiver := sess.RecvBind(sess.CloseDone[int])
exprReceiver := sess.ExprRecvBind(sess.ExprCloseDone[int])

_, a := sess.Run(sess.SendThen(42, sess.CloseDone("ok")), contReceiver)
_, b := sess.RunExpr(sess.ExprSendThen(42, sess.ExprCloseDone("ok")), exprReceiver)
fmt.Println(a, b) // 42 42
```

| Planificación | Cont | Expr |
|---|---|---|
| Crear un par de extremos y ejecutar ambos roles en la goroutine que hizo la llamada | `sess.Run` | `sess.RunExpr` |
| Ejecutar un rol en un extremo existente | `sess.Exec` | `sess.ExecExpr` |
| Dejar que el controlador programe cada operación | `kont.Step` → `sess.Advance` | `sess.Step` → `sess.Advance` |

El ejecutor alterna entre los dos roles. Un rol puede seguir leyendo los mensajes en cola cuando el otro ya ha terminado. Si todos los roles pendientes pasan una ronda completa esperando en una cola sin avanzar, el ejecutor provoca un `panic`. Por ejemplo, si ambos empiezan esperando un mensaje, ninguno puede avanzar.

Procura que los callbacks devuelvan el control enseguida para que el otro rol pueda ejecutarse. Al ejecutar un solo extremo, asegúrate de que el otro pueda avanzar de forma independiente.

### Ejecución paso a paso

`sess.New` crea dos extremos conectados. Aquí `sess.Step` se detiene justo antes de recibir. La primera llamada a `Advance` encuentra la cola vacía y devuelve el control de inmediato. Una vez que el emisor pone `42` en la cola, el receptor vuelve a intentarlo con la misma suspensión.

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

La primera llamada devuelve `iox.ErrWouldBlock`, por lo que `pending` sigue siendo `h`. Cuando `Advance` tiene éxito, consume la suspensión anterior. Si devuelve una nueva, úsala en el siguiente paso. **Si la suspensión devuelta es nil, el resultado es definitivo.** El transporte de sesión nunca devuelve `iox.ErrMore`.

### Contrapresión

En cada sentido hay dos colas independientes de cuatro posiciones. Una almacena los datos y la otra, las elecciones de rama. Cada cola conserva su propio orden. Extraer un elemento de una cola solo libera espacio en esa cola.

| Operación pendiente | Motivo de la espera | Acción del otro extremo que permite reintentar |
|---|---|---|
| `Send[T]` | Cola de datos llena | `Recv` |
| `Recv[T]` | Cola de datos vacía | `Send` |
| `SelectL` o `SelectR` | Cola de elecciones llena | `Offer` |
| `Offer` | Cola de elecciones vacía | `SelectL` o `SelectR` |

En el [ejemplo de cinco elementos](example_test.go#L33), el emisor elige la rama izquierda antes de enviar cada entero. Los primeros cuatro elementos llenan ambas colas. Cuando el receptor ejecuta `Offer`, ya hay sitio para la quinta elección. El quinto entero aún debe esperar a que el receptor ejecute `Recv`.

Para recibir datos de un socket, haz que el adaptador envíe el valor decodificado por el otro extremo de la sesión antes de reintentar la recepción. Un controlador puede usar [takt](https://code.hybscloud.com/takt) para dirigir las notificaciones de finalización del backend, [tempo](https://code.hybscloud.com/tempo) para seguir el historial de eventos y [cove](https://code.hybscloud.com/cove) para [comprobar los permisos antes de cada intento](agents/advance.md).

## Operaciones de sesión

### Ramificación

Un rol puede usar `RecvBind` para tomar una decisión local a partir de un valor recibido. Si los dos roles deben seguir la misma rama, uno elige una etiqueta y el otro la recibe con `OfferBranch`. Aquí la rama izquierda transmite un entero y la derecha termina de inmediato.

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

### Protocolos recursivos

`Loop` inicia la siguiente iteración con el estado de `kont.Left` o termina con el resultado de `kont.Right`. Aquí ambos roles esperan intercambiar exactamente tres enteros. Si la cantidad varía, [elige una rama antes de cada elemento y la otra para terminar](rec_test.go#L15).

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

### Delegación

Para ceder un extremo de una sesión, envía su `*sess.Endpoint` a través de otra sesión. Si el envío no puede avanzar, el emisor conserva la propiedad. Cuando el puntero entra en la cola, el extremo queda en tránsito. Al extraer el puntero, el receptor adquiere la propiedad del extremo y ya puede comunicarse con el interlocutor original.

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

En el [ejemplo de aprobación para imprimir](approval_example_test.go), cada borrador tiene su propia sesión. El editor envía un extremo a la impresora junto con el texto y conserva el otro para comunicar su decisión y recibir la confirmación.

Un borrador solo sustituye al anterior cuando entra en la cola de la impresora. El editor puede cambiar de revisor entre turnos. La decisión de imprimir o retirar el borrador es definitiva en cuanto el editor la pone en cola. En ambos casos, el editor recoge la confirmación de ese borrador aunque [otro más reciente se procese antes](approval_test.go#L101).

### Gestión de errores

Usa [`sess.Local[E, A]`](local_test.go#L16) para una operación que pueda fallar dentro de un rol. Su función `Eval` devuelve `Right` para reanudar el rol con un valor de tipo `A` o `Left` para lanzar un error de tipo `E`.

`RunError` y `RunErrorExpr` devuelven un solo [`sess.Result`](result.go) para el par. `Values()` devuelve ambos valores si los dos roles terminan con éxito. Cuando un rol termina con `Left`, la ejecución del par se detiene. `Cause()` devuelve entonces el error y `true`, incluso si el error es nil.

Cada iteración crea un nuevo par de roles. El servidor responde a `42`. Si recibe `-1`, lanza un error mientras el cliente espera la respuesta.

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

[`First()` y `Second()`](result_test.go#L15) siguen el orden de los argumentos. Para `-1`, el servidor indica `sess.Failed` y el cliente que espera la respuesta indica `sess.Discarded`. Un rol que ya había terminado con éxito conserva su valor e indica `sess.Succeeded`.

Para gestionar errores tipados paso a paso, pasa un rol Expr a `StepError[E]`. Si el rol es Cont, conviértelo primero con `sess.Reify(role)`. Cada llamada a `AdvanceError[E]` intenta una sola operación. **Lee el resultado solo cuando `next` sea nil.** Si [la recepción se bloquea](example_test.go#L98), la llamada devuelve la misma suspensión para volver a intentarlo. El reintento puede tener éxito y dejar un `Throw` para el paso siguiente.

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
if err == nil && next == nil {
	cause, ok := result.GetLeft()
	fmt.Println(cause, ok) // boom true
}
```

## Contrato de uso

Quien llama a la API coordina el acceso a los extremos. El transporte omite las comprobaciones de uso simultáneo y de uso después del cierre.

- **Orden del protocolo.** Go comprueba los tipos de cada operación por separado. En cada rama, empareja cada envío con una recepción y cada elección con la operación que la recibe. Los datos y las elecciones viajan en colas distintas, de modo que ambos roles pueden terminar aunque discrepen en el orden de las operaciones.
- **Datos.** Para `Recv[T]`, el valor `v` de la cola debe satisfacer la aserción de tipo `v.(T)`. Un `Send[any]` que envía un `[]byte` es compatible con `Recv[[]byte]`, incluso si el slice es nil y conserva su tipo. Una interfaz nil como `any(nil)` carece de tipo dinámico.
- **Propiedad.** Asigna a cada extremo y a cada suspensión activa un solo propietario a la vez. Para abandonar una operación pendiente, llama a `Discard` una sola vez cuando no haya ningún reintento en curso. Las transferencias ya realizadas se mantienen. [Almacenamiento compartido y delegación](agents/ownership.md)
- **Cierre.** Deja de usar el extremo después de `Close`. El cierre es local. Una recepción pendiente sigue necesitando un mensaje. Envía una marca de fin explícita si el receptor la necesita.
- **Reutilización.** Si usas constructores fusionados de Expr como `ExprSendThen`, [vuelve a construir los roles](step_test.go#L18) en cada ejecución, incluidos los tramos finales compartidos. Las copias de un resultado pendiente de `Reify` comparten una sola invocación.

## API

| Operación | Cont | Expr |
|---|---|---|
| Intercambio y cierre | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| Elección | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| Repetición | `Loop` | `ExprLoop` |
| [Errores tipados](agents/roles.md#handle-typed-errors) | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| Conversión | `Reify` → Expr | `Reflect` → Cont |

Consulta la [guía de medición](BENCHMARKS.md) para comparar intercambios completos con reintentos individuales en una cola llena.

## Referencias

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. DOI `10.1007/3-540-57208-2_35`. [Extended version (PDF)](https://www.kurims.kyoto-u.ac.jp/~kyodo/kokyuroku/contents/pdf/0851-05.pdf)
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. DOI `10.1007/BFb0053567`. [Archived manuscript (PDF)](https://web.archive.org/web/20250708055258/https://www.di.fc.ul.pt/~vv/papers/honda.vasconcelos.kubo_language-primitives.pdf)
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2–3 (May 2014), 384–418. DOI `10.1017/S095679681400001X`. [PDF](https://homepages.inf.ed.ac.uk/wadler/papers/propositions-as-sessions/propositions-as-sessions-jfp.pdf)
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. DOI `10.1145/2837614.2837634`. [PDF](https://kar.kent.ac.uk/57481/1/popl16-orchard-yoshida.pdf)
- Sam Lindley and J. Garrett Morris. 2017. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. DOI `10.1201/9781003337331-12`. [Author manuscript (PDF)](https://homepages.inf.ed.ac.uk/slindley/papers/fst.pdf)
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), Article 28, 1–29. DOI `10.1145/3290341`. [Corrected version (PDF)](https://simonjf.com/writing/zap.pdf)

## Dependencias

- [atomix](https://code.hybscloud.com/atomix) proporciona contadores atómicos para la numeración de las sesiones y las operaciones de cierre.
- [kont](https://code.hybscloud.com/kont) representa las operaciones y sus continuaciones.
- [iox](https://code.hybscloud.com/iox) proporciona `ErrWouldBlock` y una estrategia de espera adaptativa.
- [lfq](https://code.hybscloud.com/lfq) proporciona colas sin bloqueos para un solo productor y un solo consumidor.

## Licencia

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
