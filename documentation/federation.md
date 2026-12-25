# Paired instances (federation)

Two or more Solarr instances can be paired. Each keeps its own library, database and settings, and keeps working alone
when the others are down. Nothing is shared until a pairing is approved.

## Pairing

1. On instance B, make an API key under Users with the purpose "Instance".
2. On instance A open Connections > Instances (advanced settings), press "Add instance" and enter B's address, that key
   and the address under which B reaches A.
3. On B the request appears under Connections > Instances. Approve or decline it.

The key entered on A decides what A may see on B. A gets its own key on B's behalf the other way round; declining or
removing a pairing revokes that key when no other pairing uses it.

Plain HTTP to an address outside the own network lets the key be read on the way; the form warns about it.

## One direction is enough

When one side cannot be reached (behind a router, no VPN), leave its address empty, or let the connection fail: that
side keeps a request open at the other one and answers calls through it. The row says "Reached through its own
connection".

## States

Online, offline (no answer for two minutes), incompatible (the other instance speaks another protocol version; update
both), key refused, waiting for approval, disabled. Instances are greeted once a minute by the task
"federation_presence".

## Read-only for other instances

Settings > General > "Read-only for other instances": paired instances may read, but nothing is taken from them. This
instance still asks the others for its own requests.

## Per pairing

Metadata, file facts, fetch files and watch state can each be switched off per instance.

## Public address and provider paces

Providers limit by address. While a pairing is set to "Detect", each side looks up its public address (at most every
15 minutes, `federation.public_ip_url`, tried in order) and tells it to the other. Online peers that ask the same
provider from the same address split its pace: two instances each use half. An unknown address counts as the same one.
The pairing can also be set to "Same address" or "Another address". Without peers nothing changes.

## Folders and libraries

"Folders and libraries" under a pairing shows the other side's root folders and libraries, as far as its key's account
may read. A folder counts as the same one here when most of a sample of its files is found at the right size with equal
content; the path may differ. It can be set by hand or marked not shared, which detection then leaves alone.

A library is suggested when the media type matches and the name, a shared folder or at least half of a sample of its
titles agree. A suggestion links nothing. Folders and libraries are looked at once a day and on "Detect again".

## Differing metadata

While a library is linked to a paired instance, a field two providers answer differently is settled by: a value a person
set, then the library's provider order (best of the libraries holding the work), then the newest answer. A provider that
is off or not in the order ranks last, and so does a value its provider no longer delivers. Without a link the newest
answer wins, as before. The order is stored beside the works once a minute.

## Metadata from paired instances

Before asking a provider for something it has not cached (or whose copy is stale), Solarr asks every online paired
instance with "Metadata" on. The freshest answer is taken and kept with its own age. While another instance is just
fetching the same thing, Solarr waits for it for up to 30 seconds instead of asking the provider as well. A person's
explicit refresh always asks the provider. Instances whose clocks differ by more than five minutes are not asked.
