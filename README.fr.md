# sess

[![Go Reference](https://pkg.go.dev/badge/code.hybscloud.com/sess.svg)](https://pkg.go.dev/code.hybscloud.com/sess)
[![Benchmarks](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml/badge.svg)](https://github.com/hayabusa-cloud/sess/actions/workflows/benchmarks.yml)
[![Coverage Status](https://codecov.io/gh/hayabusa-cloud/sess/graph/badge.svg)](https://codecov.io/gh/hayabusa-cloud/sess)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | [简体中文](README.zh-CN.md) | [Español](README.es.md) | [日本語](README.ja.md) | **Français**

Protocoles typés entre deux participants en Go.

## Présentation

Le paquet Go `sess` permet de définir et d’exécuter des protocoles entre deux participants. Ceux-ci communiquent en mémoire par des files de capacité limitée. Chaque participant a un *rôle* qui indique ce qu’il doit envoyer, recevoir ou choisir à l’étape suivante. Vous pouvez exécuter les deux rôles ensemble ou laisser une boucle d’événements les faire avancer une opération à la fois.

Dans cet exemple, le client utilise `SendThen` pour envoyer `42` puis fermer son extrémité de la session. Côté serveur, `RecvBind` transmet l’entier reçu à une fonction qui construit la suite du rôle. `Run` relie les deux rôles et renvoie le résultat de chacun.

```go
client := sess.SendThen(42, sess.CloseDone("ok"))
server := sess.RecvBind(func(n int) kont.Eff[string] {
	return sess.CloseDone(fmt.Sprintf("got %d", n))
})
a, b := sess.Run(client, server)
fmt.Println(a, b) // ok got 42
```

L’envoi réussit dès que `42` entre dans la file. Une fois les deux rôles terminés, `Run` renvoie les deux résultats locaux, `"ok"` et `"got 42"`. Si le client a besoin d’une confirmation, [prévoyez une réponse du serveur dès qu’il a fini d’utiliser les données](example_test.go#L16).

Lors de l’[exécution pas à pas](#exécution-pas-à-pas), la file peut être vide au moment de recevoir ou pleine au moment d’envoyer. Une *suspension* conserve l’opération en attente et la suite du rôle. Donnez la main à l’autre participant, puis réessayez l’opération sans répéter les envois précédents.

## Installation

```sh
go get code.hybscloud.com/sess
```

Go 1.27 ou une version ultérieure est nécessaire. Utilisez [Atomix Go](https://github.com/hayabusa-cloud/go/releases) pour les compilations de production et les mesures de performance.

Les exemples utilisent `fmt`, `code.hybscloud.com/sess`, [kont](https://code.hybscloud.com/kont) et [iox](https://code.hybscloud.com/iox).

## Modèle d’exécution

Le rôle demande une opération, puis le moteur d’exécution l’effectue et lui en fournit le résultat. Dans `kont`, chaque demande est un *effet algébrique*. **Cont** (`kont.Eff[A]`) décrit la suite du calcul à l’aide de fonctions Go. **Expr** (`kont.Expr[A]`) la représente par des cadres de continuation explicites. Les deux récepteurs ci-dessous ferment leur extrémité de la session et renvoient l’entier reçu.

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

Le moteur fait alterner les deux rôles. Un rôle peut encore lire les messages en file d’attente après la fin de son pair. Si tous les rôles encore actifs restent bloqués sur une file pendant un tour complet sans progresser, le moteur déclenche un `panic`. Par exemple, si les deux rôles commencent par attendre un message, aucun ne peut avancer.

Les fonctions de rappel doivent rendre la main rapidement pour que l’autre rôle puisse s’exécuter. Si vous exécutez un seul rôle, veillez à ce que son pair puisse progresser indépendamment.

### Exécution pas à pas

`sess.New` crée deux extrémités reliées entre elles. Ici, `sess.Step` s’arrête juste avant une réception. Au premier appel, `Advance` trouve la file vide et rend aussitôt la main. Une fois que l’émetteur a placé `42` dans la file, le récepteur réessaie avec la même suspension.

```go
sender, receiver := sess.New()
_, h := sess.Step(kont.ExprPerform(sess.Recv[int]{}))
_, pending, err := sess.Advance(receiver, h)
fmt.Println(iox.IsWouldBlock(err), pending == h) // true true

sess.ExecExpr(sender, kont.ExprPerform(sess.Send[int]{Value: 42}))
value, next, err := sess.Advance(receiver, pending)
fmt.Println(value, next == nil, err) // 42 true <nil>
```

Le premier appel renvoie `iox.ErrWouldBlock`, donc `pending` désigne toujours `h`. En cas de succès, `Advance` consomme la suspension initiale. Si l’appel en renvoie une nouvelle, utilisez-la à l’étape suivante. **Si la suspension renvoyée vaut nil, le résultat est définitif.** Le transport de session ne renvoie jamais `iox.ErrMore`.

### Contre-pression

Chaque sens de communication dispose de deux files indépendantes de quatre places chacune. L’une contient les données, l’autre les choix de branche. Chaque file préserve son propre ordre. Retirer un élément ne libère une place que dans la file concernée.

| Opération en attente | Motif de l’attente | Action du pair qui permet de réessayer |
|---|---|---|
| `Send[T]` | File de données pleine | `Recv` |
| `Recv[T]` | File de données vide | `Send` |
| `SelectL` ou `SelectR` | File de choix pleine | `Offer` |
| `Offer` | File de choix vide | `SelectL` ou `SelectR` |

Dans l’[exemple à cinq éléments](example_test.go#L33), l’émetteur choisit la branche de gauche avant d’envoyer chaque entier. Les quatre premiers éléments remplissent les deux files. Le récepteur libère une place pour le cinquième choix en exécutant `Offer`. Pour envoyer le cinquième entier, il faut encore attendre que le récepteur exécute `Recv`.

Pour les données lues sur une socket, laissez l’adaptateur envoyer la valeur décodée depuis l’autre extrémité de la session avant de retenter la réception. Le pilote peut utiliser [takt](https://code.hybscloud.com/takt) pour acheminer les notifications de fin des opérations du backend, [tempo](https://code.hybscloud.com/tempo) pour suivre l’historique des événements et [cove](https://code.hybscloud.com/cove) pour [vérifier les autorisations avant chaque tentative](agents/advance.md).

## Opérations de session

### Branchements

Un rôle peut utiliser `RecvBind` pour prendre une décision locale à partir d’une valeur reçue. Lorsque les deux rôles doivent suivre la même branche, l’un choisit une étiquette et l’autre la reçoit avec `OfferBranch`. Ici, la branche de gauche transmet un entier et celle de droite se termine immédiatement.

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

`Loop` commence l’itération suivante avec l’état contenu dans `kont.Left` ou termine la boucle avec le résultat contenu dans `kont.Right`. Ici, les deux rôles prévoient d’échanger exactement trois entiers. Si le nombre d’éléments varie, [choisissez une branche avant chaque élément et l’autre pour terminer](rec_test.go#L15).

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

Pour céder une extrémité de session, envoyez son `*sess.Endpoint` par une autre session. Si l’envoi ne peut pas aboutir immédiatement, l’émetteur reste propriétaire de l’extrémité. Celle-ci est en transit dès que le pointeur entre dans la file. Le destinataire en devient propriétaire en retirant le pointeur de la file et peut alors communiquer avec le pair d’origine.

```go
endpoint, peer := sess.New()
delegator := sess.SendThen(endpoint, sess.CloseDone(struct{}{}))
acceptor := sess.RecvBind(sess.CloseDone[*sess.Endpoint])
_, received := sess.Run(delegator, acceptor)

sess.Exec(received, sess.SendThen("hello", sess.CloseDone(struct{}{})))
message := sess.Exec(peer, sess.RecvBind(sess.CloseDone[string]))
fmt.Println(message) // hello
```

Dans l’[exemple de validation avant impression](approval_example_test.go), chaque version du document a sa propre session. L’éditeur envoie une extrémité à l’imprimante avec le texte et conserve l’autre pour communiquer sa décision et recevoir la confirmation.

Une nouvelle version ne remplace la précédente qu’à son entrée dans la file de l’imprimante. L’éditeur peut changer de relecteur entre deux tours. Dès que l’éditeur met en file sa décision d’imprimer ou de retirer le document, celle-ci est définitive. Dans les deux cas, il récupère la confirmation de cette version, même si [une version plus récente est traitée en premier](approval_test.go#L101).

### Gestion des erreurs

Utilisez [`sess.Local[E, A]`](local_test.go#L16) pour une opération susceptible d’échouer au sein d’un rôle. Sa fonction `Eval` renvoie `Right` pour reprendre le rôle avec une valeur de type `A` ou `Left` pour lever une erreur de type `E`.

`RunError` et `RunErrorExpr` renvoient un seul [`sess.Result`](result.go) pour la paire. `Values()` renvoie les deux valeurs si les deux rôles réussissent. Dès qu’un rôle se termine avec `Left`, l’exécution de la paire s’arrête. `Cause()` renvoie alors l’erreur et `true`, même si l’erreur vaut nil.

Chaque itération crée une nouvelle paire de rôles. Le serveur répond à `42`. S’il reçoit `-1`, il lève une erreur pendant que le client attend la réponse.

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

[`First()` et `Second()`](result_test.go#L15) suivent l’ordre des arguments. Pour `-1`, le serveur a l’état `sess.Failed` et le client en attente a l’état `sess.Discarded`. Un rôle qui avait déjà réussi conserve sa valeur et son état `sess.Succeeded`.

Pour gérer les erreurs typées pas à pas, passez un rôle Expr à `StepError[E]`. Pour un rôle Cont, utilisez d’abord `sess.Reify(role)`. Chaque appel à `AdvanceError[E]` tente une seule opération. **Ne lisez le résultat que si `next` vaut nil.** Si [la réception bloque](example_test.go#L98), l’appel renvoie la même suspension pour la prochaine tentative. Celle-ci peut réussir et laisser un `Throw` à traiter à l’étape suivante.

```go
ep, _ := sess.New()
_, pending := sess.StepError[string](kont.ExprThrowError[string, int]("boom"))
result, next, err := sess.AdvanceError[string](ep, pending)
if err == nil && next == nil {
	cause, ok := result.GetLeft()
	fmt.Println(cause, ok) // boom true
}
```

## Contrat d’utilisation

Le code appelant coordonne l’accès aux extrémités. Le transport ne vérifie ni l’accès simultané à une extrémité ni son utilisation après fermeture.

- **Ordre des opérations.** Go vérifie les types de chaque opération séparément. Dans chaque branche, faites correspondre à chaque envoi une réception et à chaque choix l’opération qui le reçoit. Les données et les choix circulent dans des files distinctes, si bien que les deux rôles peuvent se terminer même si l’ordre de leurs actions diverge.
- **Données.** Pour `Recv[T]`, l’assertion de type `v.(T)` doit réussir sur la valeur `v` de la file. Un `Send[any]` qui transporte un `[]byte` est compatible avec `Recv[[]byte]`, même si cette tranche typée vaut nil. Une interface nil telle que `any(nil)` n’a pas de type dynamique.
- **Propriété.** N’attribuez qu’un propriétaire à la fois à chaque extrémité et à chaque suspension active. Pour abandonner une opération en attente, appelez `Discard` une seule fois, sans autre tentative en cours. Les transferts déjà réalisés restent acquis. [Mémoire partagée et délégation](agents/ownership.md)
- **Fermeture.** Cessez d’utiliser une extrémité après `Close`. La fermeture est locale. Une réception en attente nécessite toujours un message. Si le pair doit connaître la fin des données, envoyez un marqueur explicite.
- **Réutilisation.** Avec les constructeurs fusionnés d’Expr tels que `ExprSendThen`, [reconstruisez les rôles](step_test.go#L18) pour chaque exécution, y compris les parties finales communes. Les copies d’un résultat en attente de `Reify` partagent une seule invocation.

## API

| Opération | Cont | Expr |
|---|---|---|
| Échange et fermeture | `SendThen`, `RecvBind`, `CloseDone` | `ExprSendThen`, `ExprRecvBind`, `ExprCloseDone` |
| Choix | `SelectLThen`, `SelectRThen`, `OfferBranch` | `ExprSelectLThen`, `ExprSelectRThen`, `ExprOfferBranch` |
| Répétition | `Loop` | `ExprLoop` |
| [Erreurs typées](agents/roles.md#handle-typed-errors) | `ExecError`, `RunError` | `ExecErrorExpr`, `RunErrorExpr` |
| Conversion | `Reify` → Expr | `Reflect` → Cont |

Consultez le [guide des mesures de performance](BENCHMARKS.md) pour comparer un échange complet avec une seule tentative sur une file pleine.

## Références

- Kohei Honda. 1993. Types for Dyadic Interaction. In *Proc. 4th International Conference on Concurrency Theory (CONCUR '93)*. LNCS 715, 509–523. DOI `10.1007/3-540-57208-2_35`. [Extended version (PDF)](https://www.kurims.kyoto-u.ac.jp/~kyodo/kokyuroku/contents/pdf/0851-05.pdf)
- Kohei Honda, Vasco T. Vasconcelos, and Makoto Kubo. 1998. Language Primitives and Type Discipline for Structured Communication-Based Programming. In *Proc. 7th European Symposium on Programming (ESOP '98)*. LNCS 1381, 122–138. DOI `10.1007/BFb0053567`. [Archived manuscript (PDF)](https://web.archive.org/web/20250708055258/https://www.di.fc.ul.pt/~vv/papers/honda.vasconcelos.kubo_language-primitives.pdf)
- Philip Wadler. 2014. Propositions as Sessions. *Journal of Functional Programming* 24, 2–3 (May 2014), 384–418. DOI `10.1017/S095679681400001X`. [PDF](https://homepages.inf.ed.ac.uk/wadler/papers/propositions-as-sessions/propositions-as-sessions-jfp.pdf)
- Dominic A. Orchard and Nobuko Yoshida. 2016. Effects as Sessions, Sessions as Effects. In *Proc. 43rd Annual ACM SIGPLAN-SIGACT Symposium on Principles of Programming Languages (POPL '16)*. 568–581. DOI `10.1145/2837614.2837634`. [PDF](https://kar.kent.ac.uk/57481/1/popl16-orchard-yoshida.pdf)
- Sam Lindley and J. Garrett Morris. 2017. Lightweight Functional Session Types. In *Behavioural Types: From Theory to Tools*. 265–286. DOI `10.1201/9781003337331-12`. [Author manuscript (PDF)](https://homepages.inf.ed.ac.uk/slindley/papers/fst.pdf)
- Simon Fowler, Sam Lindley, J. Garrett Morris, and Sára Decova. 2019. Exceptional Asynchronous Session Types: Session Types without Tiers. *Proc. ACM Program. Lang.* 3, POPL (Jan. 2019), Article 28, 1–29. DOI `10.1145/3290341`. [Corrected version (PDF)](https://simonjf.com/writing/zap.pdf)

## Dépendances

- [atomix](https://code.hybscloud.com/atomix) fournit les compteurs atomiques qui servent à numéroter les sessions et à compter les fermetures.
- [kont](https://code.hybscloud.com/kont) représente les opérations et leurs continuations.
- [iox](https://code.hybscloud.com/iox) fournit `ErrWouldBlock` et un mécanisme d’attente adaptative.
- [lfq](https://code.hybscloud.com/lfq) fournit des files sans verrou à un seul producteur et un seul consommateur.

## Licence

[MIT](LICENSE)

©2026 [Hayabusa Cloud Co., Ltd.](https://code.hybscloud.com)
