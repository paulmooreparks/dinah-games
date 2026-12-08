# Dinah Games design

Dinah Games are card games played at a table by AI players, each made from a provider and model configured in Dinah, with room for one person to take a seat. Each AI player chooses its own name and describes itself to the table, and the players talk to one another during play. No-Limit Texas Hold 'Em comes first, Spades and Bridge follow, and the engine does not assume that every later game is a card game.

Each game is a Dinah extension of its own, and a publisher may bundle several into a pack. The games appear in Dinah's launcher under a Games category. A table opens in a window of its own, which adds a Table menu with Pause, End Game and Add a Player.

## Decisions

### G1. The table is game-neutral

The table owns the seats, joining and leaving between hands, the turn loop, each model seat's clock, pausing and ending, the talk channel, the log, saving, replay and the usage of each seat. A rules module owns everything about one game. The table never reads a card, a bid or a chip count. It asks the rules whom to wait for, what each of them may do and what each viewer may see.

### G2. Legal moves are a set of options, and an option may have a range

An illegal move is absent from the options, not refused after the fact. A list of fixed moves cannot express a no-limit raise, whose amount is any whole number from the minimum raise to the player's whole stack, so an option may carry a range. In Hold 'Em a turn might offer `fold`, `call 40` and `raise 80..1500`. In Spades a bid is a number from 0 to 13 or nil, and in trick play the options are the cards that follow suit. Every answer is checked against the options, and a person's buttons are drawn from them, so a person cannot make an illegal move either.

An option's value, such as a card or a bid, is what tells it apart from other options of its kind, and a move must name it. A move that names no value matches no option that has one, even when only one card or one bid is allowed; it is refused, the seat is asked again with the reason, and the table moves for it if the second answer fails too. Nothing is inferred from there being one option left. A fixed amount, such as the 40 of a call, is the option's amount instead, which a move need not repeat.

### G3. The seat that decides and the hand it plays from are separate

Bridge needs this, because the declarer plays the dummy's cards and the dummy's hand is shown to everyone after the opening lead. A turn says which seat decides and which hand it plays from. The rules declare partnerships as fixed groups of seats, and they own scoring and the end of the game. The tests include a small trick-taking game with bidding, partnerships and a dummy, which runs at the table without any change to it.

### G4. The deal is seeded, and the seed stays secret until the hand ends

Each hand is shuffled from a 32-byte seed drawn from a cryptographic source. The shuffle is a Fisher-Yates shuffle whose numbers come from SHA-256 of the seed and a counter, so a seed deals the same cards on every Go release, and a test pins the order one seed gives. The record of a hand keeps the seed and every move, so the hand replays exactly. Because the seed reveals the whole deck, no viewer sees it until the hand is over. Every line of the log says who may see it: everyone, one seat, or a partnership. Replay filters the log by viewer, so a replay never shows a seat what it could not see at the time.

### G5. A model's move is a checked JSON answer

A model seat answers with one JSON object holding its move and, if it likes, a line of talk. No tool is exposed to the model. An answer that cannot be played is sent back once with the reason. After a second failure, or no answer within the seat's time limit, the table makes the rules' fallback move for the seat (in Hold 'Em, a check if it can and a fold if it cannot).

When the table moves for a seat, everyone is told so in the engine's own words, such as "did not answer in time". The provider's error and the model's own text go only to that seat's private log. A model's talk is the only channel through which its words reach the other seats.

### G6. Talk is a channel of its own

A line of talk travels beside a move and never changes it. The table shows it at the seat, gives it to the other model seats in their next requests, and keeps it in the log. Talk may be false, and the rules prompt says so.

### G7. Every model seat shows what it has used

Each model call reports the provider's own cost figure. The table shows it per seat, per hand and for the whole game, because play spends the person's real provider usage. Usage is counted when a provider reports it, even when the move it came with is never played. An optional usage cap, off by default, pauses the table at the end of the hand in which the cap is reached.

## The engine's interface

A game implements `Rules` and `Hand` in package `engine`. The table calls them and nothing else about the game.

```go
type Rules interface {
    Name() string
    SeatRange() (min, max int)
    Partnerships(seats []SeatID) [][]SeatID // nil when every seat plays alone
    // Deal starts a hand. game is the state the rules carried from the last
    // hand, or nil for the first. It returns ErrGameOver or ErrNeedPlayers
    // when the seats given cannot play a hand.
    Deal(game json.RawMessage, seats []SeatID, seed Seed) (Hand, []Event, error)
    Prompt() string // the game's rules in words, for a model seat
}

type Hand interface {
    Turns() []Turn                 // whom the table waits for; empty when the hand is over
    Apply(t Turn, m Move) ([]Event, error)
    View(v Viewer) json.RawMessage // what that viewer may see, and nothing more
    Fallback(t Turn) Move          // the move made for a seat out of time or answers
    Result() (Result, bool)
}
```

The rules carry their own state from one hand to the next, such as the chips and the button in Hold 'Em, as an opaque JSON value. The table saves that value with the table and passes it back without reading it. A seat that leaves between hands is missing from the next deal, and the rules decide what becomes of its chips or score. The standings in each result still list every seat the game has had. When too few players remain, the rules decide what follows. Hold 'Em reports that the game is over, and a four-seat game such as Bridge reports that it needs a player, so the table pauses until someone sits down.

## The table

A Dinah extension's backend runs only while one of its actions runs, and a callback to Dinah is valid only during that action. So the table never plays on its own, and the table's window drives it.

- **Advance** makes one step of play. It deals a hand, makes one model seat's move, or ends a hand. It reports that the table is waiting when the next move is the person's.
- **Move** makes the person's move.
- **Pause**, **End**, **Leave** and **Add a Player** take effect when the hand in progress ends, or at once between hands.

A table may have a hand limit, which ends the game at the end of the hand that reaches it, so that a game whose rules do not force an end still ends at a table that plays unattended. Each game gives its own default: Spades 100 hands, well past any ordinary game, Bridge 20 deals, which a game of four scored deals never reaches, and Hold 'Em none, since its chips only move and a player who busts leaves. The person may set it when opening a table, from none to 1,000 hands. However a game ends, the standings go highest score first. A game that ends under its own rules names its own winners. When the table ends it, at the hand limit or with End Game, the winners are the seats still in play with the highest score, level scores sharing the win; a seat that left stays in the standings but never wins.

Every change is made on a staged copy of the table and saved through the data port, and only then does it take effect. Closing the window cancels the action in progress, and the table stays where the last completed action left it. When the window opens again, the table resumes mid-hand by dealing the saved seed again and replaying the saved moves.

The table reaches the outside world through two small interfaces, which a game's backend implements over Dinah's host services (Table 1). The tests use stand-ins for both, in package `enginetest`, and no test starts a provider.

**Table 1** *The Table's Ports*

| Port | Method | What the backend calls |
|---|---|---|
| Players | `Decide(ctx, seat, decision)` returns a move, a line of talk and the usage | Dinah's model services |
| Data | `Load(ctx, key)` and `Save(ctx, key, data)` | Dinah's data service |

*Note.* A backend keeps each open table in memory, so that usage reported during a cancelled action is saved by the next one. Usage reported after the backend has stopped is lost from the table's record, though Dinah's own usage readout still counts the call.

## Model seats

Before a model seat's first hand, the table asks the model for a name to play under and a bio of at most three sentences, which every other player reads. A model that declines plays under its model's name and is not asked again. On its turn a model seat is sent the game's rules, its own situation, every seat's name and bio, the log lines it may see (talk included), the last three hands, and its legal moves. Hold 'Em describes the situation in words, built from the seat's own view; a game that does not describe it sends the seat's view as JSON. With the table setting for talk between hands turned on (it is off by default, since it costs a model call per seat per hand), each model seat may also say one line after every hand.

A model answers with one JSON object, fenced or not. An answer with no readable move counts like an illegal move, so the seat is told why and asked once more. Each call's cost goes into the table's usage, whether or not the call succeeded.

## The extension backend

Every game's extension shares one backend library. It holds the actions, their schemas and effect levels, the manifest, the data port over host.data with its lock, and the player port over host.ask; a game's extension adds only its rules, how its rules describe a hand to a model, its game settings and its manifest identity. The backend serves the actions models, tables, new-table, open, play, advance, move, pause, end, add-player and leave. A new table starts playing at once. Pause with "on" false takes back a pause not yet in effect, and a paused table resumes only through play, so reopening a window never resumes one by itself. The backend keeps each open table in memory and reaches models and storage only through the host services of the action it is serving: host.models and host.ask for the models, and host.data for the tables. Each manifest declares the permissions these need, models.ask and data.private, and each action asks only for those it uses; the extension SDK accepts them from v0.1.4. Listing the models needs models.ask, which the SDK counts as effectful because the same permission asks models, so that read-only action is never replayed.

The actions are offered to agents as well as to the window, so each declares an effect level. An action that can ask a model (new-table, play and advance) is network, because it spends the person's provider usage, and Dinah asks the person before an agent runs it. The read-only actions (models, tables and open) are read, and the rest are local.

The stored documents are the only record of what is stored. Dinah keeps at most 1,000 private documents of at most 1 MiB for an extension. The documents named `table-<id>` are the tables, and those named `hand-<id>-<n>` are their finished hands; there is no index, and a table keeps no list of its hands. A finished hand is kept for as long as its document exists, and a hand whose document is gone reads as pruned. A table's own document holds its owner's record (title, creation time and game settings), the game state and the hand in progress. A finished hand is written once, under its own name, before the table that records its end is saved, so a retry after a failed table save writes over the same document.

The backend guards the store where a document is created. Every save goes through its data port, and a save to a name that may not exist yet takes one write lock, checks for room, prunes if it must, writes and lets go; a save over an existing document needs no room. A model is never asked while the lock is held, since only a save takes it. A new table is checked whole, then written once, so a failure leaves a whole table or nothing.

When the store is full, the backend starts from the host's list of documents. It deletes every hand document no table refers to: one whose table does not exist, or one numbered past a table's last finished hand, apart from the hand in progress while it is in progress. It then deletes the oldest finished hands of the least recently played table, then of the next. It never deletes a table's own document or a hand in progress. A deletion that fails leaves a hand that is still kept, and the next pruning deletes it.

A hand is stored compactly, as its seed, its moves and the table's own notes (talk, moves the table made for a seat, introductions and the seed), and its log is worked out again by replaying the rules. Each move is stored in its canonical form, holding only what its option needs, so a call is stored as just a call and a stored move is never larger than the budget allows for it. Limits set when a table is made bound a saved table (Table 1).

**Table 1** *Limits That Bound a Saved Table*

| Limit | Value |
|---|---|
| Players at once (Hold 'Em) | 6 |
| Seats in all, those who left included | 24 |
| Blinds (Hold 'Em) | whole numbers from 1 to 1,000,000, the small at most the big |
| Starting stack (Hold 'Em) | from 1 to 100 big blinds |
| Lines of talk kept per hand | 50, of at most 200 bytes |
| A seat's name, bio, provider and model | 40, 400, 100 and 100 bytes |
| Private detail of a move made for a seat | 300 bytes |
| Private detail of moves made for seats, in one hand | 16 KB as stored |
| Usage units counted | 8 keys of at most 32 bytes, "other" among them |
| Title and game settings of a table | 100 characters and 1,024 bytes |

*Note.* JSON can write a character in six bytes, and the budget allows for it. A saved Hold 'Em game is checked before dealing: at most 24 seats, numbered from 1, and no more chips, counted with a check at every step, than 24 starting stacks. With these limits every amount in play stays below 2.4 billion, so the window's JavaScript, which reads numbers as doubles, reads every amount exactly.

Every bet, raise or call in Hold 'Em puts at least a big blind into the pot, with three kinds of exception: at most six all-ins for less (short raises or short calls, one per player), the calls of a short raise's increment (at most five each), and the small blind's completion of the big blind. With at most 24 buy-ins of 100 big blinds in play, a hand has at most 2,400 moves of a big blind or more, 37 of the exceptions, 24 checks and 6 folds, 2,467 in all. Only checks and folds are made for a seat, so a hand has at most 30 of those.

Each game has its own budget, since its worst case is its own, and every game's worst case must stay under three quarters of the 1 MiB limit, 768 KB, so that the engine has room to grow without a game coming near the limit. Each game's budget test asserts that bound.

When the table moves for a seat, everyone sees a short public reason, and the seat alone sees the private detail of what went wrong. A hand keeps at most 16 KB of that detail as stored, whatever its number of decisions. Once a detail does not fit, it and every later one in the hand are dropped, and the seat gets a private marker that its detail was dropped instead. The public reason, and every other seat's view, are the same either way. Without this bound the detail grew with a game's decisions, and a Bridge hand, with up to 371 of them, came within 574 bytes of the limit.

For Hold 'Em, a test budgets each bounded part of a saved table at its largest: the seats, the standings, the game state, the usage, the recent summaries, the talk between hands, the settings, the owner's record, and the hand in progress with its moves, talk, notes of moves made for seats, and introductions. The sum is 502 KB for a table and 325 KB for a finished hand's document. A second test fills every part to its largest, with a raising war between the two biggest stacks at the largest blinds as the hand in progress, saves it, and checks that it fits the budget; it saves at 368 KB. Spades has a budget of its own: a hand has only 56 decisions, but the table may move for a seat at every one of them, and the carried game holds up to 20 players who have left. Its budget is 289 KB, and its fullest fixture saves at 280 KB. The fixtures record the moves made for seats through the engine's own function, so they keep the same detail bound as a table does. These limits keep a table within Dinah's document limit, and nothing is trimmed to make a table fit. A new game needs a budget of its own before it is accepted.

## Hold 'Em's rules

Heads up, the button posts the small blind and acts first before the flop and last after it. With three or more players, the two seats after the button post the blinds, and the seat after the big blind acts first before the flop. A raise must be at least the size of the last full raise, and the big blind counts as the first. An all-in for less than a full raise does not reopen the betting for a player who has already acted, unless the all-ins since that player last acted add up to a full raise, as the Poker TDA rule "Re-Opening the Bet" has it. Pots are split by what each player put in, and an odd chip goes to the first winner after the button.

## Spades's rules

Spades follows the standard partnership game as Pagat.com describes it (https://www.pagat.com/auctionwhist/spades.html). Four players in two fixed partnerships sit opposite each other, and each bids nil or 1 to 13 tricks, in turn from the dealer's left; a bid of no tricks is always a nil. Spades are always trumps, and may not be led until a spade has been played on another suit's lead, unless the leader holds only spades. A side scores 10 for each trick of its contract and 1 for each overtrick, a bag, and loses 100 for every 10 bags, the rest carrying over. A side that misses its contract loses 10 for each trick bid. A nil made wins 100 and a nil missed loses 100, and a nil bidder's tricks count as bags, not toward the partner's bid. The game is played to 500, with no score that loses it, and if both sides reach 500 on the same deal the higher wins.

Two cases Pagat does not settle are our own decisions: when both sides end a deal at 500 or more with equal scores another hand is dealt, and a player who cannot follow suit may play a spade on the first trick. The scoring is kept in one place, so that a table setting could later add house rules such as a score that loses the game; the tests already play with a loss limit of -200, but the form does not offer it. Since the standard game has no score that loses it, a side that keeps missing its contracts could keep a game going for ever, so a Spades table ends at its hand limit, 100 hands by default. In tests, games played by a simple bidder took at most 40 hands. Each player sees only its own hand, its partner's included, since Spades has no dummy.

The four positions are fixed for the game, the first and third in one partnership and the second and fourth in the other. A player who leaves frees a position and stays in the standings with its side's score at the time. A player who joins takes the lowest free position and plays for that partnership with its score and bags as they stand, and the deal moves clockwise by position. A saved game is checked before it is dealt: its seats, its hand count (below 1,000,000), its winner, and scores no greater than that many hands could make under the scoring, which is itself checked.

## Bridge's rules

Bridge is Chicago, the four-deal game, as Pagat.com describes it (https://www.pagat.com/auctionwhist/bridge.html). Chicago takes its auction, its play and its scores for each contract from the page's Rubber Bridge sections, and adds its own rules for vulnerability, games and part scores. The package doc gives the source of each rule.

North deals the first of the four deals with neither side vulnerable, East the second with North and South vulnerable, South the third with East and West vulnerable, and West the fourth with both vulnerable. The auction offers each bid from one club to seven no trumps only when it is higher than the last, a double only of an opponent's bid not yet doubled, and a redouble only of the caller's own side's bid that an opponent doubled. Three passes after a bid end the auction, and four passes at the start throw the deal in, so the same dealer deals again. The first player of the winning side to name the denomination declares. After the opening lead the dummy's hand is shown to everyone, and every turn to play from it is the declarer's: the turn's deciding seat is the declarer and its hand is the dummy's, which is the case the turn's two seats were designed for. A table test plays whole games and checks every card played from a dummy was the declarer's decision and no dummy was asked to play.

Contracts score as Pagat's rubber tables give them: trick points, overtricks, undertricks by vulnerability and doubling, the bonus for making a doubled contract, and slams. Chicago's game bonus is 300 not vulnerable and 500 vulnerable. Part scores carry from deal to deal until a side makes a game, and a part score on the fourth deal that does not complete a game scores 100 more. After the fourth scored deal the higher total wins. A test scores Pagat's own worked example deal by deal and reaches its totals.

Six decisions are our own, where Pagat is silent. A passed-out deal does not count as one of the four, and the same dealer redeals with the same vulnerability. Honours are not scored. A game clears both sides' part scores. Level totals after the fourth deal share the win, as level scores do at the hand limit. The positions are fixed in seat order from North, and a joiner takes the lowest free position, as in Spades. The default hand limit is 20 deals, every deal counting, passed-out ones included, because a table whose models always pass would otherwise redeal for ever; the usage cap is off by default and a table of models pauses only when its window closes, so neither would stop it. An ordinary game of four scored deals never reaches the limit.

A model seat's description of a deal is built from its own view: its hand, the dummy's once the opening lead has made it public, the auction with who made each call, the contract, the declarer, the vulnerability, the trick in play, the tricks won and the Chicago scores. When the declarer decides for the dummy, the description says that the card comes from the dummy's hand. The rules' prompt and every description say that partners may not describe or hint at their hands in table talk; Pagat lets partners share information only through their calls and the cards they play. A test plays a whole Chicago game through the model player and checks that no request holds a card another player still holds, except the dummy's once it is public.

Bridge has the most decisions of the three games. Its longest auction is 319 calls, so a deal has up to 371 decisions, and the table may record a move made for a seat at every one of them. With the hand's 16 KB bound on private fallback detail, its budget is 392 KB, and its fullest fixture, the longest auction followed by 51 cards with every move made for a seat, saves at 377 KB.
