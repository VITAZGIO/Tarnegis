# Remote desktop

A Windows desktop over RDP from a PC or a phone, without port forwarding.

## RDP relay — install once

RDP itself is handled by a **relay** — guacd (Apache Guacamole) on a computer
in the **same local network as the machines**:

    docker run -d --name guacd --restart unless-stopped -p 4822:4822 guacamole/guacd

Do not open port 4822 to the internet: guacd asks for no password.

Open «Relay settings» at the top of the plugin and enter its addresses:
**local** (address:4822, works in the same local network) and **device
network** (name.mesh:4822, works from anywhere; on the guacd computer turn on
letting other devices reach its services). One is enough; with both, the app
tries the local one first. If it does not answer at once, the app also tries
the other and uses whichever answers first.

## Machines

«Add a device»: any name and the machine's addresses. The login can be
remembered on this device.

### Two addresses

The **relay** connects to the machine, not the phone, so these are the
addresses the relay can reach. Where the phone is only affects the way to the
relay, which is why the relay has two addresses too.

- **Local address** — the machine is in the same network as the relay.
- **Device network address** — name.mesh; pick it in «From the device
  network» or type it. Use it if the machine may be in another network. The
  relay computer needs Tarnegis **in VPN mode** to see the device network. It
  does not have to resolve .mesh names: the app passes it the final address.

With both set, the app has the relay check the local address **without a name
or password**. If there is no answer within a few seconds, it uses the device
network address. After that the address never changes: not on a wrong
password, not on a security error, not when a session drops. The address in
use is shown when the session starts and at the end of the button row.

The app remembers which device owns the device network address. If another
device takes the name, the password is not sent there and the app asks you to
choose the machine again. A local address cannot be checked this way, so
reserve it for the machine in your router.

Old entries work as before. If you have two entries for one computer, add the
second address to one of them and remove the other.

### Wake-on-LAN and Windows

Inside «Add a device», the folded **«Wake-on-LAN»** takes the
network card MAC and, optionally, a broadcast address and port: the machine
gets «Wake». All your devices see the entry and all of them send the packet,
so a device next to the PC (say, a home server) wakes it from anywhere.

Remote Desktop must be on in Windows (Settings → System → Remote Desktop;
Windows Pro). If you see «wrong security type», try another «Security» in the
entry.

## In a session

- **⌨** — on-screen keyboard (tap to open, tap again to hide). What you type
  is what appears, whatever the Windows layout. In shortcuts a Cyrillic
  letter works as the Latin key in the same place;
- **Touchpad / Touch** — how the finger moves the cursor;
- **🌐** — switch the Windows keyboard layout (Win+Space);
- **LMB** (tap to hold, tap again to release), **RMB**;
- **🖼** — paste a phone photo into the PC (needs Phone link there). The entry
  can have any name. With a device network address the computer is known;
  otherwise the app asks once and remembers. Change it in «Edit» → «Computer
  for photos». If that computer is offline, the photo is not sent elsewhere;
- **Ctrl+C**, **Ctrl+V** — the whole shortcut in one tap;
- sticky **Ctrl, Alt, Shift, Win**; Esc, Tab, arrows, **Ctrl+Alt+Del**,
  **Alt+Tab**;
- **quality**;
- **scale** — auto or 100–300 % (reconnects), remembered per machine on this
  device. A larger scale means a smaller Windows desktop and a bigger picture.
  On a phone, «auto» gives a desktop about 480 pixels wide, so apps lay out as
  on a phone. For an even narrower one choose 200 % or more (the text gets
  less sharp). On a computer, «auto» is 100 %. Some apps have their own
  minimum window width and will not get narrower than that;
- **⛶** — full screen, **✕** — disconnect.

The resolution follows the window; with the keyboard open the picture keeps
the full phone width and the visible strip follows the cursor. A dropped
connection reconnects itself.
