# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | [简体中文](README.zh-CN.md) | [Español](README.es.md) | [日本語](README.ja.md) | **Français**

Protocoles typés entre deux participants en Go.

## Présentation

Le paquet Go `sess` permet de définir et d’exécuter les deux rôles d’un dialogue à travers des files en mémoire de capacité limitée. Chaque participant joue un *rôle*, un programme qui indique ce qu’il envoie, ce qu’il reçoit ou quelle branche il choisit à chaque étape.

Prenons un client qui envoie un entier et un serveur qui le reçoit. `SendThen` décrit le traitement qui suit l’envoi. `RecvBind` transmet la valeur reçue à une fonction qui construit la suite du rôle du serveur. `Run` relie les deux rôles et renvoie leurs résultats respectifs.

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

La valeur `"ok"` est le résultat local du client. La réussite de l’envoi signifie que `42` est entré dans la file. Pour confirmer la fin du traitement, [le serveur peut répondre](example_test.go#L16) dès qu’il a fini d’utiliser les données.

La boucle d’événements de l’application peut aussi exécuter ce même rôle. Quand une file vide ou pleine empêche une opération de progresser, une *suspension* conserve l’opération en attente et la suite du rôle. Le pilote peut donner la main à l’autre participant, puis réessayer l’opération sans répéter les envois précédents.

## Installation

```sh
go get code.hybscloud.com/sess
```

Go 1.27 ou une version ultérieure est nécessaire. Utilisez [Atomix Go](https://github.com/hayabusa-cloud/go/releases) pour les compilations de production et les mesures de performance.

Les exemples utilisent `fmt`, `code.hybscloud.com/sess`, [kont](https://code.hybscloud.com/kont) et [iox](https://code.hybscloud.com/iox).

## Modèle d’exécution

Chaque opération de session est un effet algébrique de `kont`. Le rôle demande une action et le moteur d’exécution lui fournit la réponse. **Cont** (`kont.Eff[A]`) décrit la suite du calcul à l’aide de fonctions Go. **Expr** (`kont.Expr[A]`) la conserve dans des cadres de continuation explicites. Les deux récepteurs ci-dessous ferment leur extrémité de la session et renvoient l’entier reçu.

```go
contReceiver := sess.RecvBind(sess.CloseDone[int])
exprReceiver := sess.ExprRecvBind(sess.ExprCloseDone[int])

_, a := sess.Run(sess.SendThen(42, sess.CloseDone("ok")), contReceiver)
_, b := sess.RunExpr(sess.ExprSendThen(42, sess.ExprCloseDone("ok")), exprReceiver)
fmt.Println(a, b) // 42 42
```

| Ordonnancement | Cont | Expr |
|---|---|---|
| Créer une paire d’extrémités et exécuter les deux rôles dans la goroutine appelante | `sess.Run` | `sess.RunExpr` |
| Exécuter un rôle sur une extrémité existante | `sess.Exec` | `sess.ExecExpr` |
| Laisser le pilote planifier chaque opération | `kont.Step` → `sess.Advance` | `sess.Step` → `sess.Advance` |

Quand aucun des deux rôles ne peut avancer, le moteur qui les exécute ensemble attend avant de réessayer. Les fonctions de rappel doivent rendre la main pour que l’autre rôle puisse s’exécuter. Un rôle exécuté seul peut devoir attendre son pair. Veillez à ce que ce dernier puisse progresser indépendamment.

### Exécution pas à pas

`sess.New` crée deux extrémités reliées entre elles. Ici, `sess.Step` s’arrête sur une réception. `Advance` tente une seule réception et rend immédiatement la main puisque la file est vide. Après l’envoi par le pair, le pilote réessaie avec la même suspension.

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

**Utilisez le résultat lorsque la suspension renvoyée vaut nil.** En cas de succès, `Advance` consomme la suspension précédente et peut en renvoyer une nouvelle. Si l’appel renvoie `iox.ErrWouldBlock`, conservez la suspension initiale. Le transport de session ne renvoie jamais `iox.ErrMore`.

### Contre-pression

Dans chaque sens, deux files indépendantes disposent chacune de quatre places. L’une transporte les données, l’autre les choix de branche. Chacune préserve son propre ordre. L’opération qui libère une place dépend de la file qui s’est remplie.

| Opération en attente | Motif de l’attente | Action du pair qui permet de réessayer |
|---|---|---|
| `Send[T]` | File de données pleine | `Recv` |
| `Recv[T]` | File de données vide | `Send` |
| `SelectL` ou `SelectR` | File de choix pleine | `Offer` |
| `Offer` | File de choix vide | `SelectL` ou `SelectR` |

Dans l’[exemple à cinq éléments](example_test.go#L33), l’émetteur choisit la branche de gauche avant d’envoyer chaque entier. Après quatre éléments, les deux files sont pleines. Quand le pair exécute `Offer`, le cinquième choix peut entrer dans la file. L’entier doit encore attendre un `Recv`.

Pour les données lues sur une socket, laissez l’adaptateur envoyer la valeur décodée depuis l’autre extrémité de la session avant de retenter la réception. Le pilote peut utiliser [takt](https://code.hybscloud.com/takt) pour acheminer les notifications de fin des opérations du backend, [tempo](https://code.hybscloud.com/tempo) pour suivre l’historique des événements et [cove](https://code.hybscloud.com/cove) pour [vérifier les autorisations avant chaque tentative](agents/advance.md).

## Opérations de session

### Branchements

Utilisez `RecvBind` pour prendre une décision locale à partir d’une valeur reçue. Pour indiquer au pair quelle branche suivre, sélectionnez une étiquette. Ici, la branche de gauche transmet un entier et celle de droite se termine immédiatement.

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

### Protocoles récursifs

`Loop` poursuit la boucle avec l’état contenu dans `kont.Left` et la termine avec le résultat contenu dans `kont.Right`. Les deux rôles conviennent ici d’échanger trois entiers. Si le nombre d’éléments varie, [choisissez une branche avant chaque élément et l’autre pour terminer](rec_test.go#L15).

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

### Délégation

Pour céder une extrémité d’une autre session, envoyez son `*sess.Endpoint`. Si l’envoi est bloqué, l’émetteur en reste propriétaire. Une fois le pointeur dans la file, l’extrémité est en transit jusqu’à ce que le destinataire retire le pointeur de la file. Le nouveau propriétaire peut alors communiquer avec le pair d’origine.

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

### Gestion des erreurs

`RunError` et `RunErrorExpr` s’arrêtent au premier `Throw` non intercepté du type attendu. **Vérifiez d’abord `thrown`.** Si le pointeur est différent de nil, `*thrown` contient la cause de l’arrêt et le résultat de l’autre rôle peut encore être en attente. Si le pointeur vaut nil, les deux résultats locaux sont définitifs.

Le serveur répond à `42` et rejette `-1` alors que le client attend une réponse. Chaque itération construit une nouvelle paire de rôles.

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

Dans un pilote, passez le rôle Expr à `StepError[E]` ou utilisez `sess.Reify(role)` pour Cont. En cas d’erreur non interceptée du type attendu, `AdvanceError[E]` renvoie un résultat définitif `Left`. Si la file empêche l’opération d’avancer, l’appel renvoie la même suspension pour la prochaine tentative.

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
cause, ok := result.GetLeft()
fmt.Println(cause, ok, next == nil, err) // boom true true <nil>
```

## Contrat d’utilisation

Le code appelant coordonne l’accès aux extrémités. Le transport ne vérifie ni l’accès simultané à une extrémité ni son utilisation après fermeture.

- **Ordre des opérations.** Go vérifie chaque opération localement. Faites correspondre les actions des deux rôles dans chaque branche. Les données et les choix circulent séparément, si bien que les deux rôles peuvent se terminer même si l’ordre de leurs actions diverge.
- **Données.** Pour `Recv[T]`, l’assertion de type `v.(T)` doit réussir sur la valeur `v` de la file. Un `Send[any]` qui transporte un `[]byte` est compatible avec `Recv[[]byte]`, même si cette tranche typée vaut nil. Une interface nil telle que `any(nil)` n’a pas de type dynamique.
- **Propriété.** N’attribuez qu’un propriétaire à la fois à chaque extrémité et à chaque suspension active. Pour abandonner une opération en attente, appelez `Discard` une seule fois, sans autre tentative en cours. Les transferts déjà réalisés restent acquis. [Mémoire partagée et délégation](agents/ownership.md)
- **Fermeture.** Cessez d’utiliser une extrémité après `Close`. La fermeture est locale et le pair qui attend un message continue d’attendre. Si le pair doit connaître la fin des données, envoyez un marqueur explicite.
- **Réutilisation.** Avec les constructeurs fusionnés d’Expr tels que `ExprSendThen`, [reconstruisez les rôles](step_test.go#L18) pour chaque exécution, y compris les parties finales communes. Les copies d’un résultat en attente de `Reify` partagent une seule invocation.

## API

| Opération | Cont | Expr |
|---|---|---|
| Échange et fermeture | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| Choix | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| Répétition | `Loop` | `ExprLoop` |
| Erreurs typées | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| Conversion | `Reify` → Expr | `Reflect` → Cont |

Consultez le [guide des mesures de performance](BENCHMARKS.md) pour comparer un échange complet avec une seule tentative sur une file pleine.

## Références

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. https://doi.org/10.1007/3-540-57208-2_35
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. https://doi.org/10.1007/BFb0053567
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2-3 (2014), 384–418. https://doi.org/10.1017/S095679681400001X
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. https://doi.org/10.1145/2837614.2837634
- Sam Lindley and J. Garrett Morris. 2022. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. https://doi.org/10.1201/9781003337331-12
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), 1–29. https://doi.org/10.1145/3290341

## Dépendances

- [atomix](https://code.hybscloud.com/atomix) fournit les opérations atomiques sur les identifiants de session et les compteurs de fermeture.
- [kont](https://code.hybscloud.com/kont) représente les opérations et leurs continuations.
- [iox](https://code.hybscloud.com/iox) fournit `ErrWouldBlock` et un mécanisme d’attente adaptative.
- [lfq](https://code.hybscloud.com/lfq) fournit des files sans verrou à un seul producteur et un seul consommateur.

## Licence

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
