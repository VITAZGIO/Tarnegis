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

The board only shows: a row is who connects, a column is to whom. **✓** —
allowed, **·** — not, **◐** — only some ports (a rule from "Advanced"). While
the networks are in the simple setup, everyone sees everyone and everything is
ticked.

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

Links from the "Networks" section are rules too: they are seen in this list. It
is easier to change them there.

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
