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
