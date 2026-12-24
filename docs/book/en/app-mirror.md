# Mirrored folders

The same folder on all your devices — for example Obsidian notes on a PC,
a laptop and a phone. An edit on any device goes to the folder's server
and from there to all the others. Works over the device network, **even
when the internet tunnel is off**.

## Folder server

Each folder has **one server** — the device where it is the "main" copy.
Best an always-on one (a home server, a computer that stays on).

1. On the server add the «Mirrored folders» app.
2. **«Sharing»** tab → full path to the folder → «Share». Type the name
   first and the path fills in by itself: `<program folder>/mirrored_folders/<name>`
   (created if it does not exist). Any other folder works too.

Nested folders cannot be shared: one file — one server.

The "server" can also be your rented VPS (the same one the tunnel runs
through): in its panel, «Plugins» tab → «Mirrored folders» → «Add folder».
That way the folder stays in sync even when no two devices are ever online
together — the VPS is always reachable.

## Who sees a folder

Like Syncthing: **a new device of the network sees no folders until you
tick them for it.**

1. On the folder server — the **«Access»** tab: every device of the network,
   servers first, then the rest, alphabetically. Offline devices are listed
   too (greyed), so access can be given in advance. On the right — how many
   folders each one sees.
2. Tap a device → tick folders. A tick is saved at once; «All» and «None»
   do it in one go.
3. A new device is not listed yet — «Refresh device list».

On the «Sharing» tab each folder says which devices see it.

Untick — syncing of that folder stops on the device with «the owner closed
access to the folder», **its files stay where they are**. Tick again —
syncing continues from the same point; what is already there is not
downloaded again.

Access belongs to the device, not to its address or name: renamed or
readdressed — access stays. A device that was removed in the panel and
comes back with a new id is a new device.

**Upgrading cuts nobody off:** folders shared before this version are first
visible to everyone, as before. As soon as the network starts naming
devices (a new `meshd` on the network server), every device known at that
moment gets those folders; after that, only by ticks. A new folder is
visible to nobody until you tick it.

Folders on the rented server («Plugins» → «Mirrored folders») work the same:
in the panel under the folders, «Who sees the folders» → «Folders…» at a
device.

### A folder for a device in another network

A folder can also be given to a device in another device network, even if that
device does not see your network. It is enough that the folder server sees the
device.

1. On the folder server, «Access» tab: devices of other networks are at the
   bottom, under the name of their network. Tick the folder for the device. By
   default it may read and change files; «Read only» can be set instead.
2. On that device the «Folders» tab shows «A folder is offered to you» with
   the name of your device. Choose where to keep it there and press «Connect».
   Nothing is downloaded before that.
3. After that it is an ordinary folder: changes go both ways, conflicts, trash
   and versions work.

The folder server opens the connection, so no rules in the panel are needed.
The other device learns only the name of the folder server and the folders
ticked for it. The server does not appear in its device list, and no other
ports are opened to it.

Both devices need a program version with this feature and the plugin. The
device card on the «Access» tab says whether they are connected. A rented
server (folders in the panel) does not call devices of other networks itself.

### Read only

A ticked folder in the device card has a choice: **«Read and write»**
(as usual) or **«Read only»**. Read only is for a device that must not mess
anything up: it gets the whole folder but cannot change anything in it.

- Changes on such a device go nowhere: a changed file is replaced by the
  server version, a deleted one is downloaded again, a new one is removed.
  The old copy stays on that device in the `.~mirror-trash` folder inside the
  synced folder (30 days) — a mistake can be looked at there. The log gets
  one line per pass: how many were put back.
- **«May change»** — folders or files where this device may write: «Add»
  opens the folder tree (search, expandable folders); pick a folder or a
  file, or type a path. Inside, everything works as usual: create, change,
  delete, conflicts, versions — and other devices see the result. A folder
  that does not exist yet may be typed in advance: it appears when the
  device writes to it.
- Folder `out` opens `out` and everything inside, but not `out-old`. Moving
  a file from the read-only part into `out` makes a copy: the original comes
  back.
- The folder server checks it, by the device id from the device network.
  Settings on the device itself widen nothing; «receive only» in a subfolder
  works as usual.
- Remove a subfolder or set «Read only» — writing stops at once, including
  an upload already in progress.

On the device the folder shows «Read only» and where writing is allowed. On
the «Sharing» tab each folder shows how many devices only read it. After an
upgrade all earlier ticks are «Read and write».

### Do not give

Under the level there is a **«Do not give»** list: folders and files this
device does not get at all. It works with either level and uses the same
tree.

- The server does not show, serve or accept writes to these paths for that
  device; conflict copies of such files are hidden too.
- The device removes copies it already has (not to its trash: the point is
  that they are not there; everything stays on the server). Its own files
  created there stay and are not sent. The device shows «Hidden by the
  owner» on the folder.
- «Do not give» wins over «May change»; one path cannot be in both lists.
  Remove the exclusion — the files come back on the next sync.
- An older version of the program simply stops getting hidden files: its
  earlier copies stay with it, and it deletes nothing on the server.

An older version of the program on a read-only device does not know about
it: the server refuses its changes, it shows «files waiting» with an error
and retries every 15 seconds, and deletes nothing locally. Update the
program on that device — then its changes are put back from the server.

The tick **Give access to new devices** (the "Access" tab, off by default): a
device that appears in your network for the first time gets all folders from
here at once. Devices that were already there get nothing from it, nor do
servers and devices of other networks. It does not bring back a folder tick you
removed later.

## Connect a folder on another device

1. Add the app. The **«Folders»** tab shows «Server found» — once the owner
   has ticked at least one folder for this device.
2. Pick **where to keep** the folder on this device and the mode. The
   path is filled in already: `<program folder>/mirrored_folders/<name>`.
3. «Connect».

Modes:

- **send and receive** (normal) — like Obsidian on every device;
- **receive only** — a copy of the server; your local edits are not sent
  and not overwritten (if the server changes the file, your edit stays next
  to it as a copy);
- **send only** — a backup, e.g. phone photos: deleting on the phone does
  **not** delete the file on the server.

If the chosen folder already has files (system junk and empty folders do
not count), the app asks what to do with them:

- **Take from the server** (default) — your files go to a zip
  «<folder> до подключения <date>.zip» **next to the folder** (the path is
  shown in the dialog; if that place is not writable — into the app data,
  `before-join`), then the server content comes into the folder. Nothing of
  yours is sent to the server.
- **Merge** — as before: identical files are not transferred, different ones
  become conflict copies, nothing is overwritten, but **all these files go
  into the shared folder on every device**.
- **Cancel** — pick another folder.

The same on the phone. «Share a folder» that already has files asks nothing:
that is what sharing is for.

«Disconnect» stops syncing; the files on the device stay.

## Program folder

Each device has a visible **program folder** for this app:

- Linux — `/DATA/AppData/ssh_tunnel` when `/DATA/AppData` exists (CasaOS,
  ZimaOS), otherwise `ssh_tunnel` in the home folder;
- Windows — `ssh_tunnel` in the user folder;
- phone — `ssh_tunnel` in the root of phone storage.

Inside are two folders with English names: `mirrored_folders/<folder name>/`
— the default place for new mirror folders, and `backups/<folder name>/` —
snapshots. Folders connected earlier stay where they are.

## Status

Each folder shows «in sync», «N files waiting» (e.g. the server is
unreachable — edits queue up and go out by themselves, even after a day
and a reboot), «conflict» or «the owner closed access to the folder».

## Conflicts

If a file was changed on two devices before they exchanged edits, **both
versions are kept**: the second one is placed next to it as
«file (конфликт, phone, 03.11.2026)». You get a notification, and the
**«Conflicts»** tab shows both versions side by side with buttons:

- **keep this** — the main file stays, the copy goes to the trash;
- **keep that** — the copy becomes the main file, the old one goes to versions;
- **keep both** — both stay, the conflict leaves the list.

Delete vs. edit: **the edit wins** — the file comes back.

## Trash and versions

Everything replaced or deleted is kept on the server for **30 days**.
«Trash & versions» tab → «Restore». A restore can be undone too: the
current version goes to versions itself.

## Folder snapshots

On the device that **shares** the folder, the **«Sharing»** tab → the
folder's **«Snapshots»** block.

- **How often** — «Manual only», «Every day», «Every 3 days» or «Every
  week», and a time (03:00 by default, this device's clock). If the device
  was off at that time, the snapshot is taken at the next start — just one,
  however many were missed.
- **Keep** — how many latest snapshots to keep (3 by default, 1 to 30).
  «Before restore» snapshots are kept on top of that, but no more than 3.
- **Take now** — a snapshot on demand.
- The list shows the date, size, file count and why it was taken
  («scheduled», «manual», «before restore»), with **Download** (on the
  phone a copy goes to «Download») and **Restore**.

A snapshot is a plain **zip**: the folder's files at their paths plus
`snapshot.json` (folder, time, change number, file list with hashes, app
version). Any archiver opens it — take a single file out yourself.
Snapshots are **not inside the folder**, so they never sync; the path is
written under the list («Stored in: …»).

**Backups** — a row above the shared folders, one per device. **«Default
folder»** — `backups` in the program folder (the path is shown under the
choice); **«Own folder…»** — any other: a path, «Browse», «Save». Each
shared folder gets its own subfolder, archives in it are named by date
(`YYYY-MM-DD HH-MM.zip`). Existing snapshots move when you change it, back
to the default folder too. It cannot be inside a shared folder, and a folder
holding snapshots cannot be shared: the archives would sync to every device.
A snapshot is taken from the folder server's state at one
moment: edits arriving meanwhile just wait, they are not lost. Excluded and
temporary files are left out. If the disk is full, no snapshot is taken, the
list shows the error and old snapshots are **not deleted**. Snapshots do not
count against the folder quota; their total size is shown in the block
header.

**Restore** brings the **whole folder** back to the snapshot. A «before
restore» snapshot is taken first (if that fails, the folder is untouched).
Then the folder server makes normal changes: extra files go to the trash
(30 days), changed ones are replaced (the old ones go to versions), missing
files and empty folders come back. Every device gets it through normal sync.
An edit on a device that has not reached the server yet is not lost — it
becomes a conflict copy. At the end — a message and a log line «Folder
restored to snapshot <date>: changed N, deleted M, added K» (the text itself
is in Russian).

## What is not synced

Always excluded: the Obsidian window layout (`.obsidian/workspace*.json`),
editor temp files, Syncthing conflicts (`*.sync-conflict-*`), `.DS_Store`,
`Thumbs.db`. Own exclusions — the settings button of a folder on the
«Sharing» tab (one pattern per line, e.g. `*.log`).

Links are not transferred. Folders are, empty ones too.

**A deleted folder is deleted on every device.** If another device still has
its own file in it that the server lacks, the folder comes back with that
file (own data beats a delete; the log names the file). The program's temp
files and system junk (`desktop.ini`, `Thumbs.db`) do not block the delete.
If the folder holds excluded files, it stays on that device only. Empty
folders left on other devices by older versions are removed by the next
sync after the update.

Obsidian says «Could not move … to the system trash» — Windows did not take
the folder into its recycle bin (network drives, very long paths). In
Obsidian: Settings → «Files and links» → «Deleted files» → «Move to Obsidian
trash (.trash folder)». Exclude `.trash` with a pattern if you like.

Names that differ only in
letter case do not coexist on Windows and phones — such a file shows up as
«waiting».

## Phone

- To keep a folder in phone storage (e.g. an Obsidian vault), Android must
  give the app **«All files access»** — the «Allow» button in the app.
- There is no separate permanent notification: the VPN service runs it in
  the background.

## Moving from Syncthing

First **two weeks on an unimportant folder**. Do not remove Syncthing: move
to mirrored folders only a folder already taken off Syncthing — two programs
on one folder get in each other's way.
