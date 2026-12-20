# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | [简体中文](README.zh-CN.md) | **Español** | [日本語](README.ja.md) | [Français](README.fr.md)

Protocolos tipados entre dos participantes en Go.

## Descripción general

El paquete `sess` permite definir y ejecutar en Go los dos lados de una conversación a través de colas en memoria de capacidad limitada. Cada participante desempeña un *rol*, un programa que indica qué envía, qué recibe o qué rama elige en cada paso.

Supongamos que un cliente envía un entero y un servidor lo recibe. `SendThen` describe qué hacer después del envío. `RecvBind` pasa el valor recibido a una función que construye el resto del rol del servidor. `Run` conecta ambos roles y devuelve sus respectivos resultados.

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

El valor `"ok"` es el resultado local del cliente. Que el envío haya tenido éxito significa que `42` entró en la cola. Si el cliente necesita confirmar que el servidor terminó de procesar los datos, [el servidor puede responder](example_test.go#L16) cuando deje de usarlos.

El bucle de eventos de la aplicación también puede ejecutar ese mismo rol. Si una cola está vacía o llena, una *suspensión* conserva la operación pendiente y el resto del rol. El controlador puede dar paso al otro participante y reintentar la operación sin repetir los envíos anteriores.

## Instalación

```sh
go get code.hybscloud.com/sess
```

Se requiere Go 1.27 o posterior. Para las compilaciones de producción y medir el rendimiento, usa [Atomix Go](https://github.com/hayabusa-cloud/go/releases).

Los ejemplos usan `fmt`, `code.hybscloud.com/sess`, [kont](https://code.hybscloud.com/kont) e [iox](https://code.hybscloud.com/iox).

## Modelo de ejecución

Cada operación de sesión es un efecto algebraico de `kont`. El rol solicita una acción y el ejecutor le entrega la respuesta. **Cont** (`kont.Eff[A]`) describe lo que sigue mediante funciones de Go. **Expr** (`kont.Expr[A]`) guarda ese trabajo en marcos explícitos. Los dos receptores siguientes cierran su extremo local y devuelven el entero recibido.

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

Cuando ninguno de los dos roles puede avanzar, el ejecutor que los coordina espera antes de reintentar. Procura que los callbacks devuelvan el control pronto para que el otro rol pueda ejecutarse. Si ejecutas un solo extremo, este puede quedar a la espera del otro. Asegúrate de que su interlocutor pueda avanzar de forma independiente.

### Ejecución paso a paso

`sess.New` crea dos extremos conectados. Aquí `sess.Step` se detiene en una recepción. `Advance` intenta recibir una vez y devuelve el control de inmediato porque la cola está vacía. Cuando el otro extremo envía el dato, el controlador reintenta la operación con la misma suspensión.

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

**Usa el resultado cuando la suspensión devuelta sea nil.** Si `Advance` tiene éxito, consume la suspensión anterior y puede devolver una nueva. Si devuelve `iox.ErrWouldBlock`, conserva la original. El transporte de sesión nunca devuelve `iox.ErrMore`.

### Contrapresión

En cada sentido hay dos colas independientes de cuatro posiciones. Una lleva datos y la otra, elecciones de rama. Cada cola conserva su propio orden. La operación que libera espacio depende de qué cola se haya llenado.

| Operación pendiente | Motivo de la espera | Acción del otro extremo que permite reintentar |
|---|---|---|
| `Send[T]` | Cola de datos llena | `Recv` |
| `Recv[T]` | Cola de datos vacía | `Send` |
| `SelectL` o `SelectR` | Cola de elecciones llena | `Offer` |
| `Offer` | Cola de elecciones vacía | `SelectL` o `SelectR` |

En el [ejemplo de cinco elementos](example_test.go#L33), cada elemento comienza con la elección de la rama izquierda, seguida de un entero. Tras cuatro elementos, ambas colas están llenas. Cuando el receptor ejecuta `Offer`, ya cabe la quinta elección. El entero sigue esperando a que el receptor ejecute `Recv`.

Para recibir datos de un socket, haz que el adaptador envíe el valor decodificado por el otro extremo de la sesión antes de reintentar la recepción. Un controlador puede usar [takt](https://code.hybscloud.com/takt) para dirigir las notificaciones de finalización del backend, [tempo](https://code.hybscloud.com/tempo) para seguir el historial de eventos y [cove](https://code.hybscloud.com/cove) para [comprobar los permisos antes de cada intento](agents/advance.md).

## Operaciones de sesión

### Ramificación

Usa `RecvBind` para tomar una decisión local a partir del valor recibido. Para indicar al otro extremo qué rama seguir, selecciona una etiqueta. Aquí la rama izquierda transmite un entero y la derecha termina de inmediato.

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

`Loop` continúa con el estado de `kont.Left` y termina con el resultado de `kont.Right`. Estos roles acuerdan intercambiar tres enteros. Si la cantidad varía, [indica una rama antes de cada elemento y otra para terminar](rec_test.go#L15).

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

Para ceder un extremo de otra sesión, envía su `*sess.Endpoint`. Si el envío se bloquea, el emisor conserva la propiedad. Una vez encolado el puntero, el extremo queda en tránsito hasta que el receptor lo extrae de la cola. A partir de entonces, el nuevo propietario puede comunicarse con el interlocutor original.

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

### Gestión de errores

`RunError` y `RunErrorExpr` se detienen ante el primer `Throw` del tipo esperado que nadie haya capturado. **Comprueba primero `thrown`.** Si el puntero es distinto de nil, `*thrown` contiene la causa y el resultado del otro rol puede seguir pendiente. Si es nil, ambos resultados locales son definitivos.

El servidor responde a `42` y rechaza `-1` mientras el cliente espera la respuesta. Cada iteración construye un nuevo par de roles.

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

Si programas los pasos desde un controlador, pasa el rol Expr a `StepError[E]` o usa `sess.Reify(role)` para Cont. Ante un error del tipo esperado sin capturar, `AdvanceError[E]` devuelve un `Left` definitivo. Si la cola impide avanzar, devuelve la misma suspensión para reintentar.

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
cause, ok := result.GetLeft()
fmt.Println(cause, ok, next == nil, err) // boom true true <nil>
```

## Contrato de uso

Quien llama a la API coordina el acceso a los extremos. El transporte omite las comprobaciones de uso simultáneo y de uso después del cierre.

- **Orden del protocolo.** Go comprueba cada operación de forma local. Empareja las acciones en cada rama. Como los datos y las elecciones viajan por separado, los dos roles pueden terminar aunque discrepen en el orden de las acciones.
- **Datos.** Para `Recv[T]`, el valor `v` de la cola debe satisfacer la aserción de tipo `v.(T)`. Un `Send[any]` que envía un `[]byte` es compatible con `Recv[[]byte]`, incluso si el slice es nil y conserva su tipo. Una interfaz nil como `any(nil)` carece de tipo dinámico.
- **Propiedad.** Asigna a cada extremo y a cada suspensión activa un solo propietario a la vez. Para abandonar una operación pendiente, llama a `Discard` una sola vez cuando no haya ningún reintento en curso. Las transferencias ya realizadas se mantienen. [Almacenamiento compartido y delegación](agents/ownership.md)
- **Cierre.** Deja de usar el extremo después de `Close`. El cierre es local y una recepción pendiente en el otro extremo seguirá esperando. Envía una marca de fin explícita si el receptor la necesita.
- **Reutilización.** Si usas constructores fusionados de Expr como `ExprSendThen`, [vuelve a construir los roles](step_test.go#L18) en cada ejecución, incluidos los tramos finales compartidos. Las copias de un resultado pendiente de `Reify` comparten una sola invocación.

## API

| Operación | Cont | Expr |
|---|---|---|
| Intercambio y cierre | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| Elección | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| Repetición | `Loop` | `ExprLoop` |
| Errores tipados | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| Conversión | `Reify` → Expr | `Reflect` → Cont |

Consulta la [guía de medición](BENCHMARKS.md) para comparar intercambios completos con reintentos individuales en una cola llena.

## Referencias

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. https://doi.org/10.1007/3-540-57208-2_35
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. https://doi.org/10.1007/BFb0053567
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2-3 (2014), 384–418. https://doi.org/10.1017/S095679681400001X
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. https://doi.org/10.1145/2837614.2837634
- Sam Lindley and J. Garrett Morris. 2022. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. https://doi.org/10.1201/9781003337331-12
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), 1–29. https://doi.org/10.1145/3290341

## Dependencias

- [atomix](https://code.hybscloud.com/atomix) proporciona operaciones atómicas para los identificadores de sesión y los contadores de cierre.
- [kont](https://code.hybscloud.com/kont) representa las operaciones y sus continuaciones.
- [iox](https://code.hybscloud.com/iox) proporciona `ErrWouldBlock` y una estrategia de espera adaptativa.
- [lfq](https://code.hybscloud.com/lfq) proporciona colas sin bloqueos para un solo productor y un solo consumidor.

## Licencia

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
