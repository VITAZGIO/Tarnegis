# Device network

Your devices — desktop, laptop, phone, home server — see each other by
permanent addresses and names, like in NetBird or Tailscale. The middleman is
not someone else's cloud service but your own server, the same one the tunnel
goes through.

Example: a home server runs a website on port 8080. From a laptop in a cafe you
open `http://home-server.mesh:8080` and get there. No public IP or port
forwarding on the router is needed.

## How to enable

1. **On the server** — the device network service. The server setup wizard
   installs it (the "Also install the device network" checkbox), or the panel
   on the server.
2. **On the first device**: Settings → server settings → "Device network" →
   "Enable". The network key is created automatically. Any device name will
   do, it becomes the `.mesh` name.
3. **On the other devices** — export the server from the first device (the
   network key goes with it, to a phone — as a QR code).

## How to use

- The "Device network" button on the main screen turns only the device network
  on and off. The big button does not touch it: open RDP sessions stay up.
- The device list is on the main screen, scroll down: who is online, address,
  direct link or via the server.
- Devices connect **directly** when possible (faster), otherwise via the
  server.
- On the phone the device network works in every app, even if only some apps
  are selected for the VPN: the rest go to the internet directly, while
  `.mesh` names and device network addresses go through the tunnel. Needs
  Android 10 or newer; on older versions only the selected apps see the
  device network. `.mesh` names open on the phone while bypass is on; without
  it use the `198.19.x.y` address.

### Name with a tail

If the `.mesh` name is already taken by another device, the new one gets a
name with a tail (`name-1a2b.mesh`). The device list says under it which
device holds the clean name. Often it is an old entry of the same computer —
remove it in the server panel, and the device gets the clean name at once.
The old name keeps leading to it for a week (the list shows «was: …»), so
links, RDP and SSH do not break at once. If another device needs the old
name, it gets it.

## Several servers

A network can have several servers, all of them equal. Servers are linked in
their panels with one code ("Servers of the network" → "Add a server" and "Join
a network"). If your account exists on a new server of the network, the app adds
its profile by itself — same user and key, device network on — and says "Server
… added to the network". Switch such a server off and it does not come back by
itself. You can also do it by hand: add the server's profile with the same
network key. The device stays connected to all servers of the network at once
(to the extra ones with a light connection, no internet traffic through them). If one server goes down, connections go through
another server both devices share; direct connections notice nothing.

- A device on two servers is listed once, with the same address and name on
  both.
- If there is no shared live server, the app says so: "no common server: it is
  connected via …".
- Access rules, approvals, freezes and removals are shared by servers linked
  in their panels. The journal is per server.
- If a server is removed from the network, its profile added by the app is
  switched off with a notice.

## What the server panel can do

- **Approval.** If "New devices — after approval" is on in the panel, a new
  device waits first: the app says "awaits approval in the panel of server
  …", and no other devices are visible until it is approved.
- **Freezing.** A frozen device stays in the network with its address and
  name, but connects to nobody and nobody connects to it. The app says so.
  Both are per server.
- **Exit chain.** The panel can send an "Exit through" setting for a server.
  It is applied as if you set it yourself, with "set in the panel of server
  …" next to it. You can change it as usual: the newer change wins, and the
  panel sees your value. If the chain names a server you have no profile
  for, the app says "needs a profile for server …" and no internet goes
  through that chain until you add it.
- **Panel suggestions.** Servers suggested by panels are shown below the
  device list with an "Add profile" button: the address and network key are
  filled in, you enter the user and key yourself.
- **Several networks.** The panel can split the network into several (advanced
  setup). A device sees its own network and those it may connect to; each is
  listed under its own heading. Clipboard, phone link, passwords, machine
  readings and other shared data stay inside their own network. Remote desktop,
  files, SSH and wake-up also work with devices of another network if it is
  visible.

## Home network through a device

A home computer can give your devices access to the whole home network — the
router, a NAS, home services — wherever they are.

**On the home computer:** "Device network" → "Home network" → "Give access to
the home network through this device". Enter the network (e.g.
`192.168.50.0/24`) and tick the devices that may use it. New devices get no
access by themselves; devices of another network are not listed. Access covers
all TCP ports of that network (no UDP yet).

**On a phone or laptop:** the same block shows "Home network … via …" — tick it.
Addresses of that network now open through the home computer. On the phone a
newly enabled network starts working after the VPN reconnects.

What the line under the tick means:

- "go through the device" — everything works through the home computer;
- "this device is in that network now" — you are at home, addresses go
  directly;
- "the local network here matches the home one" — where you are now uses the
  same addresses (`192.168.x.x` is everywhere): the app does not break the local
  network, addresses go there and will not reach home. Pick a less common home
  address range if this happens often;
- "the device is offline" — the home computer is off or stopped giving access.

Home services will see connections coming from the home computer: address rules
that let it in will let the ticked devices in too. In the version without VPN,
browsers usually reach local-network addresses past the proxy — the VPN version
is more convenient for the home network. All of this is in the API too:
`GET/POST /api/homelan`.

## If the server is unreachable

Home internet is down or the server is off — devices that have already
connected directly keep working with each other: shared clipboard, mirrored
folders, files. The list shows it as "no server, direct". Restarted the app
without the server — devices in the same local network find each other on
their own within about half a minute. A device with no direct path cannot be
reached without the server, and the app says so right away.

This also works when there is no server from the very start: the PC
rebooted and the home internet is down. The "Device network" button turns
on, and the status line says "no server, direct: 2" (how many devices are
seen) or "no connection, no neighbours in sight". The round button turns
off with an error meanwhile: without the server there is no bypass. When
the internet is back, the device network connects to the server by itself.
The round button also comes back by itself if it went off because the server
was lost; if you switched it off, it stays off.

A device removed in the panel while you were without the server stops being
let in as soon as this device talks to the server again.

### On the phone

The phone behaves the same way: at home without internet it turns on (after
a reboot too), the device network works, and the notification says "No
server, direct: 1" or "No connection, no neighbours in sight". The phone
looks for the server by itself: every few seconds at first, then about once
every half a minute, and right away when the network changes or you turn the
screen on. When the internet is back the notification says "online, through
the server" — nothing to touch.

You don't have to turn mobile data off: the phone looks for neighbours in
Wi-Fi even when Android says "Wi-Fi has no internet access" and goes online
over mobile data.

**Screen off.** While neighbours are connected directly, the clipboard and
files keep working with the screen off. If the link to the PC was lost (the
PC rebooted, the phone left home), the phone keeps looking for it with the
screen off too, but in deep sleep (after half an hour to an hour of lying
still) Android wakes apps only now and then — the neighbour is found at one
of those wake-ups or as soon as you turn the screen on. So that Android does
not put the app to sleep entirely, allow it:

- **Battery → Unrestricted** (Settings → Apps → Tarnegis → Battery).
  Otherwise the system may stop it after a while.
- **Autostart** — on Tecno/Infinix (HiOS), Xiaomi (MIUI/HyperOS) and similar
  phones this is a separate switch in the "Phone Master" or the app
  settings. Without it the app does not come up by itself after a reboot.
- **Always-on VPN** (Settings → Network → VPN → Tarnegis → "Always-on
  VPN") — then the app turns on by itself after a reboot, even if the server
  is unreachable.
