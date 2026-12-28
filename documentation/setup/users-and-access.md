# Users and access

Settings -> Users (administrators). An account has a **role**, a **grant per library**, and limits.

| Role | What it is |
|---|---|
| Administrator | Sees and changes settings, indexers, downloaders, *Arr connections, download folders, schedules and network; manages every library; sees jobs that belong to no library. |
| User | Works the queue; libraries are granted one by one. (Called operator before 2026-11; the first start renames it.) |
| Read only | Looks, and requests where allowed. |

| Library grant | The account may |
|---|---|
| No access | Nothing: the library is not there for it (a 404, never a 403). |
| Request | Browse, and ask for additions; an administrator approves each (Review -> Requests). |
| Add | Like Request, but approved at once: the item is added and the request is recorded as fulfilled. |
| Manage | Add, monitor, edit and delete. |

An older view-only grant ("Read") still works and is shown as *View only (old)* where an account has one. The per-account
"Requests need no approval" switch stays: it approves an account's requests on every library it may request in.

**Hide items tagged.** An administrator can keep an account from the items carrying a tag (or a tag below it), whatever
its library access: the items leave its lists and their pages answer 404. It is set when the account is created and from
**Edit** on the account, which shows the same fields as creation (role, libraries, interface levels, new-library grant,
tags). Lists, work pages (with their files, tracks and cover), playback, search results and a person's credit list honour
it; collection pages are not filtered by it yet. A file placed in several roots plays through any root the account may read.

## API keys

The account menu > User profile lists your keys; Settings > Users shows each account's to an administrator. A key is sent as
`X-Api-Key` or as a Bearer token and acts as its account.

| What | Effect |
|---|---|
| Deactivate | The key is refused until it is reactivated. Nothing else about it changes. |
| Reactivate | Only for a deactivated key. An expired key is not reactivated: edit its date. |
| Edit | Name and end date; no date means it never ends. |
| Revoke | The key is deleted and cannot come back. |

A key can be limited to one purpose (administrators only, field **Reaches**): **Worker node only** or
**Another instance only**. Such a key reaches nothing else and is answered `403` (`key-purpose`) elsewhere.
A paired instance sees only the libraries the key's user may read, and watch state is shared only for the accounts an
administrator matched (documentation/federation.md).

An administrator can list, deactivate, reactivate, edit and revoke any account's keys and create one for
another account. The text of somebody else's key is never shown to an administrator after it was created.
