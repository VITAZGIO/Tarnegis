# Access

The **Access** section decides who may go where inside the device network. For
example, a laptop may open a website on the home server, and a phone may not.

## The main rule: rights belong to the SSH user, not the device

Rights belong to the **SSH user**, not to the device. A device logs in to the
server under its own user. The rules you set apply to that user. So the rights
cannot be faked by logging in from another device under someone else's user.

A simple rule follows from this: if two devices came in under the same user, they
have the same rights.

## Three tabs

The section has three tabs: **Who sees whom**, **Advanced** and **Journal**
(the journal has its own chapter). Networks and links between them are set up
not here but in the **Networks** section — chapter "Device networks: simple and
advanced setup".

### Who sees whom

On the board, the top is who connects and the left is to whom. **✓** —
allowed, **·** — not, **◐** — only some ports (a rule from "Advanced"). A click
on a cell closes or opens access at once, and only in that direction: for two
devices to connect to each other, both cells are needed.

**Simple network setup** — one board, everything is ticked by default. A cleared
cell closes access, but the device stays in the list.

**Advanced** — each network has its own board; the network is chosen above it.
The first one is open when you come in; reorder networks by dragging their
buttons with the mouse — the order is saved on the server at once (the base
network is always last).
On top are the devices of this network. On the left are the same devices, then
below a line the devices of the networks it sees, and the servers. A network
without a link does not appear on the board: links are changed in **Networks**.

**Base network** — nothing is ticked at first, for new devices too. Tick a cell
and the device on top will see the one on the left in its list and can connect
to it.

A cleared cell also closes plugins between these devices: folders, clipboard,
files. If **Servers** is closed for a device, it has no folders or plugins from
the server; internet through the server stays. Cleared cells are kept when a
device is moved to another network and when the setup is switched. Cells ticked
in the base network work only while both devices are in it.

Cells can be cleared once every server of the network runs `meshd` 14 or newer.
Update the app on the devices too: an old one may keep a direct connection that
was opened before access was closed.

The same for one device is on its card (**Devices** → **Access**): which
network it is in, whom it sees and who sees it. It can be moved to another
network there.

### Advanced: groups and rules

Top left — **Check** (will A be let to B), below it groups and rules. On the
right — the same explanation as in the "?" hints.

Rules are for when a link between networks is not enough: for example, to open
one port of the home server to guests. They work only in the advanced network
setup.

- **groups** — you put devices into groups (the **Rights** button on a device);
- **rules** — "from → to", with ports. Empty means all ports. You can write a
  list: `22,80,8000-8100`.

There are two special groups: **"All"** — all devices and servers, and
**"Servers"** — the network servers themselves. A rule "A → B" allows opening
connections from A to B. The other way round needs its own rule. Between
different networks only a rule that names a network works; "All → All" does not
join networks.

Links from the "Networks" section are rules too. Here they are shown in one
line and changed there. A rule with ports is stronger than a cleared cell: the
named ports stay open.

The limits are 64 groups and 256 rules. If saving would go over them, the panel
writes nothing and says how many are needed and how many are allowed.

## How changes apply

New rules apply to new connections. A connection that is already running is not
cut by a rule. To end it, reconnect the device.

Rules are stored on each server separately. If the rules differ between two
servers, the panel writes "rules differ". Set the same rules on all servers.

## Without a server

Only the server checks the rules. Without a server nobody checks the rules: a
device is let in only from the last list that the server managed to pass on.
More in the chapter "No server".
