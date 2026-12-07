# Spaces

A space is a separate part of the device network. Its devices see only each
other and the servers: devices of other spaces do not exist for them — not in
the list, not on the map, not in plugins. Each space has its own shared
clipboard and plugins. It is still one network with the same network key.

The owner's devices see every space they may connect to, with the space name
next to each device. This is how the owner helps set up someone else's device:
remote desktop, files, SSH. The other way, from a space to the owner, is closed.

Where: **Access** → **Spaces**.

## How it works

- A space is an access group marked as a space. A device is in a space when its
  account is in that group.
- A device without a space is in the **owner space**. That is where every device
  lives while there are no spaces. In rules it is called «Space «…»» (group
  `@home`).
- A device can be in one space only.
- The «My device» role (network update) exists only in the owner space.
- Servers are in no space: everyone who may reach them sees them.
- Spaces work only while access rules are on.

## Which rules work between spaces

Inside a space every rule works as before. Between spaces only rules that name
the space (on either side) or the owner space work. General rules like
«All → All» and the role rules of the simple mode do not work between spaces.
So a new space gets no access to the owner through old rules.

A device sees a device of another space only if it may connect to it. If only
the other way is allowed, it knows nothing about it except its address — and
only to accept the connection.

## Invite a person

One button does it all:

1. Creates a space with the given name.
2. Writes the rules: inside the new space — everything; from the owner space
   into it — everything; from it to the owner — nothing; to the servers — all
   server plugins (see «Server plugins and spaces»). If the server's meshd
   cannot split them by space yet, only mirror folders, backups, the ad block
   list and site check are opened.
3. Turns rules on if they were off. Before that it adds the rule «Owner space →
   All», so the owner's devices keep the access they had.
4. Shows the invite code for the first device in that space.

Before turning rules on the panel says in one sentence what will change.

More devices: **Devices** → **Add device** → the **Space** field.

## The list of spaces

Each space shows its devices and how many are online. **Rename** changes the
name everywhere: the group, the rules and the accounts; the space keeps its
data on the servers. **Remove** removes an empty space at once; if it has
devices, the panel asks whether to move them to the owner space. The rules of a
removed space go with it. Then the panel asks whether to erase its data on this
server too (shared clipboard, shared folder, machine history). Data that is not
erased stays in **Plugins** as «data of a removed space» with its size and an
**Erase** button. It never attaches to a new space, even one with the same
name.

**Open server plugins to this space** — a button on a space created by the
previous panel version: then «Invite a person» did not let it reach the shared
clipboard, shared folder and machines on the server. The button adds one rule
«space → servers» on the plugin ports; no access to the owner appears. Needs
meshd version 11.

Move one device: the device card → **Access** → the **Space** field. The
device's new clipboard items, files and machine readings go to the new space;
what it left in the old space stays there.

## Server plugins and spaces

| Server plugin | With spaces |
|---|---|
| Shared clipboard | each space has its own: history, missed items, device names |
| Device files (shared folder) | each space has its own folder; the other one cannot be reached |
| Machines (history) | each space has its own reading history |
| Backups | as before — each owner has their own; **Plugins** shows usage by space |
| Mirror folders | access per device; the access list groups devices by space |
| Ad blocking | one server list for all spaces |
| Site check | keeps no data |

The owner space data stays where it was before spaces: nothing moves after the
update. In **Plugins** the clipboard, shared folder, machines and backups have
a **By space** block with the usage of each space.

## Several servers

Spaces, rules and accounts are shared across the server network and reach every
server by themselves. The permanent space id (its data on the servers lives
under it) is shared too. Each server needs a meshd that knows spaces: an old
one does not, and a meshd before version 11 does not split server plugins by
space. While rules differ between servers, the panel warns as usual.

## Old programs on devices

A program from before spaces gets no devices of other spaces. An owner's device
with an old program does not see other spaces until it is updated.
