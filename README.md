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
| `bridge` | Chicago bridge for four players, as Pagat.com describes it, and how it describes a deal to a model |
| `bridge/extension` | The Bridge extension's identity |
| `bridge/cmd/dinah-bridge` | The Bridge extension's backend program |
| `holdem/web`, `spades/web`, `bridge/web` | Each extension's pages, placeholders for now |
| `tools` | The packaging script, and the program that writes and checks a package's inventory |

*Note.* All three manifests declare the models.ask and data.private permissions, which the extension SDK accepts from v0.1.4. The extensions' pages are not yet built.

The design, and the reasons for it, are in [docs/design.md](docs/design.md).

## Building and testing

Go 1.25 or later is required. The engine uses no operating-system service, and it reaches models and storage only through two small interfaces, so the tests need no Dinah, no provider and no network.

```sh
go vet ./...
go test ./...
go test -race ./...
```

## Packaging

The build script makes an unsigned package directory for each game, under `dist/dinah-holdem`, `dist/dinah-spades` and `dist/dinah-bridge`. It needs PowerShell 7.

```powershell
pwsh tools/build.ps1
```

Each package holds amd64 backends for Windows, Linux and macOS, the game's pages, the licence files, and a manifest that lists every file with its SHA-256 hash. The script then checks the package as the extension SDK will. The manifest must pass the SDK's validation, its inventory must match the files exactly, every backend must be an amd64 program for its system, and a copy signed with a key made for the check alone, and thrown away after it, must pass the SDK's verification. Any fault stops the build. `-Game holdem`, `-Game spades` or `-Game bridge` builds one game.

The script stops before signing.

## Signing a package

Only the publisher signs a package, with a private key kept outside this repository. No signing key belongs in this repository, and no build or agent ever reads one. From the repository's root, after the build, run the following for each game, giving the path to your own key:

```powershell
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension sign ./dist/dinah-holdem C:/private/publisher.private-key
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension verify ./dist/dinah-holdem
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension zip ./dist/dinah-holdem ./dist/dinah-holdem.zip

go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension sign ./dist/dinah-spades C:/private/publisher.private-key
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension verify ./dist/dinah-spades
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension zip ./dist/dinah-spades ./dist/dinah-spades.zip

go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension sign ./dist/dinah-bridge C:/private/publisher.private-key
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension verify ./dist/dinah-bridge
go run github.com/paulmooreparks/dinah-extension-go/cmd/dinah-extension zip ./dist/dinah-bridge ./dist/dinah-bridge.zip
```

Signing adds the publisher's public key and the signature to the manifest and changes nothing else. Verify prints the extension's ID, version and publisher key fingerprint, and notes that the package installs only in a Dinah built with extension SDK 0.2.0 or later, because of the two permissions above. A zip is installed with `dinah ext install ./dist/dinah-holdem.zip`. Native extensions run under your account, so inspect the publisher key and the requested permissions before installing.

## Playing costs usage

A model seat spends real usage from the provider it runs on, at every move. Each table shows what every seat has used, and a table can be given a usage cap that pauses it at the end of a hand.

## Licence

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
