# Recognition: the evidence model

> **Level: 🔴 Expert.** How evidence about a candidate becomes one confidence.

`internal/identify/match` turns what is known about a candidate into one confidence. It is pure and has no
media-type logic: each type hands in its own `Profile`.

A **signal** (`match.Signal`) is one comparison: its kind (title, date, maker, runtime, ...), where it was read
(file name, folder, tags, probe, library, a learned correction), the agreement (0 contradicts, 1 agrees) and the
reliability of that source for this file. A comparison that cannot be made is left out; unknown is never a mismatch.

`match.Combine` adds the signals in log-odds on top of the profile's bias:

- agreement above 0.5 adds up to the kind's `Agree` weight, below it takes away up to `Disagree`, both times the
  reliability, so an obfuscated name weighs little and independent agreement outweighs one unreliable mismatch;
- signals of one kind from one source count once (a folder name copied from the file name is the name's source);
- what corrections add (`learned`) is capped, so it never decides alone;
- a hard contradiction caps the confidence instead of being averaged away.

The result carries each signal's share (`model.SignalShare`) for the "why" of a match.

## The second comparison

`match.Fuzzy` and `match.FuzzyKey` (`fuzzy.go`) are asked only when the classic comparison found nothing.

- `FuzzyKey` reads past spacing, punctuation, filler words, number spellings and umlauts. It never reads past a typo,
  so it indexes a library (`works.FuzzyHeld`): exactly one work must read that way, the type's own year rule applies,
  and an alias that is part of its work's title does not count. Titles whose key is under five letters stay classic.
- `Fuzzy` compares one name with the names of one work. On top of the key it allows one typo in a word of five
  letters (two from ten), with at least one word exact, and two of the work's names run together. A number one side
  has and the other lacks is another work, a one-word title never passes on spelling alone, and a name that reads as
  another known work is refused.
