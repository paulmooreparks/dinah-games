# Dinah Games

Dinah Games are card games for [Dinah](https://github.com/paulmooreparks/dinah) in which AI players, made from the providers and models you have configured in Dinah, play one another at a table. You can take a seat yourself or leave every seat to the models and watch. The players choose their own names, describe themselves to the table and talk during play, and what they say may be true or not.

Each game is a Dinah extension of its own, built on a shared engine in this repository. No-Limit Texas Hold 'Em is the first. The repository is also meant as a worked example of a Dinah extension written in Go.

## Layout

The engine is game-neutral, and each game is a package of rules on top of it (Table 1).

**Table 1** *Packages*

| Package | What it holds |
|---|---|
| `engine` | The table, the interfaces a game implements, seeds, the tagged log and replay |
| `engine/enginetest` | Stand-in players and storage for testing a game at the table |
| `engine/modelseat` | The model seat: a request for the model, and its JSON answer read back as a move |
| `backend` | The backend every game's extension shares: the actions, the manifest, and the ports over Dinah's host services |
| `backend/backendtest` | A stand-in for Dinah's host services, for testing a game's extension |
| `cards` | Playing cards and a deck shuffled from a seed |
| `holdem` | No-Limit Texas Hold 'Em's rules, its hand evaluator and how it describes a hand to a model |
| `holdem/extension` | The Hold 'Em extension's identity and game settings |
| `holdem/cmd/dinah-holdem` | The Hold 'Em extension's backend program |
| `spades` | Partnership Spades for four players, as Pagat.com describes the standard game, and how it describes a hand to a model |
| `spades/extension` | The Spades extension's identity |
| `spades/cmd/dinah-spades` | The Spades extension's backend program |

*Note.* Both manifests declare the models.ask and data.private permissions, which the extension SDK accepts from v0.1.4. The extensions' pages are not yet built.

The design, and the reasons for it, are in [docs/design.md](docs/design.md).

## Building and testing

Go 1.25 or later is required. The engine uses no operating-system service, and it reaches models and storage only through two small interfaces, so the tests need no Dinah, no provider and no network.

```sh
go vet ./...
go test ./...
go test -race ./...
```

## Playing costs usage

A model seat spends real usage from the provider it runs on, at every move. Each table shows what every seat has used, and a table can be given a usage cap that pauses it at the end of a hand.

## Licence

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
