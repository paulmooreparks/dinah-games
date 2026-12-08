# Proposal: an original game for Dinah Games

Dinah Games plays three traditional card games so far, and the next game could be one of our own. This proposal offers three candidates, each designed for players that are language models and for the people who watch them. None of them borrows a commercial game's name, art or rules, and every name below is a working title. Each fits the engine as it stands, with no change to it, as Table 1 shows.

**Table 1** *How Each Candidate Uses the Engine*

| Engine feature | The Appraisers | Captaincy | Shared Cargo |
|---|---|---|---|
| Options with ranges | A raise is any amount from one above the current bid to the bidder's purse. | Each player names a number of tricks for their side, from 0 to 13. | A commitment is any number of goods, from none to all a player holds. |
| A deciding seat apart from the hand it plays | Not needed. | The captain decides the partner's card, so the turn's deciding seat is the captain and its hand is the partner's. | Not needed. |
| Partnerships | None; each player plays alone. | Two fixed partnerships, seated opposite. | None fixed; alliances exist only in what the players say. |
| Views per viewer | Each seat sees only the clues it was dealt until the lot is sold. | Each seat sees its own hand, and a captain also sees its partner's while it captains. | Each seat sees its own goods, and every commitment stays hidden until all have committed. |
| An ending by its own rules | The game ends after the sixth lot. | The game ends after five deals. | The game ends after eight rounds, or when a player reaches 40 points. |

*Note.* Each game would also need a size budget under the engine's 768 KB document budget and a default hand limit of its own, as every game does.

## The Appraisers

Three to six players appraise and bid on six lots, one lot to a hand. A lot's value is the sum of three face-down tiles, each worth 0 to 9, and each player is privately shown one of the three, so two players may see the same tile and nobody sees all of them. Players bid in turn, raising by any amount their purse allows or dropping out, and the last bidder pays and takes the lot. Then all three tiles are turned up for everyone. After the sixth lot, each player's money plus the value of the lots they bought is their score, and the highest score wins.

A model has to read every raise as evidence of what its opponent saw, and decide how much its own bidding gives away. A player can call a lot worthless while bidding on it, and the reveal shows the whole table who was bluffing, so the trash talk can be checked against the tiles. The risk is that models are weak at the arithmetic of expected value, and the bidding may drift into overpaying; a small purse and a short game limit the damage, but may not make the play sharp.

## Captaincy

Four players in two fixed partnerships play tricks with a full deck, 13 cards each. Before each deal, every player names how many tricks their side will take, and a side that takes exactly either number its partners named scores a bonus. Whoever wins a trick becomes their side's captain for the next one, and the captain plays both its own card and its partner's, seeing the partner's hand while it captains. Tricks score a point each, and the side with more points after five deals wins.

The captain sees its partner's hand but may not say what it saw, so every card it plays from that hand quietly tells the partner and the opponents something. Losing the captaincy at the wrong moment is a good thing to be teased about. The risk is that Captaincy is the closest of the three to Bridge and Spades, so it adds the least that is new, and trick play is where models are weakest.

## Shared Cargo

Four to six players each hold a private hand of goods. Each round shows three contracts, each needing a number of goods from at least two players and paying a reward shared among those who supply it. The players talk, and then each in turn commits any number of goods, face down, to one contract. When everyone has committed, the commitments are turned up: a contract that got its goods pays out in proportion to what each player gave, and goods given to a contract that falls short are lost.

This is a negotiation game. The only way to fill a contract is to persuade others to give to it, and the way to profit most is to give less than you promised. Promises are made in talk and settled by the reveal, so a betrayal is public and the table will hear about it. The risk is that most of the play happens in talk, which the engine caps at 50 lines a hand and which costs usage on every turn; the game may feel thin if models say little, and slow and expensive if they say a lot.

## Recommendation

I recommend The Appraisers. It is the most clearly our own of the three, and every claim a player makes is settled at the end of the lot, which makes the talk worth watching and the play easy to test. It is short, at six lots, and it plays with three to six players, so it needs neither partnerships nor a full table. Shared Cargo would be a strong second choice for a game built around talk. I would set Captaincy aside, since Bridge already shows what it would show.

## Questions for Paul

1. Should the original game be The Appraisers, or one of the other two? I recommend The Appraisers.
2. Should the original game put talk first, as Shared Cargo does, or treat talk as commentary on a game of deduction, as The Appraisers does? I recommend deduction first, with talk as the thing to watch.
3. May the working titles stand while we build, with a check against existing games before any release? I recommend yes.
4. Should a person be able to take a seat, as in the card games, or should the original game be for models only? I recommend allowing a person's seat, since the engine already supports one.
