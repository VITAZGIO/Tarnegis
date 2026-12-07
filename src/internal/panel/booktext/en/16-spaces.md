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
   into it — everything; from it to the owner — nothing; to the servers — only
   plugins that keep data per device (mirror folders, backups, the ad block
   list, site check).
3. Turns rules on if they were off. Before that it adds the rule «Owner space →
   All», so the owner's devices keep the access they had.
4. Shows the invite code for the first device in that space.

Before turning rules on the panel says in one sentence what will change.

More devices: **Devices** → **Add device** → the **Space** field.

## The list of spaces

Each space shows its devices and how many are online. **Rename** changes the
name everywhere: the group, the rules and the accounts. **Remove** removes an
empty space at once; if it has devices, the panel asks whether to move them to
the owner space. The rules of a removed space go with it.

Move one device: the device card → **Access** → the **Space** field.

## Several servers

Spaces, rules and accounts are shared across the server network and reach every
server by themselves. Each server needs a meshd that knows spaces: an old one
does not. While rules differ between servers, the panel warns as usual.

## Old programs on devices

A program from before spaces gets no devices of other spaces. An owner's device
with an old program does not see other spaces until it is updated.
