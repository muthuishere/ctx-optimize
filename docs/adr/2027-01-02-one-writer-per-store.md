# ADR 2027-01-02: one update at a time per store, and a cleaner that counts shared files right

- **Status:** the owner asked for the design and the build together (2027-01-02). Built on `fix/one-writer`.
- **Found by:** the model and sampling spikes (`spike/go-models`). All four problems were repeated on a Mac.

## Problems

1. Two updates of one store at the same moment can leave one's nodes beside the other's edges. Nodes and edges are renamed into place one after the other, with no lock. v0.25.0 has it too.
2. When stores share files by hard link, the cleaner thinks deleting them frees nothing, so it goes on to delete a store it did not need to.
3. Two cleaners can both take over one stale cleaner lock.
4. A rotated log part written after the plan was made is still deleted.

## Decisions

1. **A lock the operating system holds** (`flock`, `LockFileEx` on Windows), in one small package. It ends with the process, so there is no stale lock to take over. It also keeps two goroutines of one process apart. Where the file system has no locks, the update goes on without one, as today.
2. **The lock covers the whole commit**, not one write: read the graph, write nodes and edges, wiki, index, manifest, source record. Parsing stays outside, so two updates still parse at the same time.
   - Every writer takes it: gather, history refresh, `add --json`, sources, adapters, `merge`, seeding a worktree, and the part of a pull we control.
   - `store.Locked(fn)` hands `fn` a store that already holds the lock, so a nested call cannot wait for itself.
   - The file is `graph/index/write.lock`: machine-local, outside the manifest. Seeding must never link or copy it, or two stores would share one lock. After taking it, check that the path still names the same file (the store may have been deleted and made again).
   - Wait up to five minutes, then fail with a message that names the store and the lock. Say so once when the wait passes two seconds.
   - Lookups never take it.
3. **An update that was overtaken does not vouch for the store.** If another update landed between this one's first read and its commit, and its source record is not the same tree, this one clears its "unchanged" marks. The next update then looks again.
4. **Both files are written before either is renamed.** A full disk then leaves the old graph whole, with an error, instead of new nodes beside old edges.
5. **A shared file counts as freed when the plan removes every name it has.** The same rule gives the real total after deleting: a skipped store frees nothing, and neither does what it shares. Windows still counts every name on its own.
   - `TestHardLinksCountOnce` changes on purpose: with a one-byte limit both linked stores go, and 300 KB is freed.
   - `store gc` uses the same rule for its "freed" figure.
6. **The cleaner uses the same kind of lock** (new file name; the old name stays protected), and re-checks a rotated log part right before deleting it.

## Already over the limit

A store root far over the limit, from an older version, must not fail or lose anything by surprise. A test pins it: the update succeeds, the notice comes first, nothing is deleted for an hour after it was shown, and the repo in use stays.

## Not covered

- A lookup that reads exactly between the two renames can still see new nodes with old edges, as today. The index notices and the next lookup is right.
- A power cut between the two renames. The next update repairs it.
- A version before this one takes no lock.

## Proof

The four known-bug tests run always, not behind a switch, and writer errors are fatal. Two real `ctx-optimize` processes update one store many times, on Linux, macOS and Windows. Graph files stay byte-identical for a single update.
