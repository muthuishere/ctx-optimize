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
4. **Both files are written before either is renamed.** A full disk then leaves the old graph whole, with an error, instead of new nodes beside old edges. The manifest and the source record are now replaced by rename too: written in place, a full disk or a second process could leave half a file (`parse source.json: unexpected end of JSON input`, seen when two processes raced).
5. **A shared file counts as freed when the plan removes every name it has.** The same rule gives the real total after deleting: a skipped store frees nothing, and neither does what it shares. Windows still counts every name on its own.
   - `TestHardLinksCountOnce` changes on purpose: with a one-byte limit both linked stores go, and 300 KB is freed.
   - `store gc` uses the same rule for its "freed" figure.
6. **The cleaner uses the same kind of lock** (new file name; the old name stays protected), and re-checks a rotated log part right before deleting it.

## Found while building

- **Nobody waits while holding a lock.** `merge` reads each source under the source's lock, lets go, then takes the target's; all sources are read before the first is merged, so a bad source now merges nothing. Seeding holds the new store's lock and only tries the sibling's: when it is busy, or changed, the gather reads the tree instead.
- **`store delete` takes the lock too.** Without it, Windows removes the graph and then fails on the open lock file. On Linux and macOS the lock file is removed last and while the lock is still held, so a waiting writer starts over on a new file; on Windows it is removed after it is closed, which fails while anyone has it open. After that only empty folders are removed. An update that gets in during that last moment either keeps what it writes, or finds its folder gone and fails with an error before it records anything; it is never silent. Running it again fixes it.
- **A pull's script runs without the lock** (it may run ctx-optimize itself), and an empty destination stays empty for it. Only unlinking seeded files and building the index lock.
- **Adapter scripts and source dials run outside the lock.** Each adapter's batch is committed by itself, as before; wiki and manifest follow in one hold.
- **Windows cannot replace a file another process has open,** and lookups take no lock: a rename there retries for a few seconds.
- **The team server** never packs or links the lock file.
- **Cleaner:** the lock file, and the folder times that creating it changes, do not count as use.

## Already over the limit

A store root far over the limit, from an older version, must not fail or lose anything by surprise. A test pins it: the update succeeds, the notice comes first, nothing is deleted for an hour after it was shown, and the repo in use stays.

## Not covered

- A lookup that reads exactly between the two renames can still see new nodes with old edges, as today. The index notices and the next lookup is right.
- A power cut between the two renames. The next update repairs it.
- A version before this one takes no lock.

## Proof

The four known-bug tests run always, not behind a switch, and writer errors are fatal. Two real `ctx-optimize` processes update one store many times, on Linux, macOS and Windows. Graph files stay byte-identical for a single update.
