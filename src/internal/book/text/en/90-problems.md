# Common problems

## Does not connect

- Press **Check** on the main screen: it shows step by step where it breaks —
  network, server address, port, key.
- "The server did not accept the key" — the device may have been frozen or
  deleted in the server panel, or the wrong key is selected.
- "The server does not respond" — check the server address and port.

## Connected, but websites do not open

- Look at the log (the icon with lines at the top): it shows where each
  connection goes.
- Is the site in the "direct" list? Then it bypasses the server — and the ISP
  may block it.

## Calls or games do not connect

They need UDP. It goes through the relay on the server.

- Is **"Route UDP"** on in the server settings? It takes effect at once, no
  reconnect needed.
- Is the relay installed on the server? Install it in the server panel or
  with the VPS setup wizard.
- The log shows dropped UDP and the reason. Frequent repeats are joined into
  one line with their number.

## No internet after closing the app

The app removes the system proxy on exit. If it crashed, start it and quit via
the tray icon → "Quit".

## The window disappeared

The close button hides the window to the tray icon, the tunnel keeps working.
If the icon is not visible, press the "^" arrow next to the clock. To quit —
right-click the icon → "Quit". Separate windows (the Book, plugins) live on their
own and close with their own close button.

## A program says "non-public IP address"

Programs that check a site's address before connecting answer like this when
**"Fake addresses (fake-IP)"** is checked: a `198.18.x.x` address looks
internal to them. Uncheck it or add the site name to **"Always real address"**
(for example `.deepseek.com`). Excluding the program from the VPN does not
help: on Windows DNS is asked by the system, not by the program.

## The router, printer or NAS does not open

The local network goes directly by default. If "local network through the
tunnel" is on — turn it off.

## The server got a new IP

Open the pencil next to the server, type the new address and save. This also
works for a server "from the panel": the program checks that the same server
answers at the new address, and once the panel sends its own address, uses that.
To bring back the address from the panel, clear the field and save.

## "The VPN service is not working"

A banner on the main screen: the VPN version's service is in Windows but does
not work — its file is gone (the program was deleted or moved), it crashes on
start or it is stopped. Press **Reinstall** and confirm the Windows prompt:
the service is set up again from the VPN version file (the proxy version finds
it next to itself or in Downloads, or downloads it).

## "No administrator rights"

The VPN version on an account without administrator rights (a work PC, for
example) cannot create the VPN adapter and works as the proxy version: the
tunnel and the device network go through the proxy, the clipboard, folders and
the rest work as usual. If you have an administrator password, press **Restart
as administrator**: your settings stay yours. To stop the prompt on every
start, an administrator can tick "Start at system boot" once — then the
service does the work.

## The device network is online but RDP does not connect

This happens in the proxy version: it has no VPN adapter, so only what goes
through the proxy reaches the devices — the browser (with bypass on) and
incoming connections from other devices. RDP, ssh and other programs without
a proxy will not reach the devices — they need the VPN version. What works
right now is written in the Device network section under the list.

## Still not working

Detailed help and where to report — on GitHub (link at the bottom of the
Book).
