# Device networks: simple and advanced setup

Where: **Networks** → **Device networks**. The switch on top: **Simple setup**
or **Advanced setup**.

## Simple setup

The default. One network, all devices see each other and the servers. There is
nothing to set up.

## Advanced setup

Devices are sorted into networks. Inside a network everyone sees everyone.
Outside — only what is ticked in the **Sees** list of the network:

- **All networks, new ones too** — everything there is and will be, the servers
  included;
- **Servers** — the servers themselves: their folders, shared clipboard and
  other plugins, the panel at the network address;
- or separate networks by name.

A link is one-way: the first network sees the second, the second does not see
the first until you tick it there too. A new network sees only itself at first,
not even the servers. Internet through the server does not depend on these
ticks.

A device is moved to another network by the choice in its row or with the
mouse: grab the row and drop it on another network's card. Everything is saved
together with **Apply**.

### Show devices without access

Access from one device to another can be closed on the board — **Access** →
**Who sees whom** (the **Who to whom** button on a network). The tick decides
what the list shows then: on — the device is seen but cannot be connected to;
off — it is not seen. It is on by default. In the base network it is always off.

### The base network

It holds devices that are not sorted yet. **They do not see each other** until
you tick cells on its board. The
base network cannot be removed. For another network to see new devices before
they are sorted, tick **Base network** or **All networks, new ones too** on it.

### A new device

**Add device** has a **Network** choice; the default is the base network. The
choice is shown in the advanced setup while "Device network" is on for the
device. It can be moved later here or on the device card.

## From simple to advanced

The panel shows the layout at once: create one or more networks and choose a
network for each device. Nothing changes until **Apply**, then everything is
written in one go.

If the device the panel is open from would stop seeing the servers, the panel
asks: turn on **Servers** for its network, apply anyway or cancel.

The old roles ("My device", "Server", "Guest") and general access rules are
removed at the first layout. Rules between your own groups stay.

## Back to simple

The panel names the networks that will get access to all devices and servers.
The layout is kept. The next time the advanced setup is turned on, the panel
asks whether to bring the previous networks back and shows them before applying
— you can change them. Devices that appeared meanwhile are in the base network,
marked **new**.

## What each network has of its own

| What | With networks |
| --- | --- |
| Shared clipboard on the server | each network has its own |
| Shared folder ("Device files") | each network has its own |
| Machine history | each network has its own |
| Backups | per device, networks do not matter |
| Mirror folders | access is given to a device and does not change when it is moved; works while the devices see each other |
| Ad blocking | one server list for all networks |

At the first layout the previous shared data goes to the network that got most
of the devices. When a device is moved, its old clipboard items and files stay
in the previous network.

If a network is removed, its devices go to the base one. Its data is shown in
**Plugins** as "Data of a removed network" with its size and an **Erase**
button. It will not attach to a new network with the same name.

## Updates

Any device with an account on the server may ask to update the servers, whatever
network it is in. Auto-update does not depend on the network either. If "Device
network" is off for a device, the version does not reach it: update it by hand.

## Several servers

The layout is shared: changed on one server, it reaches the others. The advanced
setup needs `meshd` version 13 or newer on every server. The panel checks it on
the server it is open on; update the others yourself with **Update on all
servers**.

## An old app on a device

An app from before several networks were supported shows only the devices of its
own network. Update it to see the others.
